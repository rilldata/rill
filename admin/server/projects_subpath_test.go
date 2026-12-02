package server_test

import (
	"testing"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestProjectSubpathValidation(t *testing.T) {
	fix := testadmin.New(t)
	u, uc := fix.NewUser(t)

	org, err := uc.CreateOrganization(t.Context(), &adminv1.CreateOrganizationRequest{Name: randomName()})
	require.NoError(t, err)

	invalid := []string{"..", "../../..", "projects/../../x", "/../x", ".git", "projects/.git"}

	t.Run("create", func(t *testing.T) {
		for _, subpath := range invalid {
			_, err := uc.CreateProject(t.Context(), &adminv1.CreateProjectRequest{
				Org:        org.Organization.Name,
				Project:    randomName(),
				Subpath:    subpath,
				SkipDeploy: true,
			})
			require.Error(t, err, "subpath %q", subpath)
			require.Equal(t, codes.InvalidArgument, status.Code(err), "subpath %q", subpath)
		}

		// A valid subpath is stored in its canonical form.
		res, err := uc.CreateProject(t.Context(), &adminv1.CreateProjectRequest{
			Org:        org.Organization.Name,
			Project:    randomName(),
			Subpath:    "/projects/./baz/",
			SkipDeploy: true,
		})
		require.NoError(t, err)
		require.Equal(t, "projects/baz", res.Project.Subpath)
	})

	t.Run("fingerprint", func(t *testing.T) {
		// Insert directly, since creating a project on a GitHub remote through the API needs GitHub access.
		dbOrg, err := fix.Admin.DB.FindOrganizationByName(t.Context(), org.Organization.Name)
		require.NoError(t, err)
		remote := "https://github.com/example/monorepo.git"
		proj, err := fix.Admin.CreateProject(t.Context(), dbOrg, &database.InsertProjectOptions{
			OrganizationID:  dbOrg.ID,
			Name:            randomName(),
			CreatedByUserID: &u.ID,
			GitRemote:       &remote,
			Subpath:         "projects/qux",
		}, false)
		require.NoError(t, err)

		// The CLI sends the subpath as the user typed it.
		for _, subpath := range []string{"projects/qux", "./projects/qux", "projects/qux/", "/projects/qux"} {
			res, err := uc.ListProjectsForFingerprint(t.Context(), &adminv1.ListProjectsForFingerprintRequest{
				GitRemote: remote,
				SubPath:   subpath,
			})
			require.NoError(t, err, "subpath %q", subpath)
			require.Len(t, res.Projects, 1, "subpath %q", subpath)
			require.Equal(t, proj.ID, res.Projects[0].Id, "subpath %q", subpath)
			require.Equal(t, subpath, res.Projects[0].Subpath, "released CLIs compare it with the flag verbatim")
		}
	})

	t.Run("update", func(t *testing.T) {
		proj, err := uc.CreateProject(t.Context(), &adminv1.CreateProjectRequest{
			Org:        org.Organization.Name,
			Project:    randomName(),
			Subpath:    "projects/foo",
			SkipDeploy: true,
		})
		require.NoError(t, err)

		for _, subpath := range invalid {
			_, err := uc.UpdateProject(t.Context(), &adminv1.UpdateProjectRequest{
				Org:     org.Organization.Name,
				Project: proj.Project.Name,
				Subpath: &subpath,
			})
			require.Error(t, err, "subpath %q", subpath)
			require.Equal(t, codes.InvalidArgument, status.Code(err), "subpath %q", subpath)
		}

		// Valid subpaths, including the forms the CLI sends, are still accepted, and stored in their canonical form.
		for _, tc := range []struct{ subpath, stored string }{
			{"projects/bar", "projects/bar"},
			{"./projects/bar", "projects/bar"},
			{"projects/bar/", "projects/bar"},
			{"/projects/bar", "projects/bar"},
			{"a/../projects/bar", "projects/bar"},
			{"", ""},
		} {
			res, err := uc.UpdateProject(t.Context(), &adminv1.UpdateProjectRequest{
				Org:     org.Organization.Name,
				Project: proj.Project.Name,
				Subpath: &tc.subpath,
			})
			require.NoError(t, err, "subpath %q", tc.subpath)
			require.Equal(t, tc.stored, res.Project.Subpath, "subpath %q", tc.subpath)
		}
	})
}
