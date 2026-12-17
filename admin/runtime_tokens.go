package admin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rilldata/rill/admin/database"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/server/auth"
)

// ErrNoProdAccess is returned when a principal does not have access to a project's production deployment.
var ErrNoProdAccess = errors.New("does not have permission to access the production deployment")

// RuntimeViewerPermissions returns the instance permissions of a runtime token for a project viewer:
// enough to query dashboards and use AI, but not to inspect or manage the instance.
// Tokens for principals with elevated access on the project add to these.
func RuntimeViewerPermissions() []runtime.Permission {
	return []runtime.Permission{
		runtime.ReadAPI,
		runtime.ReadMetrics,
		runtime.ReadObjects,
		runtime.UseAI,
	}
}

// IssueRuntimeTokenForUser issues a runtime token for a Rill user to query a project's production deployment with the user's own access.
// Unlike the tokens the server issues for the caller of a request, it doesn't need an authenticated request,
// so it can be used by background processes that act on behalf of a user, such as the Slack app.
// The token has the user as its subject (so AI conversations and memories are the user's),
// carries the user's attributes and resource restrictions (so security policies apply as in the UI),
// lets connectors that query on behalf of the signed-in user query as the user,
// and only grants viewer permissions, even if the user is a project admin.
// It returns ErrNoProdAccess if the user can't read the production deployment.
func (s *Service) IssueRuntimeTokenForUser(ctx context.Context, proj *database.Project, depl *database.Deployment, userID string, ttl time.Duration) (string, error) {
	if depl.ProjectID != proj.ID || depl.Environment == "dev" {
		return "", fmt.Errorf("deployment %q is not a production deployment of project %q", depl.ID, proj.ID)
	}

	orgPerms, err := s.OrganizationPermissionsForUser(ctx, proj.OrganizationID, userID)
	if err != nil {
		return "", err
	}
	projPerms, err := s.ProjectPermissionsForUser(ctx, proj.ID, userID, orgPerms)
	if err != nil {
		return "", err
	}
	if proj.Public {
		projPerms.ReadProject = true
		projPerms.ReadProd = true
	}
	if !projPerms.ReadProd {
		return "", ErrNoProdAccess
	}

	attr, err := s.JWTAttributesForUser(ctx, userID, proj.OrganizationID, projPerms)
	if err != nil {
		return "", err
	}
	restrict, resources, err := s.ResourceRestrictionsForUser(ctx, proj.ID, userID)
	if err != nil {
		return "", err
	}
	user, err := s.DB.FindUser(ctx, userID)
	if err != nil {
		return "", err
	}

	return s.issuer.NewToken(auth.TokenOptions{
		AudienceURL: depl.RuntimeAudience,
		Subject:     userID,
		ExpiresOn:   time.Now().Add(ttl),
		InstancePermissions: map[string][]runtime.Permission{
			depl.RuntimeInstanceID: RuntimeViewerPermissions(),
		},
		Attributes:    attr,
		OBOEmail:      user.Email,
		SecurityRules: SecurityRulesForResources(restrict, resources),
	})
}

// JWTAttributesForUser returns the attributes that a runtime evaluates a user's security policies with.
// projectPermissions are the user's permissions on the project, which may include overrides (e.g. for public projects).
func (s *Service) JWTAttributesForUser(ctx context.Context, userID, orgID string, projectPermissions *adminv1.ProjectPermissions) (map[string]any, error) {
	user, attributes, err := s.DB.FindUserWithAttributes(ctx, userID, orgID)
	if err != nil {
		return nil, err
	}

	groups, err := s.DB.FindUsergroupsForUser(ctx, user.ID, orgID)
	if err != nil {
		return nil, err
	}

	groupNames := make([]any, len(groups))
	for i, group := range groups {
		groupNames[i] = group.Name
	}

	attr := map[string]any{
		"name":   user.DisplayName,
		"email":  user.Email,
		"domain": user.Email[strings.LastIndex(user.Email, "@")+1:],
		"groups": groupNames,
		"admin":  projectPermissions.ManageProject,
	}

	for k, v := range attributes {
		attr[k] = v
	}

	return attr, nil
}

// ResourceRestrictionsForUser returns whether a user's access to a project is restricted to specific resources, and those resources.
// The restrictions come from the user's project membership and the usergroups they belong to;
// access is only restricted if every membership restricts it.
func (s *Service) ResourceRestrictionsForUser(ctx context.Context, projID, userID string) (bool, []database.ResourceName, error) {
	mu, err := s.DB.FindProjectMemberUser(ctx, projID, userID)
	if err != nil && !errors.Is(err, database.ErrNotFound) {
		return false, nil, err
	}
	mug, err := s.DB.FindProjectMemberUsergroupsForUser(ctx, projID, userID)
	if err != nil {
		return false, nil, err
	}
	restrictResources := mu != nil || len(mug) > 0
	var resources []database.ResourceName
	if mu != nil {
		restrictResources = restrictResources && mu.RestrictResources
		resources = append(resources, mu.Resources...)
	}
	for _, g := range mug {
		restrictResources = restrictResources && g.RestrictResources
		resources = append(resources, g.Resources...)
	}

	var mergedResources []database.ResourceName
	seen := make(map[database.ResourceName]struct{})
	for _, r := range resources {
		if _, ok := seen[r]; !ok {
			seen[r] = struct{}{}
			mergedResources = append(mergedResources, r)
		}
	}

	return restrictResources, mergedResources, nil
}

// SecurityRulesForResources returns security rules that limit access to the given resources, if restricted is true.
func SecurityRulesForResources(restricted bool, resources []database.ResourceName) []*runtimev1.SecurityRule {
	names := make([]*runtimev1.ResourceName, len(resources))
	for i, r := range resources {
		names[i] = &runtimev1.ResourceName{Kind: r.Type, Name: r.Name}
	}
	return runtime.SecurityRulesForResources(restricted, names)
}
