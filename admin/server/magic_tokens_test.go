package server_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	adminpkg "github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/admin/client"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestMagicAuthTokenPassword(t *testing.T) {
	ctx := context.Background()
	fix := testadmin.NewWithOptionalRuntime(t, true)

	// Create an admin user with an org and a project.
	_, admin := fix.NewUser(t)
	org, err := admin.CreateOrganization(ctx, &adminv1.CreateOrganizationRequest{Name: randomName()})
	require.NoError(t, err)
	proj, err := admin.CreateProject(ctx, &adminv1.CreateProjectRequest{
		Org:        org.Organization.Name,
		Project:    "proj1",
		ProdSlots:  1,
		SkipDeploy: true,
	})
	require.NoError(t, err)
	deployToTestInstance(t, fix, admin, org.Organization.Name, proj.Project.Name, "")
	getProjectReq := &adminv1.GetProjectRequest{Org: org.Organization.Name, Project: proj.Project.Name}

	// Passwords that are too short are rejected.
	_, err = admin.IssueMagicAuthToken(ctx, &adminv1.IssueMagicAuthTokenRequest{
		Org:       org.Organization.Name,
		Project:   proj.Project.Name,
		Resources: []*adminv1.ResourceName{{Type: "rill.runtime.v1.Explore", Name: "explore1"}},
		Password:  "short",
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	// Issue a password-protected token.
	issueRes, err := admin.IssueMagicAuthToken(ctx, &adminv1.IssueMagicAuthTokenRequest{
		Org:         org.Organization.Name,
		Project:     proj.Project.Name,
		Resources:   []*adminv1.ResourceName{{Type: "rill.runtime.v1.Explore", Name: "explore1"}},
		DisplayName: "Protected",
		Password:    "correct horse",
	})
	require.NoError(t, err)

	// The token itself is locked: it reveals nothing and grants no access.
	locked := fix.NewClient(t, issueRes.Token)
	cur, err := locked.GetCurrentMagicAuthToken(ctx, &adminv1.GetCurrentMagicAuthTokenRequest{})
	require.NoError(t, err)
	require.True(t, cur.Locked)
	require.True(t, cur.Token.PasswordProtected)
	require.Empty(t, cur.Token.DisplayName)
	require.Empty(t, cur.Token.Resources)
	require.Empty(t, cur.Token.Url)
	_, err = locked.GetProject(ctx, getProjectReq)
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	// A wrong password doesn't unlock it.
	_, err = locked.UnlockMagicAuthToken(ctx, &adminv1.UnlockMagicAuthTokenRequest{Password: "wrong password"})
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	// The right password returns a session that acts as the unlocked token.
	unlockRes, err := locked.UnlockMagicAuthToken(ctx, &adminv1.UnlockMagicAuthTokenRequest{Password: "correct horse"})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(unlockRes.SessionToken, "rill_mgs_"))
	require.True(t, unlockRes.ExpiresOn.AsTime().After(time.Now()))
	session := fix.NewClient(t, unlockRes.SessionToken)
	cur, err = session.GetCurrentMagicAuthToken(ctx, &adminv1.GetCurrentMagicAuthTokenRequest{})
	require.NoError(t, err)
	require.False(t, cur.Locked)
	require.True(t, cur.Token.PasswordProtected)
	require.Equal(t, "Protected", cur.Token.DisplayName)
	require.Len(t, cur.Token.Resources, 1)
	require.Equal(t, issueRes.Url, cur.Token.Url)
	getRes, err := session.GetProject(ctx, getProjectReq)
	require.NoError(t, err)
	require.Equal(t, proj.Project.Id, getRes.Project.Id)

	// The session expires before the token, which doesn't expire.
	sessTkn, err := fix.Admin.ValidateAuthToken(ctx, unlockRes.SessionToken)
	require.NoError(t, err)
	require.NotNil(t, sessTkn.ExpiresOn())
	require.True(t, sessTkn.ExpiresOn().Equal(unlockRes.ExpiresOn.AsTime()))

	// A session can't be used to unlock the token again.
	_, err = session.UnlockMagicAuthToken(ctx, &adminv1.UnlockMagicAuthTokenRequest{Password: "correct horse"})
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	// The list reports that the token is password-protected.
	listRes, err := admin.ListMagicAuthTokens(ctx, &adminv1.ListMagicAuthTokensRequest{Org: org.Organization.Name, Project: proj.Project.Name})
	require.NoError(t, err)
	require.Len(t, listRes.Tokens, 1)
	require.True(t, listRes.Tokens[0].PasswordProtected)
	tokenID := listRes.Tokens[0].Id

	// Setting and removing the password at the same time is invalid.
	_, err = admin.UpdateMagicAuthToken(ctx, &adminv1.UpdateMagicAuthTokenRequest{TokenId: tokenID, Password: proto.String("another password"), RemovePassword: true})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	// A project member who didn't create the token can't update it.
	viewerUser, viewer := fix.NewUser(t)
	_, err = admin.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{
		Org:     org.Organization.Name,
		Project: proj.Project.Name,
		Email:   viewerUser.Email,
		Role:    database.ProjectRoleNameViewer,
	})
	require.NoError(t, err)
	_, err = viewer.UpdateMagicAuthToken(ctx, &adminv1.UpdateMagicAuthTokenRequest{TokenId: tokenID, RemovePassword: true})
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	// Changing the password invalidates the old password immediately.
	// The locked client's claims still come from the auth cache (which holds the old hash) at this point,
	// which checks that the password is verified against the database rather than the cached token model.
	updRes, err := admin.UpdateMagicAuthToken(ctx, &adminv1.UpdateMagicAuthTokenRequest{TokenId: tokenID, Password: proto.String("new password 1")})
	require.NoError(t, err)
	require.True(t, updRes.Token.PasswordProtected)
	require.Equal(t, "Protected", updRes.Token.DisplayName)
	_, err = locked.UnlockMagicAuthToken(ctx, &adminv1.UnlockMagicAuthTokenRequest{Password: "correct horse"})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	unlockRes, err = locked.UnlockMagicAuthToken(ctx, &adminv1.UnlockMagicAuthTokenRequest{Password: "new password 1"})
	require.NoError(t, err)

	// Changing the password also invalidates existing sessions (once the auth cache has expired).
	fix.Admin.PurgeAuthTokenCache()
	_, err = session.GetProject(ctx, getProjectReq)
	require.Equal(t, codes.Unauthenticated, status.Code(err))
	session = fix.NewClient(t, unlockRes.SessionToken)
	_, err = session.GetProject(ctx, getProjectReq)
	require.NoError(t, err)

	// Removing the password makes the token itself usable again and drops its sessions.
	updRes, err = admin.UpdateMagicAuthToken(ctx, &adminv1.UpdateMagicAuthTokenRequest{TokenId: tokenID, RemovePassword: true, DisplayName: proto.String("Open")})
	require.NoError(t, err)
	require.False(t, updRes.Token.PasswordProtected)
	require.Equal(t, "Open", updRes.Token.DisplayName)
	_, _, err = fix.Admin.UnlockMagicAuthToken(ctx, tokenID, "new password 1", time.Hour)
	require.ErrorIs(t, err, adminpkg.ErrMagicAuthTokenNotPasswordProtected)
	fix.Admin.PurgeAuthTokenCache()
	cur, err = locked.GetCurrentMagicAuthToken(ctx, &adminv1.GetCurrentMagicAuthTokenRequest{})
	require.NoError(t, err)
	require.False(t, cur.Locked)
	require.False(t, cur.Token.PasswordProtected)
	require.Equal(t, "Open", cur.Token.DisplayName)
	_, err = locked.GetProject(ctx, getProjectReq)
	require.NoError(t, err)
	_, err = session.GetProject(ctx, getProjectReq)
	require.Equal(t, codes.Unauthenticated, status.Code(err))

	// Tokens without a password are unaffected.
	openRes, err := admin.IssueMagicAuthToken(ctx, &adminv1.IssueMagicAuthTokenRequest{
		Org:       org.Organization.Name,
		Project:   proj.Project.Name,
		Resources: []*adminv1.ResourceName{{Type: "rill.runtime.v1.Explore", Name: "explore1"}},
	})
	require.NoError(t, err)
	open := fix.NewClient(t, openRes.Token)
	cur, err = open.GetCurrentMagicAuthToken(ctx, &adminv1.GetCurrentMagicAuthTokenRequest{})
	require.NoError(t, err)
	require.False(t, cur.Locked)
	require.False(t, cur.Token.PasswordProtected)
	_, err = open.UnlockMagicAuthToken(ctx, &adminv1.UnlockMagicAuthTokenRequest{Password: "anything"})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
}

// Alert and report emails link to the share route with an internal token.
// The frontend resolves the bearer of every share route with GetCurrentMagicAuthToken, so it must work for internal tokens too,
// even though they are hidden from the public URL list.
func TestGetCurrentMagicAuthTokenInternal(t *testing.T) {
	ctx := context.Background()
	fix := testadmin.New(t)

	_, admin := fix.NewUser(t)
	org, err := admin.CreateOrganization(ctx, &adminv1.CreateOrganizationRequest{Name: randomName()})
	require.NoError(t, err)
	proj, err := admin.CreateProject(ctx, &adminv1.CreateProjectRequest{
		Org:        org.Organization.Name,
		Project:    "proj1",
		ProdSlots:  1,
		SkipDeploy: true,
	})
	require.NoError(t, err)

	tkn, err := fix.Admin.IssueMagicAuthToken(ctx, &adminpkg.IssueMagicAuthTokenOptions{
		ProjectID: proj.Project.Id,
		Internal:  true,
		Resources: []database.ResourceName{{Type: "rill.runtime.v1.Report", Name: "report1"}},
	})
	require.NoError(t, err)

	internal := fix.NewClient(t, tkn.Token().String())
	cur, err := internal.GetCurrentMagicAuthToken(ctx, &adminv1.GetCurrentMagicAuthTokenRequest{})
	require.NoError(t, err)
	require.False(t, cur.Locked)
	require.False(t, cur.Token.PasswordProtected)
	require.Equal(t, tkn.OwnerID(), cur.Token.Id)
	require.Len(t, cur.Token.Resources, 1)

	listRes, err := admin.ListMagicAuthTokens(ctx, &adminv1.ListMagicAuthTokensRequest{Org: org.Organization.Name, Project: proj.Project.Name})
	require.NoError(t, err)
	require.Empty(t, listRes.Tokens)

	// Internal tokens can't be updated, so the links in emails can't be locked behind a password.
	password := "correct horse"
	_, err = admin.UpdateMagicAuthToken(ctx, &adminv1.UpdateMagicAuthTokenRequest{TokenId: tkn.OwnerID(), Password: &password})
	require.Equal(t, codes.NotFound, status.Code(err))
	cur, err = internal.GetCurrentMagicAuthToken(ctx, &adminv1.GetCurrentMagicAuthTokenRequest{})
	require.NoError(t, err)
	require.False(t, cur.Locked)
}

// A project that sets the public_url feature flag to false refuses new public URLs,
// while the ones it already has keep working until they are revoked.
func TestMagicAuthTokensPublicURLFlag(t *testing.T) {
	fix := testadmin.NewWithOptionalRuntime(t, true)
	ctx := t.Context()

	// The first user becomes a superuser, so the second one owns the org and project.
	_, _ = fix.NewUser(t)
	_, admin := fix.NewUser(t)
	org, err := admin.CreateOrganization(ctx, &adminv1.CreateOrganizationRequest{Name: randomName()})
	require.NoError(t, err)
	proj, err := admin.CreateProject(ctx, &adminv1.CreateProjectRequest{
		Org:        org.Organization.Name,
		Project:    "proj1",
		ProdSlots:  1,
		SkipDeploy: true,
	})
	require.NoError(t, err)
	issueReq := &adminv1.IssueMagicAuthTokenRequest{
		Org:       org.Organization.Name,
		Project:   proj.Project.Name,
		Resources: []*adminv1.ResourceName{{Type: "rill.runtime.v1.Explore", Name: "explore1"}},
	}

	// A project without a running deployment (here undeployed, as a hibernated one is) has no runtime to read the flag from, so it is refused.
	_, err = admin.IssueMagicAuthToken(ctx, issueReq)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))

	// Once deployed with the flag on (the default), a password-protected public URL is created.
	setRillYAML := deployToTestInstance(t, fix, admin, org.Organization.Name, proj.Project.Name, "")
	existing, err := admin.IssueMagicAuthToken(ctx, &adminv1.IssueMagicAuthTokenRequest{
		Org:       issueReq.Org,
		Project:   issueReq.Project,
		Resources: issueReq.Resources,
		Password:  "correct horse",
	})
	require.NoError(t, err)

	// With the flag off, new public URLs are refused.
	setRillYAML("features:\n  public_url: false\n")
	_, err = admin.IssueMagicAuthToken(ctx, issueReq)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))

	// The existing public URL still works and is still listed.
	session, err := fix.NewClient(t, existing.Token).UnlockMagicAuthToken(ctx, &adminv1.UnlockMagicAuthTokenRequest{Password: "correct horse"})
	require.NoError(t, err)
	_, err = fix.NewClient(t, session.SessionToken).GetProject(ctx, &adminv1.GetProjectRequest{Org: org.Organization.Name, Project: proj.Project.Name})
	require.NoError(t, err)
	listRes, err := admin.ListMagicAuthTokens(ctx, &adminv1.ListMagicAuthTokensRequest{Org: org.Organization.Name, Project: proj.Project.Name})
	require.NoError(t, err)
	require.Len(t, listRes.Tokens, 1)
	tokenID := listRes.Tokens[0].Id

	// It can be renamed and given a new password, but its password can't be removed, which would open it to anyone with the link.
	_, err = admin.UpdateMagicAuthToken(ctx, &adminv1.UpdateMagicAuthTokenRequest{TokenId: tokenID, DisplayName: proto.String("Renamed"), Password: proto.String("new password")})
	require.NoError(t, err)
	_, err = admin.UpdateMagicAuthToken(ctx, &adminv1.UpdateMagicAuthTokenRequest{TokenId: tokenID, RemovePassword: true})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))

	// Turning the flag back on allows new public URLs again.
	setRillYAML("features:\n  public_url: true\n")
	_, err = admin.IssueMagicAuthToken(ctx, issueReq)
	require.NoError(t, err)
	_, err = admin.UpdateMagicAuthToken(ctx, &adminv1.UpdateMagicAuthTokenRequest{TokenId: tokenID, RemovePassword: true})
	require.NoError(t, err)
}

// deployToTestInstance points a new prod deployment of the project at a runtime instance whose repo has only the given rill.yaml.
// The instance is not provisioned by the admin service.
// The returned function rewrites rill.yaml and waits for the runtime to parse it.
func deployToTestInstance(t *testing.T, fix *testadmin.Fixture, c *client.Client, org, project, rillYAML string) func(rillYAML string) {
	ctx := t.Context()

	repoDir := t.TempDir()
	writeRillYAML := func(data string) {
		require.NoError(t, os.WriteFile(filepath.Join(repoDir, "rill.yaml"), []byte(data), 0o644))
	}
	writeRillYAML(rillYAML)
	inst := &drivers.Instance{
		Environment:      "prod",
		OLAPConnector:    "duckdb",
		RepoConnector:    "repo",
		CatalogConnector: "catalog",
		AdminConnector:   "noop_admin",
		Connectors: []*runtimev1.Connector{
			{Type: "file", Name: "repo", Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": repoDir}))},
			{Type: "duckdb", Name: "duckdb", Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": ":memory:", "mode": "readwrite"}))},
			{Type: "sqlite", Name: "catalog", Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": fmt.Sprintf("file:%s-catalog?mode=memory&cache=shared", t.Name())}))},
		},
		Variables: map[string]string{"rill.stage_changes": "false", "rill.watch_repo": "false"},
	}
	require.NoError(t, fix.Runtime.CreateInstance(ctx, inst))
	ctrl, err := fix.Runtime.Controller(ctx, inst.ID)
	require.NoError(t, err)
	require.NoError(t, ctrl.WaitUntilIdle(ctx, false))

	depl, err := c.CreateDeployment(ctx, &adminv1.CreateDeploymentRequest{
		Org:         org,
		Project:     project,
		Environment: "prod",
	})
	require.NoError(t, err)
	_, err = fix.Admin.DB.UpdateDeploymentUnsafe(ctx, depl.Deployment.Id, &database.UpdateDeploymentUnsafeOptions{
		RuntimeHost:       fix.RuntimeURL(),
		RuntimeInstanceID: inst.ID,
		RuntimeAudience:   fix.RuntimeURL(),
		Status:            database.DeploymentStatusRunning,
		StatusMessage:     "Running",
	})
	require.NoError(t, err)

	return func(data string) {
		writeRillYAML(data)
		require.NoError(t, ctrl.Reconcile(ctx, runtime.GlobalProjectParserName))
		require.NoError(t, ctrl.WaitUntilIdle(ctx, false))
	}
}
