package server

import (
	"context"
	"time"

	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/server/auth"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	runtimeauth "github.com/rilldata/rill/runtime/server/auth"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
)

// issueRuntimeTokenOptions configures a call to issueRuntimeToken.
type issueRuntimeTokenOptions struct {
	// project the deployment belongs to.
	project *database.Project
	// deployment the token will be used for.
	deployment *database.Deployment
	// projectPermissions of the claims owner.
	// Passed separately from the claims to accommodate overrides for public projects and forced superuser access.
	projectPermissions *adminv1.ProjectPermissions
	// forOwner issues the token for the current claims owner (user/service/anon/etc).
	forOwner bool
	// omitServiceSubject leaves the subject empty when forOwner is set and the owner is a service.
	// Some users use service accounts to issue tokens for end users without specifying who they are;
	// a shared subject across those users could leak per-user state, such as AI chats.
	omitServiceSubject bool
	// forUserID issues the token for a specific Rill user. Mutually exclusive with the other for* fields.
	forUserID string
	// forUserEmail issues the token for a user by email.
	// The email does not have to correspond to an existing user; if it doesn't, synthetic attributes are generated based on the email.
	// Mutually exclusive with the other for* fields.
	forUserEmail string
	// forUserAttributes issues the token with explicit user attributes (no extra resolution).
	// A non-nil empty map counts as set and selects this mode.
	// Mutually exclusive with the other for* fields.
	forUserAttributes map[string]any
	// externalUserID is an optional external user ID to be used when the token is issued for a non-Rill end user (usually in an embedded context).
	// It will be hashed and used as the JWT's subject.
	// It cannot be combined with forOwner or forUserID.
	// It may be set on its own, i.e. you do not have to set any of the for* fields.
	externalUserID string
	// grantManageAll grants runtime.ManageInstances permission.
	// Only available for tokens with forOwner where the owner is a superuser.
	grantManageAll bool
	// extraAttributes will be merged into the resolved JWT attributes, but will not override attributes from other sources.
	extraAttributes map[string]any
	// overrideResources optionally overrides and replaces other resource-restriction rules.
	overrideResources []database.ResourceName
	// ttl is how long the token is requested to be valid for.
	// The issued token may expire earlier; see issueRuntimeToken.
	ttl time.Duration
}

// issueRuntimeToken issues a runtime JWT for a deployment based on the provided options and the currently authenticated user.
// It returns the JWT and when it expires, which may be earlier than requested (see boundRuntimeTokenExpiry).
// Credentials issued along with the JWT, such as an embed user's admin token, should expire at the same time.
// It should only be used from server handlers as it requires the context to carry auth claims.
func (s *Server) issueRuntimeToken(ctx context.Context, opts *issueRuntimeTokenOptions) (string, time.Time, error) {
	// Get claims
	claims := auth.GetClaims(ctx)
	if claims == nil {
		return "", time.Time{}, status.Error(codes.Unauthenticated, "cannot issue runtime token without claims")
	}

	// Validate that at most one "for" mode is set.
	// Note: it is valid to set none of them, which means no base subject/attributes/rules will be resolved.
	// Note: forManagement is treated differently as it is a modifier on forOwner, which is checked separately below.
	forCount := 0
	if opts.forOwner {
		forCount++
	}
	if opts.forUserID != "" {
		forCount++
	}
	if opts.forUserEmail != "" {
		forCount++
	}
	if opts.forUserAttributes != nil {
		forCount++
	}
	if forCount > 1 {
		return "", time.Time{}, status.Error(codes.Internal, "at most one of forOwner/forUserID/forUserEmail/forUserAttributes may be set")
	}

	// Resolve principal: subject, attributes, and resource-restriction rules.
	var subject string
	var attr map[string]any
	var oboEmail string
	var rules []*runtimev1.SecurityRule
	switch {
	case opts.forOwner:
		if opts.externalUserID != "" {
			return "", time.Time{}, status.Error(codes.Internal, "externalUserID cannot be specified together with forOwner")
		}
		switch claims.OwnerType() {
		case auth.OwnerTypeUser:
			subject = claims.OwnerID()
			a, r, err := s.jwtAttributesAndRulesForUser(ctx, opts.project, claims.OwnerID(), opts.projectPermissions)
			if err != nil {
				return "", time.Time{}, err
			}
			attr = a
			rules = append(rules, r...)

			// Connectors may query external systems as the user (OBO), which needs the user's own access.
			// A superuser who assumes the user must not reach the user's data in those systems.
			if _, assumed := claims.AssumedByUserID(); !assumed {
				u, err := s.admin.DB.FindUser(ctx, claims.OwnerID())
				if err != nil {
					return "", err
				}
				oboEmail = u.Email
			}
		case auth.OwnerTypeService:
			if !opts.omitServiceSubject {
				subject = claims.OwnerID()
			}
			a, err := s.jwtAttributesForService(ctx, claims.OwnerID(), opts.projectPermissions)
			if err != nil {
				return "", time.Time{}, err
			}
			attr = a
		case auth.OwnerTypeMagicAuthToken:
			subject = claims.OwnerID()
			mdl, ok := claims.AuthTokenModel().(*database.MagicAuthToken)
			if !ok {
				return "", time.Time{}, status.Errorf(codes.Internal, "unexpected type %T for magic auth token model", claims.AuthTokenModel())
			}
			attr = mdl.Attributes
			magicRules, err := securityRulesFromMagicAuthToken(mdl)
			if err != nil {
				return "", time.Time{}, err
			}
			rules = append(rules, magicRules...)
		case auth.OwnerTypeAnon:
			// Anonymous principal: no subject, no attributes, no rules.
		default:
			return "", time.Time{}, status.Errorf(codes.InvalidArgument, "unsupported owner type %q", claims.OwnerType())
		}
	case opts.forUserID != "", opts.forUserEmail != "", opts.forUserAttributes != nil:
		// A user who issues a token for another user ("view as") gets the other user's attributes and rules, but not their identity,
		// since the runtime keys per-user state by the subject, such as AI conversations and connected OAuth accounts.
		// The "id" attribute still identifies the other user for security policies.
		// Services issue tokens for the users they embed dashboards for, so those tokens do act as the user.
		viewAs := opts.forUserID != "" && claims.OwnerType() == auth.OwnerTypeUser && claims.OwnerID() != opts.forUserID
		if opts.forUserID != "" {
			if opts.externalUserID != "" {
				return "", time.Time{}, status.Error(codes.Internal, "externalUserID cannot be specified together with forUserID")
			}
			if !viewAs {
				subject = opts.forUserID
			}
		}
		u, err := s.resolveEndUser(ctx, opts.project, opts.forUserID, opts.forUserEmail, opts.forUserAttributes)
		if err != nil {
			return "", time.Time{}, err
		}
		attr = u.attributes
		if viewAs {
			attr = mergeExtraAttributes(attr, map[string]any{"id": opts.forUserID})
		}
		rules = append(rules, admin.SecurityRulesForResources(u.restrictResources, u.resources)...)
	default:
		// No principal: no subject, no attributes, no rules.
	}

	// Apply externalUserID after principal resolution so it overrides whatever subject was set.
	if opts.externalUserID != "" {
		subject = subjectForExternalUser(opts.externalUserID, opts.project.ID)
	}

	// overrideResources replaces any principal-derived resource rules with a fresh allow-list.
	if len(opts.overrideResources) > 0 {
		rules = admin.SecurityRulesForResources(true, opts.overrideResources)
	}

	attr = mergeExtraAttributes(attr, opts.extraAttributes)

	// Check if has elevated permissions for the deployment's environment.
	// NOTE: Only applicable for tokens issued for the claims owner (not possible to delegate to other end users).
	var canReadStatus, canManage bool
	if opts.forOwner {
		if opts.deployment.Environment == "dev" {
			canReadStatus = opts.projectPermissions.ReadDevStatus
			canManage = opts.projectPermissions.ManageDev
		} else {
			canReadStatus = opts.projectPermissions.ReadProdStatus
			canManage = opts.projectPermissions.ManageProd
		}
	}

	// Derive instance permissions from deployment config and project permissions.
	instancePermissions := admin.RuntimeViewerPermissions()
	if canReadStatus || canManage {
		instancePermissions = append(
			instancePermissions,
			runtime.ReadInstance,
			runtime.ReadResolvers,
		)
		if opts.deployment.Editable {
			instancePermissions = append(instancePermissions,
				runtime.ReadOLAP,
				runtime.ReadProfiling,
				runtime.ReadRepo,
			)
		}
		if canManage {
			instancePermissions = append(instancePermissions, runtime.EditTrigger)
			if opts.deployment.Editable {
				instancePermissions = append(
					instancePermissions,
					runtime.EditRepo,
					runtime.ManageInstance,
				)
			}
		}
	}

	// Derive system permissions; only used for grantManageAll for now.
	var systemPermissions []runtime.Permission
	if opts.grantManageAll {
		// Must be for an owner who is a superuser
		if !opts.forOwner {
			return "", time.Time{}, status.Error(codes.Internal, "grantManageAll requires forOwner")
		}
		if !claims.Superuser(ctx) {
			return "", time.Time{}, status.Error(codes.PermissionDenied, "only superusers can issue management tokens")
		}

		// NOTE: ManageInstances is currently used by the runtime to allow skipping access checks.
		systemPermissions = append(systemPermissions, runtime.ManageInstances)
	}

	// Bound when the token expires.
	canManageDeployment := opts.projectPermissions.ManageProd
	if opts.deployment.Environment == "dev" {
		canManageDeployment = opts.projectPermissions.ManageDev
	}
	expiresOn, err := boundRuntimeTokenExpiry(claims, opts.ttl, canManageDeployment)
	if err != nil {
		return "", time.Time{}, err
	}

	// Issue JWT.
	jwt, err := s.issuer.NewToken(runtimeauth.TokenOptions{
		AudienceURL:       opts.deployment.RuntimeAudience,
		Subject:           subject,
		ExpiresOn:         expiresOn,
		SystemPermissions: systemPermissions,
		InstancePermissions: map[string][]runtime.Permission{
			opts.deployment.RuntimeInstanceID: instancePermissions,
		},
		Attributes:    attr,
		OBOEmail:      oboEmail,
		SecurityRules: rules,
	})
	if err != nil {
		return "", time.Time{}, status.Errorf(codes.Internal, "could not issue jwt: %s", err.Error())
	}
	return jwt, expiresOn, nil
}

// endUser is the resolved identity of an end user that a runtime token or report is issued for.
type endUser struct {
	// userID is set if the end user resolved to a Rill user.
	userID            string
	attributes        map[string]any
	restrictResources bool
	resources         []database.ResourceName
}

// resolveEndUser resolves the identity of an end user identified by a Rill user ID, an email, or explicit attributes.
// The caller should only provide one of them; if none is set, the end user has no attributes.
// An email that doesn't belong to a Rill user resolves to synthetic attributes that present the email as a non-admin user.
// It is shared by runtime tokens issued for end users and by reports that run as an embed user,
// so that both evaluate security policies with the same identity.
func (s *Server) resolveEndUser(ctx context.Context, proj *database.Project, userID, email string, attributes map[string]any) (*endUser, error) {
	if userID == "" && email == "" {
		return &endUser{attributes: attributes}, nil
	}

	attr, userID, _, err := s.getAttributesForUser(ctx, proj.OrganizationID, proj.ID, userID, email)
	if err != nil {
		return nil, err
	}
	if userID == "" {
		return &endUser{attributes: attr}, nil
	}

	// Determine resource restrictions from project member and usergroups
	restrict, resources, err := s.admin.ResourceRestrictionsForUser(ctx, proj.ID, userID)
	if err != nil {
		return nil, err
	}
	return &endUser{
		userID:            userID,
		attributes:        attr,
		restrictResources: restrict,
		resources:         resources,
	}, nil
}

// jwtAttributesAndRulesForUser returns the attributes and security rules that a runtime evaluates a user's access with.
// projectPermissions are the user's permissions on the project, which may include overrides (e.g. for public projects).
func (s *Server) jwtAttributesAndRulesForUser(ctx context.Context, proj *database.Project, userID string, projectPermissions *adminv1.ProjectPermissions) (map[string]any, []*runtimev1.SecurityRule, error) {
	attr, err := s.admin.JWTAttributesForUser(ctx, userID, proj.OrganizationID, projectPermissions)
	if err != nil {
		return nil, nil, err
	}
	restrict, resources, err := s.admin.ResourceRestrictionsForUser(ctx, proj.ID, userID)
	if err != nil {
		return nil, nil, err
	}
	return attr, admin.SecurityRulesForResources(restrict, resources), nil
}

// securityRulesFromMagicAuthToken builds the security rules encoded by a magic auth token:
// a resource allow-list (or blanket deny), metrics-view row filters, and a field allow-list.
func securityRulesFromMagicAuthToken(mdl *database.MagicAuthToken) ([]*runtimev1.SecurityRule, error) {
	var rules []*runtimev1.SecurityRule
	if len(mdl.Resources) == 0 {
		// No resources means deny all access.
		rules = append(rules, &runtimev1.SecurityRule{
			Rule: &runtimev1.SecurityRule_Access{
				Access: &runtimev1.SecurityRuleAccess{Allow: false},
			},
		})
	} else {
		for _, r := range mdl.Resources {
			rules = append(rules, &runtimev1.SecurityRule{
				Rule: &runtimev1.SecurityRule_TransitiveAccess{
					TransitiveAccess: &runtimev1.SecurityRuleTransitiveAccess{
						Resource: &runtimev1.ResourceName{
							Kind: r.Type,
							Name: r.Name,
						},
					},
				},
			})
		}
	}

	for mv, filter := range mdl.MetricsViewFilterJSONs {
		if mv == "" {
			return nil, status.Errorf(codes.Internal, "empty metrics view name in metrics view filter")
		}
		expr := &runtimev1.Expression{}
		if err := protojson.Unmarshal([]byte(filter), expr); err != nil {
			return nil, status.Errorf(codes.Internal, "could not unmarshal metrics view %q filter: %s", mv, err.Error())
		}
		if mv == "*" {
			// Backwards compatibility: "*" applies to all metrics views.
			rules = append(rules, &runtimev1.SecurityRule{
				Rule: &runtimev1.SecurityRule_RowFilter{
					RowFilter: &runtimev1.SecurityRuleRowFilter{
						Expression: expr,
					},
				},
			})
			continue
		}
		rules = append(rules, &runtimev1.SecurityRule{
			Rule: &runtimev1.SecurityRule_RowFilter{
				RowFilter: &runtimev1.SecurityRuleRowFilter{
					ConditionResources: []*runtimev1.ResourceName{{
						Kind: runtime.ResourceKindMetricsView,
						Name: mv,
					}},
					Expression: expr,
				},
			},
		})
	}

	if len(mdl.Fields) > 0 {
		rules = append(rules, &runtimev1.SecurityRule{
			Rule: &runtimev1.SecurityRule_FieldAccess{
				FieldAccess: &runtimev1.SecurityRuleFieldAccess{
					Fields:    mdl.Fields,
					Allow:     true,
					Exclusive: true,
				},
			},
		})
	}

	return rules, nil
}

// boundRuntimeTokenExpiry returns when a runtime JWT requested to be valid for ttl from now should expire.
// The runtime validates JWTs without consulting the admin service, so a JWT can't be revoked once issued.
// Callers who can manage the deployment choose the TTL of the tokens they issue (e.g. for embeds that don't refresh their token).
// Others get at most runtimeAccessTokenMaxTTL, which bounds how long access outlives a revoked share link or project membership.
// In either case, the token doesn't outlive the credential that requested it, such as a share link with an expiry;
// it returns an error if that credential has already expired.
func boundRuntimeTokenExpiry(claims auth.Claims, ttl time.Duration, canManageDeployment bool) (time.Time, error) {
	if !canManageDeployment {
		ttl = min(ttl, runtimeAccessTokenMaxTTL)
	}
	now := time.Now()
	expiresOn := now.Add(ttl)
	if parentExpiresOn := authTokenExpiresOn(claims); parentExpiresOn != nil {
		if !parentExpiresOn.After(now) {
			return time.Time{}, status.Error(codes.Unauthenticated, "auth token is expired")
		}
		if parentExpiresOn.Before(expiresOn) {
			expiresOn = *parentExpiresOn
		}
	}
	return expiresOn, nil
}

// runtimeTokenTTLSeconds returns how many whole seconds are left until a runtime JWT that expires at expiresOn expires, or 0 if it has expired.
// Handlers call it when building their response, so the time spent issuing the token is not counted as validity.
// It uses the JWT's expiry claim, which is expiresOn rounded down to whole seconds.
func runtimeTokenTTLSeconds(expiresOn time.Time) uint32 {
	remaining := time.Until(expiresOn.Truncate(time.Second))
	if remaining <= 0 {
		return 0
	}
	return uint32(remaining / time.Second)
}

// authTokenExpiresOn returns when the credential that the claims were authenticated with expires.
// It returns nil if the credential doesn't expire, or if there is no credential (anonymous claims).
func authTokenExpiresOn(claims auth.Claims) *time.Time {
	switch mdl := claims.AuthTokenModel().(type) {
	case *database.UserAuthToken:
		return mdl.ExpiresOn
	case *database.ServiceAuthToken:
		return mdl.ExpiresOn
	case *database.DeploymentAuthToken:
		return mdl.ExpiresOn
	case *database.MagicAuthToken:
		return mdl.ExpiresOn
	case *admin.EmbedToken:
		if mdl.ExpiresAt != nil {
			return &mdl.ExpiresAt.Time
		}
	}
	return nil
}

// mergeExtraAttributes returns attr with the keys of extra that attr doesn't already have.
// It doesn't modify attr, which may be shared with the caller.
func mergeExtraAttributes(attr, extra map[string]any) map[string]any {
	if len(extra) == 0 {
		return attr
	}
	res := make(map[string]any, len(attr)+len(extra))
	for k, v := range extra {
		res[k] = v
	}
	for k, v := range attr {
		res[k] = v
	}
	return res
}
