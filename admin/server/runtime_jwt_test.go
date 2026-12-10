package server_test

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/pkg/authtoken"
	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
)

// TestRuntimeTokenTTL tests the lifetime of runtime JWTs, which the runtime can't revoke once issued.
func TestRuntimeTokenTTL(t *testing.T) {
	fix := testadmin.NewWithOptionalRuntime(t, true)
	ctx := t.Context()

	// Create a project with a prod deployment.
	// The first user becomes a superuser, so the second one owns the org and project to avoid confounding effects.
	_, _ = fix.NewUser(t)
	owner, ownerClient := fix.NewUser(t)
	org, err := ownerClient.CreateOrganization(ctx, &adminv1.CreateOrganizationRequest{Name: randomName()})
	require.NoError(t, err)
	orgName := org.Organization.Name
	project, err := ownerClient.CreateProject(ctx, &adminv1.CreateProjectRequest{Org: orgName, Project: "ttl", ProdSlots: 1, SkipDeploy: true})
	require.NoError(t, err)
	projName := project.Project.Name
	// IssueMagicAuthToken reads the public_url feature flag from the project's runtime, so it needs a real one.
	deployToTestInstance(t, fix, ownerClient, orgName, projName, "")
	getProj, err := ownerClient.GetProject(ctx, &adminv1.GetProjectRequest{Org: orgName, Project: projName})
	require.NoError(t, err)
	deplID := getProj.Deployment.Id

	const year = 365 * 24 * time.Hour
	yearSeconds := uint32(year.Seconds())
	explore := []*adminv1.ResourceName{{Type: runtime.ResourceKindExplore, Name: "e1"}}

	// lifetime returns how long a JWT is valid for.
	lifetime := func(t *testing.T, jwt string) time.Duration {
		c := decodeJWT(t, jwt)
		return c.ExpiresAt.Sub(c.IssuedAt.Time)
	}
	// requireTTL requires that a token requested to be valid for want is valid for got.
	// It can be up to two seconds less, since JWTs store times in whole seconds and time elapses while the token is issued.
	requireTTL := func(t *testing.T, want, got time.Duration) {
		require.LessOrEqual(t, got, want)
		require.GreaterOrEqual(t, got, want-2*time.Second)
	}
	// requireExpiresBy requires that a JWT is not yet expired and expires no later than the credential it was issued with.
	requireExpiresBy := func(t *testing.T, jwt string, expiresOn time.Time) {
		exp := decodeJWT(t, jwt).ExpiresAt.Time
		require.False(t, exp.After(expiresOn), "JWT expires at %s, after its credential at %s", exp, expiresOn)
		require.True(t, exp.After(time.Now()))
	}

	t.Run("share link can't get a token that outlives it", func(t *testing.T) {
		tok, err := ownerClient.IssueMagicAuthToken(ctx, &adminv1.IssueMagicAuthTokenRequest{Org: orgName, Project: projName, TtlMinutes: 1, Resources: explore})
		require.NoError(t, err)
		parsed, err := authtoken.FromString(tok.Token)
		require.NoError(t, err)
		mat, err := fix.Admin.DB.FindMagicAuthToken(ctx, parsed.ID.String(), false)
		require.NoError(t, err)
		require.NotNil(t, mat.ExpiresOn)
		magicClient := fix.NewClient(t, tok.Token)

		proj, err := magicClient.GetProject(ctx, &adminv1.GetProjectRequest{Org: orgName, Project: projName, AccessTokenTtlSeconds: yearSeconds})
		require.NoError(t, err)
		requireExpiresBy(t, proj.Jwt, *mat.ExpiresOn)
	})

	t.Run("callers who can't manage the deployment get a bounded lifetime", func(t *testing.T) {
		tok, err := ownerClient.IssueMagicAuthToken(ctx, &adminv1.IssueMagicAuthTokenRequest{Org: orgName, Project: projName, Resources: explore})
		require.NoError(t, err)
		magicClient := fix.NewClient(t, tok.Token)
		proj, err := magicClient.GetProject(ctx, &adminv1.GetProjectRequest{Org: orgName, Project: projName, AccessTokenTtlSeconds: yearSeconds})
		require.NoError(t, err)
		requireTTL(t, 24*time.Hour, lifetime(t, proj.Jwt))
		res, err := magicClient.GetDeployment(ctx, &adminv1.GetDeploymentRequest{DeploymentId: deplID, AccessTokenTtlSeconds: yearSeconds})
		require.NoError(t, err)
		requireTTL(t, 24*time.Hour, time.Duration(res.TtlSeconds)*time.Second)

		// Shorter lifetimes, such as the default, are unchanged.
		proj, err = magicClient.GetProject(ctx, &adminv1.GetProjectRequest{Org: orgName, Project: projName})
		require.NoError(t, err)
		requireTTL(t, 30*time.Minute, lifetime(t, proj.Jwt))
	})

	t.Run("callers who manage the deployment choose the lifetime of embed tokens", func(t *testing.T) {
		iframe, err := ownerClient.GetIFrame(ctx, &adminv1.GetIFrameRequest{Org: orgName, Project: projName, Resource: "e1", TtlSeconds: yearSeconds})
		require.NoError(t, err)
		requireTTL(t, year, lifetime(t, iframe.AccessToken))
		requireTTL(t, year, time.Duration(iframe.TtlSeconds)*time.Second)
	})

	t.Run("embed tokens don't outlive the service token that issued them", func(t *testing.T) {
		svc, err := ownerClient.CreateService(ctx, &adminv1.CreateServiceRequest{Name: "embedder", Org: orgName, Project: projName, ProjectRoleName: database.ProjectRoleNameAdmin})
		require.NoError(t, err)
		ttl := time.Hour
		tok, err := fix.Admin.IssueServiceAuthToken(ctx, svc.Service.Id, &ttl)
		require.NoError(t, err)
		expiresOn := *tok.TokenModel().(*database.ServiceAuthToken).ExpiresOn
		svcClient := fix.NewClient(t, tok.Token().String())

		creds, err := svcClient.GetDeploymentCredentials(ctx, &adminv1.GetDeploymentCredentialsRequest{Org: orgName, Project: projName, TtlSeconds: yearSeconds})
		require.NoError(t, err)
		requireExpiresBy(t, creds.AccessToken, expiresOn)
		require.LessOrEqual(t, creds.TtlSeconds, uint32(ttl.Seconds()))

		// Delay storing the embed user, which happens between issuing the runtime JWT and the embed user's admin token,
		// so the admin token would outlive the runtime JWT if it were issued for the same duration instead of until the same time.
		db := fix.Admin.DB
		fix.Admin.DB = &slowDB{DB: db, upsertEmbedUserDelay: 1100 * time.Millisecond}
		t.Cleanup(func() { fix.Admin.DB = db })

		iframe, err := svcClient.GetIFrame(ctx, &adminv1.GetIFrameRequest{Org: orgName, Project: projName, Resource: "e1", ExternalUserId: "user-1", TtlSeconds: yearSeconds})
		require.NoError(t, err)
		requireExpiresBy(t, iframe.AccessToken, expiresOn)
		require.LessOrEqual(t, iframe.TtlSeconds, uint32(ttl.Seconds()))

		// The embed user's admin token must not outlive the runtime JWT.
		src, err := url.Parse(iframe.IframeSrc)
		require.NoError(t, err)
		adminToken := src.Query().Get("admin_token")
		require.NotEmpty(t, adminToken)
		runtimeExp := decodeJWT(t, iframe.AccessToken).ExpiresAt.Time
		adminExp := decodeJWT(t, adminToken).ExpiresAt.Time
		require.False(t, adminExp.After(runtimeExp), "admin token expires at %s, after the runtime JWT at %s", adminExp, runtimeExp)
	})

	t.Run("billing credentials don't outlive the credential that requested them", func(t *testing.T) {
		// Issue billing credentials for the test project.
		metricsProjectID := fix.Admin.MetricsProjectID
		fix.Admin.MetricsProjectID = project.Project.Id
		t.Cleanup(func() { fix.Admin.MetricsProjectID = metricsProjectID })

		ttl := time.Minute
		tok, err := fix.Admin.IssueUserAuthToken(ctx, owner.ID, database.AuthClientIDRillCLI, "Short session", nil, &ttl, false)
		require.NoError(t, err)
		expiresOn := *tok.TokenModel().(*database.UserAuthToken).ExpiresOn
		c := fix.NewClient(t, tok.Token().String())

		res, err := c.GetBillingProjectCredentials(ctx, &adminv1.GetBillingProjectCredentialsRequest{Org: orgName})
		require.NoError(t, err)
		requireExpiresBy(t, res.AccessToken, expiresOn)
		require.LessOrEqual(t, res.TtlSeconds, uint32(ttl.Seconds()))

		got := decodeJWT(t, res.AccessToken)
		require.Equal(t, []runtime.Permission{runtime.ReadAPI}, got.Instances[res.InstanceId])
		require.Len(t, got.Security, 1)
		rule := &runtimev1.SecurityRule{}
		require.NoError(t, protojson.Unmarshal(got.Security[0], rule))
		require.True(t, rule.GetAccess().Allow)
		require.True(t, rule.GetAccess().Exclusive)
		require.Len(t, rule.GetAccess().ConditionResources, 1)
		require.Equal(t, runtime.ResourceKindAPI, rule.GetAccess().ConditionResources[0].Kind)
		require.Equal(t, "usage-meter", rule.GetAccess().ConditionResources[0].Name)
	})
}

// slowDB is a database that is slow to store embed users.
type slowDB struct {
	database.DB
	upsertEmbedUserDelay time.Duration
}

func (db *slowDB) UpsertEmbedUser(ctx context.Context, opts *database.UpsertEmbedUserOptions) error {
	time.Sleep(db.upsertEmbedUserDelay)
	return db.DB.UpsertEmbedUser(ctx, opts)
}
