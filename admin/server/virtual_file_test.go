package server_test

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rilldata/rill/admin/client"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/testadmin"
	"github.com/rilldata/rill/cli/testcli"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/testruntime/testmode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gopkg.in/yaml.v3"
)

func TestSavePersonalFileForUser(t *testing.T) {
	ctx := context.Background()
	fix := testadmin.New(t)
	rt := newFakeRuntime(t)

	// A project with an admin, a viewer and a primary deployment whose token acts on behalf of users.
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
	viewerUser, viewer := fix.NewUser(t)
	_, err = admin.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{
		Org:     org.Organization.Name,
		Project: proj.Project.Name,
		Email:   viewerUser.Email,
		Role:    database.ProjectRoleNameViewer,
	})
	require.NoError(t, err)
	outsiderUser, _ := fix.NewUser(t)
	depl := newTestDeployment(t, fix, proj.Project.Id, rt.host, true)

	// A deployment of the same project that isn't the primary one, and a deployment of another project.
	branchDepl := newTestDeployment(t, fix, proj.Project.Id, rt.host, false)
	proj2, err := admin.CreateProject(ctx, &adminv1.CreateProjectRequest{
		Org:        org.Organization.Name,
		Project:    "proj2",
		ProdSlots:  1,
		SkipDeploy: true,
	})
	require.NoError(t, err)
	otherDepl := newTestDeployment(t, fix, proj2.Project.Id, rt.host, true)

	// A personal canvas owned by the admin.
	dbProj, err := fix.Admin.DB.FindProject(ctx, proj.Project.Id)
	require.NoError(t, err)
	adminUserID := *dbProj.CreatedByUserID
	err = fix.Admin.DB.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{
		ProjectID:   proj.Project.Id,
		Environment: "prod",
		Path:        "personal/admin-canvas.yaml",
		OwnerID:     &adminUserID,
		Data:        []byte("type: canvas\nrows: []\n"),
	})
	require.NoError(t, err)

	save := func(c *client.Client, projectID, userID, name string) (*adminv1.SavePersonalFileForUserResponse, error) {
		return c.SavePersonalFileForUser(ctx, &adminv1.SavePersonalFileForUserRequest{
			ProjectId:   projectID,
			UserId:      userID,
			Kind:        runtime.ResourceKindCanvas,
			Name:        name,
			DisplayName: "Sales",
			Revision:    "some-revision",
			// The caller tries to take over the file and share it.
			Yaml: "type: canvas\nrows: []\nannotations:\n  admin_owner_user_id: " + adminUserID + "\n  admin_shared: \"true\"\n",
		})
	}

	t.Run("a user cannot save on behalf of another user", func(t *testing.T) {
		_, err := save(viewer, proj.Project.Id, adminUserID, "")
		requireCode(t, codes.PermissionDenied, err)
	})

	t.Run("a deployment cannot save to another project", func(t *testing.T) {
		_, err := save(otherDepl, proj.Project.Id, viewerUser.ID, "")
		requireCode(t, codes.PermissionDenied, err)
	})

	t.Run("only the primary deployment can save", func(t *testing.T) {
		_, err := save(branchDepl, proj.Project.Id, viewerUser.ID, "")
		requireCode(t, codes.PermissionDenied, err)
	})

	t.Run("the owner must be a user", func(t *testing.T) {
		_, err := save(depl, proj.Project.Id, "ext_8c1f0c2b", "")
		requireCode(t, codes.PermissionDenied, err)
	})

	t.Run("the owner must have access to the project", func(t *testing.T) {
		_, err := save(depl, proj.Project.Id, outsiderUser.ID, "")
		requireCode(t, codes.PermissionDenied, err)
	})

	t.Run("a user cannot edit another user's personal file", func(t *testing.T) {
		_, err := save(depl, proj.Project.Id, viewerUser.ID, "admin-canvas")
		requireCode(t, codes.PermissionDenied, err)
	})

	t.Run("editing a missing personal file fails", func(t *testing.T) {
		_, err := save(depl, proj.Project.Id, viewerUser.ID, "missing-canvas")
		requireCode(t, codes.NotFound, err)
	})

	t.Run("names outside the generated alphabet are rejected", func(t *testing.T) {
		_, err := save(depl, proj.Project.Id, viewerUser.ID, "../admin-canvas")
		requireCode(t, codes.InvalidArgument, err)
	})

	t.Run("only canvases are supported", func(t *testing.T) {
		_, err := depl.SavePersonalFileForUser(ctx, &adminv1.SavePersonalFileForUserRequest{
			ProjectId:   proj.Project.Id,
			UserId:      viewerUser.ID,
			Kind:        runtime.ResourceKindExplore,
			DisplayName: "Sales",
			Yaml:        "type: explore\n",
		})
		requireCode(t, codes.InvalidArgument, err)
	})

	t.Run("creates a private canvas owned by the user", func(t *testing.T) {
		res, err := save(depl, proj.Project.Id, viewerUser.ID, "")
		require.NoError(t, err)
		require.Regexp(t, `^sales-[0-9a-f]{8}$`, res.Name)
		require.Equal(t, fmt.Sprintf("%s/%s/%s/canvas/%s", fix.Admin.URLs.Frontend(), org.Organization.Name, proj.Project.Name, res.Name), res.Url)

		vf, err := fix.Admin.DB.FindVirtualFile(ctx, proj.Project.Id, "prod", "personal/"+res.Name+".yaml")
		require.NoError(t, err)
		require.Equal(t, viewerUser.ID, *vf.OwnerID)
		doc := parsePersonalFile(t, vf.Data)
		require.Equal(t, "canvas", doc.Type)
		require.Equal(t, "Sales", doc.DisplayName)
		require.Equal(t, viewerUser.ID, doc.Annotations["admin_owner_user_id"])
		require.NotContains(t, doc.Annotations, "admin_shared")
		require.NotEmpty(t, res.Revision)
		require.Equal(t, doc.Annotations["admin_nonce"], res.Revision)
	})

	t.Run("a stored save returns its name and revision without depending on the parser", func(t *testing.T) {
		// The runtime calling the RPC reconciles its project parser itself, so a runtime that can't take triggers doesn't fail the save.
		rt.failTriggers.Store(true)
		defer rt.failTriggers.Store(false)
		triggers := rt.triggers.Load()

		created, err := save(depl, proj.Project.Id, viewerUser.ID, "")
		require.NoError(t, err)
		require.NotEmpty(t, created.Name)
		require.NotEmpty(t, created.Revision)
		edited, err := depl.SavePersonalFileForUser(ctx, &adminv1.SavePersonalFileForUserRequest{
			ProjectId: proj.Project.Id,
			UserId:    viewerUser.ID,
			Kind:      runtime.ResourceKindCanvas,
			Name:      created.Name,
			Yaml:      "type: canvas\nrows: []\n",
			Revision:  created.Revision,
		})
		require.NoError(t, err)
		require.NotEqual(t, created.Revision, edited.Revision)
		require.Equal(t, triggers, rt.triggers.Load())
	})

	t.Run("a retried create overwrites the file of the first attempt", func(t *testing.T) {
		create := func(requestID, yaml string) (*adminv1.SavePersonalFileForUserResponse, error) {
			return depl.SavePersonalFileForUser(ctx, &adminv1.SavePersonalFileForUserRequest{
				ProjectId:   proj.Project.Id,
				UserId:      viewerUser.ID,
				Kind:        runtime.ResourceKindCanvas,
				DisplayName: "Revenue",
				Yaml:        yaml,
				RequestId:   requestID,
			})
		}
		countFiles := func() int {
			files, err := fix.Admin.DB.FindVirtualFilesByOwner(ctx, proj.Project.Id, "prod", viewerUser.ID)
			require.NoError(t, err)
			return len(files)
		}
		before := countFiles()

		// The first attempt saves the file, but the caller doesn't get the response, so it retries.
		first, err := create("request-1", "type: canvas\nrows: []\n")
		require.NoError(t, err)
		require.Equal(t, before+1, countFiles())

		// The retry saves its YAML to the same file.
		res, err := create("request-1", "type: canvas\nrows: []\nmax_width: 1200\n")
		require.NoError(t, err)
		require.Equal(t, first.Name, res.Name)
		require.Equal(t, before+1, countFiles())
		vf, err := fix.Admin.DB.FindVirtualFile(ctx, proj.Project.Id, "prod", "personal/"+res.Name+".yaml")
		require.NoError(t, err)
		require.Contains(t, string(vf.Data), "max_width: 1200")
		doc := parsePersonalFile(t, vf.Data)
		require.Equal(t, "Revenue", doc.DisplayName)
		require.Equal(t, res.Revision, doc.Annotations["admin_nonce"])

		// It still finds the file on a further retry, and another request creates another file.
		again, err := create("request-1", "type: canvas\nrows: []\n")
		require.NoError(t, err)
		require.Equal(t, res.Name, again.Name)
		other, err := create("request-2", "type: canvas\nrows: []\n")
		require.NoError(t, err)
		require.NotEqual(t, res.Name, other.Name)
		require.Equal(t, before+2, countFiles())
	})

	t.Run("attempts of a create that run concurrently create a single file", func(t *testing.T) {
		files, err := fix.Admin.DB.FindVirtualFilesByOwner(ctx, proj.Project.Id, "prod", viewerUser.ID)
		require.NoError(t, err)
		before := len(files)

		const attempts = 8
		names := make([]string, attempts)
		var wg sync.WaitGroup
		for i := range attempts {
			wg.Add(1)
			go func() {
				defer wg.Done()
				res, err := depl.SavePersonalFileForUser(ctx, &adminv1.SavePersonalFileForUserRequest{
					ProjectId:   proj.Project.Id,
					UserId:      viewerUser.ID,
					Kind:        runtime.ResourceKindCanvas,
					DisplayName: "Concurrent",
					Yaml:        "type: canvas\nrows: []\n",
					RequestId:   "concurrent-request",
				})
				if assert.NoError(t, err) {
					names[i] = res.Name
				}
			}()
		}
		wg.Wait()

		for _, name := range names {
			require.Equal(t, names[0], name)
		}
		files, err = fix.Admin.DB.FindVirtualFilesByOwner(ctx, proj.Project.Id, "prod", viewerUser.ID)
		require.NoError(t, err)
		require.Len(t, files, before+1)
	})

	t.Run("editing requires the revision the YAML was derived from", func(t *testing.T) {
		res, err := save(depl, proj.Project.Id, viewerUser.ID, "")
		require.NoError(t, err)
		_, err = depl.SavePersonalFileForUser(ctx, &adminv1.SavePersonalFileForUserRequest{
			ProjectId: proj.Project.Id,
			UserId:    viewerUser.ID,
			Kind:      runtime.ResourceKindCanvas,
			Name:      res.Name,
			Yaml:      "type: canvas\nrows: []\n",
		})
		requireCode(t, codes.InvalidArgument, err)
	})

	t.Run("editing does not overwrite a change made since the revision", func(t *testing.T) {
		created, err := save(depl, proj.Project.Id, viewerUser.ID, "")
		require.NoError(t, err)
		path := "personal/" + created.Name + ".yaml"
		edit := func(revision, displayName string) (*adminv1.SavePersonalFileForUserResponse, error) {
			return depl.SavePersonalFileForUser(ctx, &adminv1.SavePersonalFileForUserRequest{
				ProjectId: proj.Project.Id,
				UserId:    viewerUser.ID,
				Kind:      runtime.ResourceKindCanvas,
				Name:      created.Name,
				Yaml:      "type: canvas\ndisplay_name: " + displayName + "\nrows: []\n",
				Revision:  revision,
			})
		}

		// Saving on top of the revision it returned works, and returns a new revision.
		edited, err := edit(created.Revision, "Sales by campus")
		require.NoError(t, err)
		require.NotEmpty(t, edited.Revision)
		require.NotEqual(t, created.Revision, edited.Revision)

		// Meanwhile, the user edits it in the browser, which saves it with a new nonce.
		err = fix.Admin.DB.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{
			ProjectID:   proj.Project.Id,
			Environment: "prod",
			Path:        path,
			OwnerID:     &viewerUser.ID,
			Data:        []byte("type: canvas\ndisplay_name: Edited in the browser\nrows: []\nannotations:\n  admin_owner_user_id: " + viewerUser.ID + "\n  admin_nonce: edited-in-the-browser\n"),
		})
		require.NoError(t, err)

		// A save derived from the revision before the browser edit fails and keeps the browser edit.
		_, err = edit(edited.Revision, "Sales by country")
		requireCode(t, codes.Aborted, err)
		vf, err := fix.Admin.DB.FindVirtualFile(ctx, proj.Project.Id, "prod", path)
		require.NoError(t, err)
		require.Equal(t, "Edited in the browser", parsePersonalFile(t, vf.Data).DisplayName)

		// A save derived from the browser edit works.
		_, err = edit("edited-in-the-browser", "Sales by country")
		require.NoError(t, err)
	})

	t.Run("editing keeps the sharing state and the owner", func(t *testing.T) {
		res, err := save(depl, proj.Project.Id, viewerUser.ID, "")
		require.NoError(t, err)
		path := "personal/" + res.Name + ".yaml"

		// The user shares it from the UI.
		err = fix.Admin.DB.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{
			ProjectID:   proj.Project.Id,
			Environment: "prod",
			Path:        path,
			OwnerID:     &viewerUser.ID,
			Data:        []byte("type: canvas\nrows: []\nannotations:\n  admin_owner_user_id: " + viewerUser.ID + "\n  admin_shared: \"true\"\n  admin_nonce: shared-in-the-ui\n"),
		})
		require.NoError(t, err)

		// The edit can neither unshare it nor change its owner, and its display name comes from the YAML.
		_, err = depl.SavePersonalFileForUser(ctx, &adminv1.SavePersonalFileForUserRequest{
			ProjectId:   proj.Project.Id,
			UserId:      viewerUser.ID,
			Kind:        runtime.ResourceKindCanvas,
			Name:        res.Name,
			DisplayName: "Ignored on edit",
			Revision:    "shared-in-the-ui",
			Yaml:        "type: canvas\ndisplay_name: Sales by campus\nrows: []\nannotations:\n  admin_owner_user_id: " + adminUserID + "\n  admin_shared: \"false\"\n",
		})
		require.NoError(t, err)

		vf, err := fix.Admin.DB.FindVirtualFile(ctx, proj.Project.Id, "prod", path)
		require.NoError(t, err)
		require.Equal(t, viewerUser.ID, *vf.OwnerID)
		doc := parsePersonalFile(t, vf.Data)
		require.Equal(t, "Sales by campus", doc.DisplayName)
		require.Equal(t, viewerUser.ID, doc.Annotations["admin_owner_user_id"])
		require.Equal(t, "true", doc.Annotations["admin_shared"])
	})
}

func TestUpdateVirtualFileDataIfUnchanged(t *testing.T) {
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

	const path = "personal/sales.yaml"
	put := func(data string) *database.VirtualFile {
		err := fix.Admin.DB.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{ProjectID: proj.Project.Id, Environment: "prod", Path: path, Data: []byte(data)})
		require.NoError(t, err)
		vf, err := fix.Admin.DB.FindVirtualFile(ctx, proj.Project.Id, "prod", path)
		require.NoError(t, err)
		return vf
	}

	// Updating the version that was read succeeds.
	read := put("v1")
	require.NoError(t, fix.Admin.DB.UpdateVirtualFileDataIfUnchanged(ctx, &database.UpdateVirtualFileDataOptions{ProjectID: proj.Project.Id, Environment: "prod", Path: path, Data: []byte("v2"), UpdatedOn: read.UpdatedOn}))

	// Updating a version that changed since it was read fails, and keeps the concurrent change.
	read = put("v3")
	time.Sleep(time.Millisecond) // Ensures the concurrent change gets a different updated_on
	put("shared concurrently")
	err = fix.Admin.DB.UpdateVirtualFileDataIfUnchanged(ctx, &database.UpdateVirtualFileDataOptions{ProjectID: proj.Project.Id, Environment: "prod", Path: path, Data: []byte("v4"), UpdatedOn: read.UpdatedOn})
	require.ErrorIs(t, err, database.ErrNotFound)
	vf, err := fix.Admin.DB.FindVirtualFile(ctx, proj.Project.Id, "prod", path)
	require.NoError(t, err)
	require.Equal(t, "shared concurrently", string(vf.Data))

	// Updating with data over the size limit for virtual files fails, as it does when creating them.
	read = put("v5")
	err = fix.Admin.DB.UpdateVirtualFileDataIfUnchanged(ctx, &database.UpdateVirtualFileDataOptions{ProjectID: proj.Project.Id, Environment: "prod", Path: path, Data: make([]byte, 131073), UpdatedOn: read.UpdatedOn})
	require.ErrorIs(t, err, database.ErrValidation)

	// Updating a deleted file fails instead of restoring it.
	put("v5")
	require.NoError(t, fix.Admin.DB.UpdateVirtualFileDeleted(ctx, proj.Project.Id, "prod", path))
	deleted, err := fix.Admin.DB.FindVirtualFile(ctx, proj.Project.Id, "prod", path)
	require.NoError(t, err)
	err = fix.Admin.DB.UpdateVirtualFileDataIfUnchanged(ctx, &database.UpdateVirtualFileDataOptions{ProjectID: proj.Project.Id, Environment: "prod", Path: path, Data: []byte("v6"), UpdatedOn: deleted.UpdatedOn})
	require.ErrorIs(t, err, database.ErrNotFound)
}

// fakeRuntime is a runtime that only answers the calls the admin service makes when saving a personal file:
// it reports that no canvas exists yet, and counts parser triggers.
type fakeRuntime struct {
	runtimev1.UnimplementedRuntimeServiceServer
	host         string
	triggers     atomic.Int64
	failTriggers atomic.Bool // Makes parser triggers fail
}

func newFakeRuntime(t *testing.T) *fakeRuntime {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	rt := &fakeRuntime{host: "http://" + lis.Addr().String()}
	srv := grpc.NewServer()
	runtimev1.RegisterRuntimeServiceServer(srv, rt)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return rt
}

func (r *fakeRuntime) GetResource(ctx context.Context, req *runtimev1.GetResourceRequest) (*runtimev1.GetResourceResponse, error) {
	return nil, status.Error(codes.NotFound, "resource not found")
}

func (r *fakeRuntime) CreateTrigger(ctx context.Context, req *runtimev1.CreateTriggerRequest) (*runtimev1.CreateTriggerResponse, error) {
	if r.failTriggers.Load() {
		return nil, status.Error(codes.Internal, "failed to create trigger")
	}
	r.triggers.Add(1)
	return &runtimev1.CreateTriggerResponse{}, nil
}

type personalFileDoc struct {
	Type        string         `yaml:"type"`
	DisplayName string         `yaml:"display_name"`
	Annotations map[string]any `yaml:"annotations"`
}

func parsePersonalFile(t *testing.T, data []byte) personalFileDoc {
	var doc personalFileDoc
	require.NoError(t, yaml.Unmarshal(data, &doc))
	return doc
}

// newTestDeployment inserts a prod deployment for the project, optionally makes it the primary deployment, and returns a client authenticated with its token.
func newTestDeployment(t *testing.T, fix *testadmin.Fixture, projectID, runtimeHost string, primary bool) *client.Client {
	ctx := t.Context()
	depl, err := fix.Admin.DB.InsertDeployment(ctx, &database.InsertDeploymentOptions{
		ProjectID:         projectID,
		Environment:       "prod",
		Branch:            "main",
		RuntimeHost:       runtimeHost,
		RuntimeInstanceID: "test-" + randomName(),
		RuntimeAudience:   "http://localhost:8081",
		Status:            database.DeploymentStatusRunning,
		DesiredStatus:     database.DeploymentStatusRunning,
	})
	require.NoError(t, err)

	if primary {
		proj, err := fix.Admin.DB.FindProject(ctx, projectID)
		require.NoError(t, err)
		_, err = fix.Admin.DB.UpdateProject(ctx, projectID, &database.UpdateProjectOptions{
			Name:                 proj.Name,
			Description:          proj.Description,
			Public:               proj.Public,
			DirectoryName:        proj.DirectoryName,
			ArchiveAssetID:       proj.ArchiveAssetID,
			GitRemote:            proj.GitRemote,
			GithubInstallationID: proj.GithubInstallationID,
			GithubRepoID:         proj.GithubRepoID,
			ManagedGitRepoID:     proj.ManagedGitRepoID,
			Provisioner:          proj.Provisioner,
			ProdVersion:          proj.ProdVersion,
			PrimaryBranch:        proj.PrimaryBranch,
			Subpath:              proj.Subpath,
			ProdSlots:            proj.ProdSlots,
			ProdTTLSeconds:       proj.ProdTTLSeconds,
			PrimaryDeploymentID:  &depl.ID,
			DevSlots:             proj.DevSlots,
			DevTTLSeconds:        proj.DevTTLSeconds,
			OverrideDiskGB:       proj.OverrideDiskGB,
			Annotations:          proj.Annotations,
		})
		require.NoError(t, err)
	}

	tkn, err := fix.Admin.IssueDeploymentAuthToken(ctx, depl.ID, nil)
	require.NoError(t, err)
	return fix.NewClient(t, tkn.Token().String())
}

func requireCode(t *testing.T, code codes.Code, err error) {
	t.Helper()
	require.Error(t, err)
	s, ok := status.FromError(err)
	require.True(t, ok, err)
	require.Equal(t, code, s.Code(), err)
}

// TestEmbedPersonalFiles tests that embed users identified by an external user ID can manage their own personal files,
// and that personal files are isolated between embed users and Rill users.
func TestEmbedPersonalFiles(t *testing.T) {
	testmode.Expensive(t)

	adm := testadmin.NewWithOptionalRuntime(t, true)

	// Create test users. Note: the first user becomes a superuser, so we let the second one own the org/project to avoid confounding effects.
	_, _ = adm.NewUser(t)
	_, u1Client := adm.NewUser(t)

	// Deploy an empty test project
	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "rill.yaml"), []byte("olap_connector: duckdb\n"), 0644))
	owner := testcli.New(t, adm, u1Client.Token)
	res := owner.Run(t, "org", "create", "personal-test")
	require.Equal(t, 0, res.ExitCode, res.Output)
	res = owner.Run(t, "project", "deploy", "--interactive=false", "--org=personal-test", "--project=personal-project", "--path="+projectDir)
	require.Equal(t, 0, res.ExitCode, res.Output)

	// Reconcile the deployment so it has a runtime host and instance (background jobs don't run in the test fixture).
	// Personal files are parsed by the runtime, so they can't be created or edited without one.
	depl := adm.TriggerDeployment(t, "personal-test", "personal-project")
	require.NotEmpty(t, depl.RuntimeInstanceID)

	// awaitRuntime waits until the runtime has finished parsing and reconciling the project.
	// Creating or editing a personal file waits for its canvas to change in the runtime.
	// If a parser run that is already in flight picks up the write first, that change is never observed and the call times out.
	// So we wait after the calls that trigger the parser without awaiting it: the initial deployment and deletes.
	awaitRuntime := func(t *testing.T) {
		require.NoError(t, adm.Runtime.WaitUntilIdle(t.Context(), depl.RuntimeInstanceID, false))
	}
	awaitRuntime(t)

	// embedClient calls GetIFrame with navigation enabled and returns a client using the iframe's admin token.
	embedClient := func(t *testing.T, externalUserID string) *client.Client {
		resp, err := u1Client.GetIFrame(t.Context(), &adminv1.GetIFrameRequest{
			Org:            "personal-test",
			Project:        "personal-project",
			Navigation:     true,
			ExternalUserId: externalUserID,
		})
		require.NoError(t, err)
		u, err := url.Parse(resp.IframeSrc)
		require.NoError(t, err)
		tkn := u.Query().Get("admin_token")
		require.NotEmpty(t, tkn)
		return adm.NewClient(t, tkn)
	}

	create := func(t *testing.T, c *client.Client, data string) string {
		resp, err := c.CreatePersonalFile(t.Context(), &adminv1.CreatePersonalFileRequest{
			Org:         "personal-test",
			Project:     "personal-project",
			Kind:        runtime.ResourceKindCanvas,
			DisplayName: "My canvas",
			Yaml:        data,
		})
		require.NoError(t, err)
		return resp.Name
	}

	get := func(t *testing.T, c *client.Client, name string) (*adminv1.GetPersonalFileResponse, error) {
		return c.GetPersonalFile(t.Context(), &adminv1.GetPersonalFileRequest{Org: "personal-test", Project: "personal-project", Name: name})
	}

	edit := func(t *testing.T, c *client.Client, name, data string) error {
		_, err := c.EditPersonalFile(t.Context(), &adminv1.EditPersonalFileRequest{Org: "personal-test", Project: "personal-project", Name: name, Kind: runtime.ResourceKindCanvas, Yaml: data})
		return err
	}

	del := func(t *testing.T, c *client.Client, name string) error {
		_, err := c.DeletePersonalFile(t.Context(), &adminv1.DeletePersonalFileRequest{Org: "personal-test", Project: "personal-project", Name: name})
		if err == nil {
			awaitRuntime(t)
		}
		return err
	}

	list := func(t *testing.T, c *client.Client) []string {
		resp, err := c.ListPersonalFiles(t.Context(), &adminv1.ListPersonalFilesRequest{Org: "personal-test", Project: "personal-project"})
		require.NoError(t, err)
		return resp.Files
	}

	annotations := func(t *testing.T, data string) map[string]any {
		var doc map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(data), &doc))
		res, _ := doc["annotations"].(map[string]any)
		return res
	}

	embedA := embedClient(t, "user-a")
	embedB := embedClient(t, "user-b")

	t.Run("embed user can manage their own personal files", func(t *testing.T) {
		name := create(t, embedA, "")
		require.Contains(t, list(t, embedA), name)
		require.NotContains(t, list(t, embedB), name)
		require.NotContains(t, list(t, u1Client), name)

		resp, err := get(t, embedA, name)
		require.NoError(t, err)
		require.NoError(t, edit(t, embedA, name, resp.Yaml))

		require.NoError(t, del(t, embedA, name))
		require.NotContains(t, list(t, embedA), name)
	})

	t.Run("embed users can't access each other's personal files", func(t *testing.T) {
		name := create(t, embedA, "")
		_, err := get(t, embedB, name)
		require.Equal(t, codes.PermissionDenied, status.Code(err))
		require.Equal(t, codes.PermissionDenied, status.Code(edit(t, embedB, name, "rows: []\n")))
		require.Equal(t, codes.PermissionDenied, status.Code(del(t, embedB, name)))
	})

	t.Run("project members can't access embed users' personal files", func(t *testing.T) {
		name := create(t, embedA, "")
		_, err := get(t, u1Client, name)
		require.Equal(t, codes.PermissionDenied, status.Code(err))
		require.Equal(t, codes.PermissionDenied, status.Code(edit(t, u1Client, name, "rows: []\n")))
		require.Equal(t, codes.PermissionDenied, status.Code(del(t, u1Client, name)))
	})

	t.Run("embed users can't access project members' personal files", func(t *testing.T) {
		name := create(t, u1Client, "")
		_, err := get(t, embedA, name)
		require.Equal(t, codes.PermissionDenied, status.Code(err))
		require.Equal(t, codes.PermissionDenied, status.Code(edit(t, embedA, name, "rows: []\n")))
		require.Equal(t, codes.PermissionDenied, status.Code(del(t, embedA, name)))
	})

	t.Run("client-supplied admin annotations are stripped", func(t *testing.T) {
		data := "rows: []\nannotations:\n  admin_shared: \"true\"\n  admin_owner_user_id: someone\n  admin_embed_owner_id: someone\n  custom: value\n"

		name := create(t, embedA, data)
		resp, err := get(t, embedA, name)
		require.NoError(t, err)
		a := annotations(t, resp.Yaml)
		require.NotContains(t, a, "admin_shared")
		require.NotContains(t, a, "admin_owner_user_id")
		require.NotEqual(t, "someone", a["admin_embed_owner_id"])
		require.NotEmpty(t, a["admin_embed_owner_id"])
		require.Equal(t, "value", a["custom"])

		name = create(t, u1Client, data)
		resp, err = get(t, u1Client, name)
		require.NoError(t, err)
		a = annotations(t, resp.Yaml)
		require.Equal(t, "true", a["admin_shared"])
		require.NotContains(t, a, "admin_embed_owner_id")
		require.NotEqual(t, "someone", a["admin_owner_user_id"])
		require.NotEmpty(t, a["admin_owner_user_id"])
	})

	t.Run("environment overrides are rejected", func(t *testing.T) {
		data := "rows: []\nprod:\n  type: model\n  sql: SELECT 42\n"

		_, err := embedA.CreatePersonalFile(t.Context(), &adminv1.CreatePersonalFileRequest{
			Org:         "personal-test",
			Project:     "personal-project",
			Kind:        runtime.ResourceKindCanvas,
			DisplayName: "My canvas",
			Yaml:        data,
		})
		require.Equal(t, codes.InvalidArgument, status.Code(err))

		name := create(t, embedA, "")
		require.Equal(t, codes.InvalidArgument, status.Code(edit(t, embedA, name, data)))
	})

	t.Run("embeds with fixed resources are rejected", func(t *testing.T) {
		resp, err := u1Client.GetIFrame(t.Context(), &adminv1.GetIFrameRequest{
			Org:            "personal-test",
			Project:        "personal-project",
			Resource:       "c1",
			ExternalUserId: "fixed",
		})
		require.NoError(t, err)
		u, err := url.Parse(resp.IframeSrc)
		require.NoError(t, err)
		c := adm.NewClient(t, u.Query().Get("admin_token"))
		_, err = c.ListPersonalFiles(t.Context(), &adminv1.ListPersonalFilesRequest{Org: "personal-test", Project: "personal-project"})
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
	})
}
