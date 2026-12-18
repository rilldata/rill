package server_test

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/admin/client"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/jobs/river"
	"github.com/rilldata/rill/admin/testadmin"
	"github.com/rilldata/rill/cli/testcli"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/testruntime/testmode"
	riverqueue "github.com/riverqueue/river"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestEmbedUsers tests that project admins can list embed users and the resources they created.
func TestEmbedUsers(t *testing.T) {
	testmode.Expensive(t)

	adm := testadmin.NewWithOptionalRuntime(t, true)

	// The first user becomes a superuser, so we let the second one own the org/project to avoid confounding effects.
	_, _ = adm.NewUser(t)
	_, ownerClient := adm.NewUser(t)

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "rill.yaml"), []byte("olap_connector: duckdb\n"), 0644))
	owner := testcli.New(t, adm, ownerClient.Token)
	res := owner.Run(t, "org", "create", "embed-users-test")
	require.Equal(t, 0, res.ExitCode, res.Output)
	res = owner.Run(t, "project", "deploy", "--interactive=false", "--org=embed-users-test", "--project=embed-users-project", "--path="+projectDir)
	require.Equal(t, 0, res.ExitCode, res.Output)

	// Personal canvases are parsed by the runtime, so the deployment needs one.
	depl := adm.TriggerDeployment(t, "embed-users-test", "embed-users-project")
	require.NoError(t, adm.Runtime.WaitUntilIdle(t.Context(), depl.RuntimeInstanceID, false))

	// embedClient calls GetIFrame, which creates the embed user, and returns a client using the iframe's admin token.
	embedClient := func(t *testing.T, externalUserID, email string) *client.Client {
		req := &adminv1.GetIFrameRequest{
			Org:            "embed-users-test",
			Project:        "embed-users-project",
			Navigation:     true,
			ExternalUserId: externalUserID,
		}
		if email != "" {
			req.For = &adminv1.GetIFrameRequest_UserEmail{UserEmail: email}
		}
		resp, err := ownerClient.GetIFrame(t.Context(), req)
		require.NoError(t, err)
		u, err := url.Parse(resp.IframeSrc)
		require.NoError(t, err)
		tkn := u.Query().Get("admin_token")
		require.NotEmpty(t, tkn)
		return adm.NewClient(t, tkn)
	}

	alice := embedClient(t, "tenant1:alice", "alice@example.com")
	_ = embedClient(t, "tenant1:bob", "bob@example.com")
	_ = embedClient(t, "tenant2:carol", "")

	canvas, err := alice.CreatePersonalFile(t.Context(), &adminv1.CreatePersonalFileRequest{
		Org:         "embed-users-test",
		Project:     "embed-users-project",
		Kind:        runtime.ResourceKindCanvas,
		DisplayName: "Alice's canvas",
	})
	require.NoError(t, err)
	bookmark, err := alice.CreateBookmark(t.Context(), &adminv1.CreateBookmarkRequest{
		DisplayName:  "Alice's bookmark",
		ResourceKind: runtime.ResourceKindExplore,
		ResourceName: "dash",
	})
	require.NoError(t, err)

	list := func(t *testing.T, c *client.Client, searchPattern, pageToken string, pageSize uint32) (*adminv1.ListEmbedUsersResponse, error) {
		return c.ListEmbedUsers(t.Context(), &adminv1.ListEmbedUsersRequest{
			Org:           "embed-users-test",
			Project:       "embed-users-project",
			SearchPattern: searchPattern,
			PageToken:     pageToken,
			PageSize:      pageSize,
		})
	}

	t.Run("admins can list embed users with counts", func(t *testing.T) {
		resp, err := list(t, ownerClient, "", "", 0)
		require.NoError(t, err)
		require.Len(t, resp.Users, 3)
		require.Equal(t, "tenant1:alice", resp.Users[0].ExternalUserId)
		require.Equal(t, "alice@example.com", resp.Users[0].Email)
		require.EqualValues(t, 1, resp.Users[0].CanvasesCount)
		require.EqualValues(t, 1, resp.Users[0].BookmarksCount)
		require.EqualValues(t, 0, resp.Users[0].ReportsCount)
		require.Equal(t, "tenant1:bob", resp.Users[1].ExternalUserId)
		require.EqualValues(t, 0, resp.Users[1].CanvasesCount)
		require.EqualValues(t, 0, resp.Users[1].BookmarksCount)
		require.Equal(t, "tenant2:carol", resp.Users[2].ExternalUserId)
		require.Empty(t, resp.Users[2].Email)
	})

	t.Run("pagination", func(t *testing.T) {
		resp, err := list(t, ownerClient, "", "", 2)
		require.NoError(t, err)
		require.Len(t, resp.Users, 2)
		require.NotEmpty(t, resp.NextPageToken)
		resp, err = list(t, ownerClient, "", resp.NextPageToken, 2)
		require.NoError(t, err)
		require.Len(t, resp.Users, 1)
		require.Equal(t, "tenant2:carol", resp.Users[0].ExternalUserId)
		require.Empty(t, resp.NextPageToken)
	})

	t.Run("search matches external user ID and email", func(t *testing.T) {
		resp, err := list(t, ownerClient, "%tenant1:%", "", 0)
		require.NoError(t, err)
		require.Len(t, resp.Users, 2)
		resp, err = list(t, ownerClient, "%BOB@%", "", 0)
		require.NoError(t, err)
		require.Len(t, resp.Users, 1)
		require.Equal(t, "tenant1:bob", resp.Users[0].ExternalUserId)
	})

	t.Run("admins can list an embed user's resources", func(t *testing.T) {
		users, err := list(t, ownerClient, "%alice%", "", 0)
		require.NoError(t, err)
		require.Len(t, users.Users, 1)

		resp, err := ownerClient.ListEmbedUserResources(t.Context(), &adminv1.ListEmbedUserResourcesRequest{
			Org:     "embed-users-test",
			Project: "embed-users-project",
			Id:      users.Users[0].Id,
		})
		require.NoError(t, err)
		require.Len(t, resp.Resources, 1)
		require.Equal(t, runtime.ResourceKindCanvas, resp.Resources[0].Kind)
		require.Equal(t, canvas.Name, resp.Resources[0].Name)
		require.Equal(t, "Alice's canvas", resp.Resources[0].DisplayName)
		require.Len(t, resp.Bookmarks, 1)
		require.Equal(t, bookmark.Bookmark.Id, resp.Bookmarks[0].Id)
	})

	t.Run("embed users can't list or delete embed users", func(t *testing.T) {
		_, err := list(t, alice, "", "", 0)
		require.Equal(t, codes.PermissionDenied, status.Code(err))
		_, err = alice.DeleteEmbedUser(t.Context(), &adminv1.DeleteEmbedUserRequest{Org: "embed-users-test", Project: "embed-users-project", Id: "any"})
		require.Equal(t, codes.PermissionDenied, status.Code(err))
	})

	// Runs last, since it deletes alice.
	t.Run("admins can delete an embed user and their resources", func(t *testing.T) {
		users, err := list(t, ownerClient, "%alice%", "", 0)
		require.NoError(t, err)
		require.Len(t, users.Users, 1)
		aliceID := users.Users[0].Id

		_, err = ownerClient.DeleteEmbedUser(t.Context(), &adminv1.DeleteEmbedUserRequest{Org: "embed-users-test", Project: "embed-users-project", Id: aliceID})
		require.NoError(t, err)

		// While deleting, the user is listed as deleting, and their embed token can't create resources.
		users, err = list(t, ownerClient, "%alice%", "", 0)
		require.NoError(t, err)
		require.Len(t, users.Users, 1)
		require.True(t, users.Users[0].Deleting)
		_, err = alice.CreateBookmark(t.Context(), &adminv1.CreateBookmarkRequest{DisplayName: "Too late", ResourceKind: runtime.ResourceKindExplore, ResourceName: "dash"})
		require.Equal(t, codes.Unauthenticated, status.Code(err))
		_, err = ownerClient.GetIFrame(t.Context(), &adminv1.GetIFrameRequest{Org: "embed-users-test", Project: "embed-users-project", ExternalUserId: "tenant1:alice"})
		require.Equal(t, codes.FailedPrecondition, status.Code(err))

		// The fixture doesn't run river workers, so run the enqueued job's worker directly.
		err = river.NewDeleteEmbedUserWorker(adm.Admin).Work(t.Context(), &riverqueue.Job[river.DeleteEmbedUserArgs]{
			Args: river.DeleteEmbedUserArgs{EmbedUserID: aliceID, DeletedOn: time.Now()},
		})
		require.NoError(t, err)

		users, err = list(t, ownerClient, "", "", 0)
		require.NoError(t, err)
		require.Len(t, users.Users, 2)
		proj, err := adm.Admin.DB.FindProjectByName(t.Context(), "embed-users-test", "embed-users-project")
		require.NoError(t, err)
		vf, err := adm.Admin.DB.FindVirtualFile(t.Context(), proj.ID, "prod", "personal/"+canvas.Name+".yaml")
		require.NoError(t, err)
		require.True(t, vf.Deleted)
		_, err = adm.Admin.DB.FindBookmark(t.Context(), bookmark.Bookmark.Id)
		require.ErrorIs(t, err, database.ErrNotFound)

		// The next iframe recreates the user without their old resources.
		newAlice := embedClient(t, "tenant1:alice", "alice@example.com")
		users, err = list(t, ownerClient, "%alice%", "", 0)
		require.NoError(t, err)
		require.Len(t, users.Users, 1)
		require.False(t, users.Users[0].Deleting)
		require.Zero(t, users.Users[0].CanvasesCount)
		require.Zero(t, users.Users[0].BookmarksCount)

		// Only the recreated user's token works, even though the user has the same ID.
		_, err = alice.CreateBookmark(t.Context(), &adminv1.CreateBookmarkRequest{DisplayName: "Stale", ResourceKind: runtime.ResourceKindExplore, ResourceName: "dash"})
		require.Equal(t, codes.Unauthenticated, status.Code(err))
		_, err = newAlice.CreateBookmark(t.Context(), &adminv1.CreateBookmarkRequest{DisplayName: "Fresh", ResourceKind: runtime.ResourceKindExplore, ResourceName: "dash"})
		require.NoError(t, err)

		// Tokens issued before the creation time was added to them only work if they were issued after the user was created.
		embedUser, err := adm.Admin.DB.FindEmbedUser(t.Context(), aliceID)
		require.NoError(t, err)
		legacyClient := func(issuedOn time.Time) *client.Client {
			tkn, err := adm.Issuer.SignClaims(&admin.EmbedToken{
				RegisteredClaims: jwt.RegisteredClaims{
					Subject:   aliceID,
					Audience:  jwt.ClaimStrings{"rill:admin:embed"},
					IssuedAt:  jwt.NewNumericDate(issuedOn),
					ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
				},
				ProjectID:   proj.ID,
				EmbedUserID: aliceID,
			})
			require.NoError(t, err)
			return adm.NewClient(t, tkn)
		}
		_, err = legacyClient(embedUser.CreatedOn.Add(-time.Second)).CreateBookmark(t.Context(), &adminv1.CreateBookmarkRequest{DisplayName: "Stale legacy", ResourceKind: runtime.ResourceKindExplore, ResourceName: "dash"})
		require.Equal(t, codes.Unauthenticated, status.Code(err))
		_, err = legacyClient(time.Now()).CreateBookmark(t.Context(), &adminv1.CreateBookmarkRequest{DisplayName: "Fresh legacy", ResourceKind: runtime.ResourceKindExplore, ResourceName: "dash"})
		require.NoError(t, err)
	})
}
