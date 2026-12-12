package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v4"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/testadmin"
	"github.com/rilldata/rill/cli/testcli"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/testruntime/testmode"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

// TestDeploymentJWTs boots a real admin + runtime, deploys a trivial project, and exercises the
// JWT-issuing admin endpoints (GetDeployment, GetDeploymentCredentials, GetIFrame) against it.
// More assertions will be layered on top of this scaffold.
func TestDeploymentJWTs(t *testing.T) {
	testmode.Expensive(t)

	adm := testadmin.NewWithOptionalRuntime(t, true)

	// Create test users. Note: the first user becomes a superuser, so we let the second one own the org/project to avoid confounding effects.
	u0, _ := adm.NewUser(t)
	u1, u1Client := adm.NewUser(t)

	// Create empty test project
	projectDir := t.TempDir()
	require.NoError(t, os.MkdirAll(projectDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "rill.yaml"), []byte("olap_connector: duckdb\n"), 0644))

	// Deploy the test project.
	// NOTE: Using testcli since it's what we've got. TODO: Move to direct API calls when we have better test utilities here.
	owner := testcli.New(t, adm, u1Client.Token)
	res := owner.Run(t, "org", "create", "jwt-test")
	require.Equal(t, 0, res.ExitCode, res.Output)
	res = owner.Run(t, "project", "deploy", "--interactive=false", "--org=jwt-test", "--project=jwt-project", "--path="+projectDir)
	require.Equal(t, 0, res.ExitCode, res.Output)
	depl := adm.TriggerDeployment(t, "jwt-test", "jwt-project")
	require.NotEmpty(t, depl.RuntimeInstanceID)
	require.Equal(t, "prod", depl.Environment)

	t.Run("GetProject for project admin", func(t *testing.T) {
		resp, err := u1Client.GetProject(t.Context(), &adminv1.GetProjectRequest{
			Org:     "jwt-test",
			Project: "jwt-project",
		})
		require.NoError(t, err)

		c := decodeJWT(t, resp.Jwt)
		require.Equal(t, u1.ID, c.Subject)
		require.Equal(t, u1.Email, c.Attrs["email"])
		require.Equal(t, true, c.Attrs["admin"])

		perms := c.Instances[depl.RuntimeInstanceID]
		requireHasPerms(t, perms, runtime.ReadObjects, runtime.ReadMetrics, runtime.ReadAPI, runtime.UseAI)
		requireHasPerms(t, perms, runtime.ReadInstance, runtime.ReadResolvers, runtime.EditTrigger)
		// Prod deployment is non-editable, so no edit-repo permissions.
		requireLacksPerms(t, perms, runtime.EditRepo, runtime.ReadOLAP, runtime.ReadProfiling, runtime.ReadRepo)
	})

	t.Run("GetDeployment for project admin", func(t *testing.T) {
		resp, err := u1Client.GetDeployment(t.Context(), &adminv1.GetDeploymentRequest{
			DeploymentId: depl.ID,
		})
		require.NoError(t, err)

		c := decodeJWT(t, resp.AccessToken)
		require.Equal(t, u1.ID, c.Subject)
		require.Equal(t, u1.Email, c.Attrs["email"])
		require.Equal(t, true, c.Attrs["admin"])

		perms := c.Instances[depl.RuntimeInstanceID]
		requireHasPerms(t, perms, runtime.ReadInstance, runtime.ReadResolvers, runtime.EditTrigger)
	})

	t.Run("GetDeployment for the caller's own user ID", func(t *testing.T) {
		resp, err := u1Client.GetDeployment(t.Context(), &adminv1.GetDeploymentRequest{
			DeploymentId: depl.ID,
			For:          &adminv1.GetDeploymentRequest_UserId{UserId: u1.ID},
		})
		require.NoError(t, err)

		c := decodeJWT(t, resp.AccessToken)
		require.Equal(t, u1.ID, c.Subject)
		require.Equal(t, u1.Email, c.Attrs["email"])
	})

	// "View as" tokens evaluate security policies as the other user, but must not act as them:
	// the runtime keys per-user state such as AI conversations and connected OAuth accounts by the subject.
	t.Run("View as another user", func(t *testing.T) {
		depl, err := u1Client.GetDeployment(t.Context(), &adminv1.GetDeploymentRequest{
			DeploymentId: depl.ID,
			For:          &adminv1.GetDeploymentRequest_UserId{UserId: u0.ID},
		})
		require.NoError(t, err)
		creds, err := u1Client.GetDeploymentCredentials(t.Context(), &adminv1.GetDeploymentCredentialsRequest{
			Org:     "jwt-test",
			Project: "jwt-project",
			For:     &adminv1.GetDeploymentCredentialsRequest_UserId{UserId: u0.ID},
		})
		require.NoError(t, err)
		iframe, err := u1Client.GetIFrame(t.Context(), &adminv1.GetIFrameRequest{
			Org:        "jwt-test",
			Project:    "jwt-project",
			Navigation: true,
			For:        &adminv1.GetIFrameRequest_UserId{UserId: u0.ID},
		})
		require.NoError(t, err)

		for _, tkn := range []string{depl.AccessToken, creds.AccessToken, iframe.AccessToken} {
			c := decodeJWT(t, tkn)
			require.Empty(t, c.Subject)
			require.Equal(t, u0.ID, c.Attrs["id"])
			require.Equal(t, u0.Email, c.Attrs["email"])
		}
	})

	t.Run("GetDeployment for non-Rill email", func(t *testing.T) {
		email := "non-rill@example.com"

		resp, err := u1Client.GetDeployment(t.Context(), &adminv1.GetDeploymentRequest{
			DeploymentId: depl.ID,
			For:          &adminv1.GetDeploymentRequest_UserEmail{UserEmail: email},
		})
		require.NoError(t, err)

		c := decodeJWT(t, resp.AccessToken)
		require.Empty(t, c.Subject)
		require.Equal(t, email, c.Attrs["email"])
		require.Equal(t, false, c.Attrs["admin"])

		perms := c.Instances[depl.RuntimeInstanceID]
		requireHasPerms(t, perms, runtime.ReadObjects, runtime.ReadMetrics, runtime.ReadAPI, runtime.UseAI)
		requireLacksPerms(t, perms, runtime.EditTrigger, runtime.ReadInstance)
	})

	// GetDeployment with external user ID and custom attributes
	t.Run("GetDeployment for external user ID and custom attributes", func(t *testing.T) {
		extID := "external-customer-42"
		customAttrs, err := structpb.NewStruct(map[string]any{
			"email":     "embed@example.com",
			"tenant_id": "foo",
		})
		require.NoError(t, err)

		resp, err := u1Client.GetDeployment(t.Context(), &adminv1.GetDeploymentRequest{
			DeploymentId:   depl.ID,
			ExternalUserId: extID,
			For:            &adminv1.GetDeploymentRequest_Attributes{Attributes: customAttrs},
		})
		require.NoError(t, err)

		c := decodeJWT(t, resp.AccessToken)
		require.True(t, strings.HasPrefix(c.Subject, "ext_"))
		require.NotEqual(t, u1.ID, c.Subject)
		require.Equal(t, "embed@example.com", c.Attrs["email"])
		require.Equal(t, "foo", c.Attrs["tenant_id"])
		require.NotContains(t, c.Attrs, "admin")

		// Subject hash must be deterministic across calls with the same external id and project.
		resp2, err := u1Client.GetDeployment(t.Context(), &adminv1.GetDeploymentRequest{
			DeploymentId:   depl.ID,
			ExternalUserId: extID,
			For:            &adminv1.GetDeploymentRequest_Attributes{Attributes: customAttrs},
		})
		require.NoError(t, err)
		require.Equal(t, c.Subject, decodeJWT(t, resp2.AccessToken).Subject)
	})

	t.Run("Service tokens without for", func(t *testing.T) {
		svc, err := u1Client.CreateService(t.Context(), &adminv1.CreateServiceRequest{
			Name:            "jwt-service",
			Org:             "jwt-test",
			Project:         "jwt-project",
			ProjectRoleName: database.ProjectRoleNameAdmin,
		})
		require.NoError(t, err)
		tok, err := u1Client.IssueServiceAuthToken(t.Context(), &adminv1.IssueServiceAuthTokenRequest{
			Org:         "jwt-test",
			ServiceName: svc.Service.Name,
		})
		require.NoError(t, err)
		svcClient := adm.NewClient(t, tok.Token)

		// GetProject keeps the service as the subject.
		proj, err := svcClient.GetProject(t.Context(), &adminv1.GetProjectRequest{
			Org:     "jwt-test",
			Project: "jwt-project",
		})
		require.NoError(t, err)
		require.Equal(t, svc.Service.Id, decodeJWT(t, proj.Jwt).Subject)

		// Endpoints commonly used to issue tokens for end users must not share the service subject across them.
		depl, err := svcClient.GetDeployment(t.Context(), &adminv1.GetDeploymentRequest{
			DeploymentId: depl.ID,
		})
		require.NoError(t, err)
		require.Empty(t, decodeJWT(t, depl.AccessToken).Subject)

		creds, err := svcClient.GetDeploymentCredentials(t.Context(), &adminv1.GetDeploymentCredentialsRequest{
			Org:     "jwt-test",
			Project: "jwt-project",
		})
		require.NoError(t, err)
		require.Empty(t, decodeJWT(t, creds.AccessToken).Subject)

		iframe, err := svcClient.GetIFrame(t.Context(), &adminv1.GetIFrameRequest{
			Org:        "jwt-test",
			Project:    "jwt-project",
			Navigation: true,
		})
		require.NoError(t, err)
		require.Empty(t, decodeJWT(t, iframe.AccessToken).Subject)

		// A service embedding a dashboard for a Rill user issues the token as that user.
		iframe, err = svcClient.GetIFrame(t.Context(), &adminv1.GetIFrameRequest{
			Org:        "jwt-test",
			Project:    "jwt-project",
			Navigation: true,
			For:        &adminv1.GetIFrameRequest_UserId{UserId: u0.ID},
		})
		require.NoError(t, err)
		require.Equal(t, u0.ID, decodeJWT(t, iframe.AccessToken).Subject)
	})
}

// TestDeploymentAuthTokenRotation checks that deployment auth tokens can be rotated without the runtime holding a revoked token,
// and that reconcile re-issues a token if a deployment has none.
func TestDeploymentAuthTokenRotation(t *testing.T) {
	testmode.Expensive(t)

	adm := testadmin.NewWithOptionalRuntime(t, true)
	_, c := adm.NewUser(t)

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "rill.yaml"), []byte("olap_connector: duckdb\n"), 0644))
	owner := testcli.New(t, adm, c.Token)
	res := owner.Run(t, "org", "create", "rotate-test")
	require.Equal(t, 0, res.ExitCode, res.Output)
	res = owner.Run(t, "project", "deploy", "--interactive=false", "--org=rotate-test", "--project=rotate-project", "--path="+projectDir)
	require.Equal(t, 0, res.ExitCode, res.Output)
	depl := adm.TriggerDeployment(t, "rotate-test", "rotate-project")

	instanceToken := func() string {
		inst, err := adm.Runtime.Instance(t.Context(), depl.RuntimeInstanceID)
		require.NoError(t, err)
		for _, conn := range inst.Connectors {
			if conn.Name == inst.AdminConnector {
				return conn.Config.Fields["access_token"].GetStringValue()
			}
		}
		require.FailNow(t, "admin connector not found")
		return ""
	}
	requireOnlyValidToken := func(oldToken string) string {
		newToken := instanceToken()
		require.NotEqual(t, oldToken, newToken)
		_, err := adm.Admin.ValidateAuthTokenUncached(t.Context(), oldToken)
		require.Error(t, err)
		_, err = adm.Admin.ValidateAuthTokenUncached(t.Context(), newToken)
		require.NoError(t, err)
		n, err := adm.Admin.DB.CountDeploymentAuthTokensForDeployment(t.Context(), depl.ID)
		require.NoError(t, err)
		require.Equal(t, 1, n)
		return newToken
	}

	// Rotate a running deployment's token
	oldToken := instanceToken()
	require.NoError(t, adm.Admin.RotateDeploymentAuthTokens(t.Context(), depl))
	oldToken = requireOnlyValidToken(oldToken)

	// Reconcile re-issues a token if the runtime holds a revoked one, even if the deployment has another valid token
	other, err := adm.Admin.IssueDeploymentAuthToken(t.Context(), depl.ID, nil)
	require.NoError(t, err)
	require.NoError(t, adm.Admin.DB.DeleteDeploymentAuthTokensForDeployment(t.Context(), depl.ID, other.Token().ID.String()))
	adm.TriggerDeployment(t, "rotate-test", "rotate-project")
	newToken := requireOnlyValidToken(oldToken)

	// Reconcile is a no-op when the deployment has a token
	adm.TriggerDeployment(t, "rotate-test", "rotate-project")
	require.Equal(t, newToken, instanceToken())

	// Reconcile re-issues a token if the runtime lost it, e.g. by restarting before its provisioner had one
	inst, err := adm.Runtime.Instance(t.Context(), depl.RuntimeInstanceID)
	require.NoError(t, err)
	edited := *inst
	edited.Connectors = make([]*runtimev1.Connector, len(inst.Connectors))
	for i, c := range inst.Connectors {
		c = proto.Clone(c).(*runtimev1.Connector)
		if c.Name == inst.AdminConnector {
			delete(c.Config.Fields, "access_token")
		}
		edited.Connectors[i] = c
	}
	require.NoError(t, adm.Runtime.EditInstance(t.Context(), &edited, false))
	adm.TriggerDeployment(t, "rotate-test", "rotate-project")
	newToken = requireOnlyValidToken(newToken)

	// Starting a deployment rotates its token, since its provisioner may not have the current one
	require.NoError(t, adm.Admin.StartDeploymentInner(t.Context(), depl))
	requireOnlyValidToken(newToken)
}

// jwtPayload mirrors the subset of the runtime JWT payload that the assertions touch.
type jwtPayload struct {
	jwt.RegisteredClaims
	System    []runtime.Permission            `json:"sys,omitempty"`
	Instances map[string][]runtime.Permission `json:"ins,omitempty"`
	Attrs     map[string]any                  `json:"attr,omitempty"`
	OBO       string                          `json:"obo,omitempty"`
	Security  []json.RawMessage               `json:"sec,omitempty"`
}

func decodeJWT(t *testing.T, tok string) *jwtPayload {
	t.Helper()
	c := &jwtPayload{}
	_, _, err := jwt.NewParser().ParseUnverified(tok, c)
	require.NoError(t, err)
	return c
}

func requireHasPerms(t *testing.T, got []runtime.Permission, want ...runtime.Permission) {
	t.Helper()
	for _, p := range want {
		require.True(t, slices.Contains(got, p), "expected permission %v in %v", p, got)
	}
}

func requireLacksPerms(t *testing.T, got []runtime.Permission, unwanted ...runtime.Permission) {
	t.Helper()
	for _, p := range unwanted {
		require.False(t, slices.Contains(got, p), "did not expect permission %v in %v", p, got)
	}
}
