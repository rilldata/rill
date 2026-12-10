package server_test

import (
	"testing"
	"time"

	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/stretchr/testify/require"
)

// TestIssueRuntimeTokenForUser checks that a token issued for a user without a request (as the Slack app does)
// identifies the user the same way as the token an admin can request for that user through GetDeploymentCredentials,
// but only grants viewer permissions.
func TestIssueRuntimeTokenForUser(t *testing.T) {
	fix := testadmin.New(t)
	ctx := t.Context()

	// The first user becomes a superuser, so the second one owns the org to avoid confounding effects.
	_, _ = fix.NewUser(t)
	owner, ownerClient := fix.NewUser(t)
	member, _ := fix.NewUser(t)
	outsider, _ := fix.NewUser(t)

	org, err := ownerClient.CreateOrganization(ctx, &adminv1.CreateOrganizationRequest{Name: randomName()})
	require.NoError(t, err)
	newProject := func(t *testing.T, name string, public bool) (*database.Project, *database.Deployment) {
		_, err := ownerClient.CreateProject(ctx, &adminv1.CreateProjectRequest{
			Org:        org.Organization.Name,
			Project:    name,
			ProdSlots:  1,
			Public:     public,
			SkipDeploy: true,
		})
		require.NoError(t, err)
		depl, err := ownerClient.CreateDeployment(ctx, &adminv1.CreateDeploymentRequest{
			Org:         org.Organization.Name,
			Project:     name,
			Environment: "prod",
		})
		require.NoError(t, err)
		proj, err := fix.Admin.DB.FindProjectByName(ctx, org.Organization.Name, name)
		require.NoError(t, err)
		d, err := fix.Admin.DB.FindDeployment(ctx, depl.Deployment.Id)
		require.NoError(t, err)
		return proj, d
	}
	proj, depl := newProject(t, "private", false)
	publicProj, publicDepl := newProject(t, "public", true)

	// The member can only see one dashboard of the private project.
	_, err = ownerClient.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{
		Org:               org.Organization.Name,
		Project:           proj.Name,
		Email:             member.Email,
		Role:              "viewer",
		RestrictResources: new(true),
		Resources:         []*adminv1.ResourceName{{Type: runtime.ResourceKindExplore, Name: "sales"}},
	})
	require.NoError(t, err)

	t.Run("matches the token an admin gets for the user", func(t *testing.T) {
		for _, u := range []*database.User{owner, member} {
			tok, err := fix.Admin.IssueRuntimeTokenForUser(ctx, proj, depl, u.ID, time.Hour)
			require.NoError(t, err)
			got := decodeJWT(t, tok)

			creds, err := ownerClient.GetDeploymentCredentials(ctx, &adminv1.GetDeploymentCredentialsRequest{
				Org:     org.Organization.Name,
				Project: proj.Name,
				For:     &adminv1.GetDeploymentCredentialsRequest_UserId{UserId: u.ID},
			})
			require.NoError(t, err)
			want := decodeJWT(t, creds.AccessToken)

			require.Equal(t, u.ID, got.Subject)
			require.Equal(t, want.Subject, got.Subject)
			require.Equal(t, want.Attrs, got.Attrs)
			require.Equal(t, want.Security, got.Security)
			require.Equal(t, []runtime.Permission{runtime.ReadAPI, runtime.ReadMetrics, runtime.ReadObjects, runtime.UseAI}, got.Instances[depl.RuntimeInstanceID])
			require.Empty(t, got.System)
		}

		// The owner is a project admin, which security policies see, although the token only grants viewer permissions.
		tok, err := fix.Admin.IssueRuntimeTokenForUser(ctx, proj, depl, owner.ID, time.Hour)
		require.NoError(t, err)
		require.Equal(t, true, decodeJWT(t, tok).Attrs["admin"])

		// The member's resource restriction becomes a security rule.
		tok, err = fix.Admin.IssueRuntimeTokenForUser(ctx, proj, depl, member.ID, time.Hour)
		require.NoError(t, err)
		require.NotEmpty(t, decodeJWT(t, tok).Security)
	})

	t.Run("denies users without access", func(t *testing.T) {
		_, err := fix.Admin.IssueRuntimeTokenForUser(ctx, proj, depl, outsider.ID, time.Hour)
		require.ErrorIs(t, err, admin.ErrNoProdAccess)
	})

	t.Run("allows anyone on a public project", func(t *testing.T) {
		tok, err := fix.Admin.IssueRuntimeTokenForUser(ctx, publicProj, publicDepl, outsider.ID, time.Hour)
		require.NoError(t, err)
		c := decodeJWT(t, tok)
		require.Equal(t, outsider.ID, c.Subject)
		require.Equal(t, outsider.Email, c.Attrs["email"])
		require.Equal(t, false, c.Attrs["admin"])
	})

	t.Run("only issues tokens for production deployments of the project", func(t *testing.T) {
		_, err := fix.Admin.IssueRuntimeTokenForUser(ctx, proj, publicDepl, owner.ID, time.Hour)
		require.Error(t, err)
	})
}
