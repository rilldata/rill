package server_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestRBACConcurrentPromotion checks that a role change or removal by a caller who can't manage admins doesn't overwrite or remove an admin role that is assigned concurrently.
// Each case pauses the editor's request right after it has read the non-admin role it is authorized against,
// lets an admin promote the same assignment to admin, and then resumes the editor's request.
// The editor's request must be rejected, since no ordering of the two requests lets an editor replace or remove an admin role.
func TestRBACConcurrentPromotion(t *testing.T) {
	ctx := context.Background()
	fix := testadmin.New(t)
	db := &pausingDB{DB: fix.Admin.DB}
	fix.Admin.DB = db

	viewerRole := database.ProjectRoleNameViewer
	editorRole := database.ProjectRoleNameEditor
	adminRole := database.ProjectRoleNameAdmin

	setupProjectViewer := func(t *testing.T, env *adminRolesEnv) string {
		u, _ := fix.NewUser(t)
		env.addProjectMember(t, env.admin, u.Email, viewerRole)
		return u.Email
	}

	cases := []struct {
		name string
		// pause is the name of the lookup after which the editor's request is paused.
		pause string
		// setup creates an assignment with a non-admin role and returns the email or usergroup name it is for.
		setup func(t *testing.T, env *adminRolesEnv) string
		// change is the editor's request to replace the role with another non-admin role, or to remove it.
		change func(env *adminRolesEnv, target string) error
		// promote is the admin's request to change the role to admin.
		promote func(env *adminRolesEnv, target string) error
		// role returns the assignment's current role.
		role func(env *adminRolesEnv, t *testing.T, target string) string
	}{
		{
			name:  "project member added again",
			pause: "FindProjectMemberUserRole",
			setup: setupProjectViewer,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{Org: env.org, Project: env.project, Email: target, Role: viewerRole})
				return err
			},
			promote: promoteProjectMember,
			role:    (*adminRolesEnv).projectMemberRole,
		},
		{
			name:  "project member role set",
			pause: "FindProjectMemberUserRole",
			setup: setupProjectViewer,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.SetProjectMemberUserRole(ctx, &adminv1.SetProjectMemberUserRoleRequest{Org: env.org, Project: env.project, Email: target, Role: &editorRole})
				return err
			},
			promote: promoteProjectMember,
			role:    (*adminRolesEnv).projectMemberRole,
		},
		{
			name:  "project member access request approved",
			pause: "FindProjectMemberUserRole",
			setup: func(t *testing.T, env *adminRolesEnv) string {
				u, c := fix.NewUser(t)
				_, err := c.RequestProjectAccess(ctx, &adminv1.RequestProjectAccessRequest{Org: env.org, Project: env.project, Role: viewerRole})
				require.NoError(t, err)
				env.addProjectMember(t, env.admin, u.Email, viewerRole)
				return u.Email
			},
			change: func(env *adminRolesEnv, target string) error {
				proj, err := fix.Admin.DB.FindProjectByName(ctx, env.org, env.project)
				if err != nil {
					return err
				}
				user, err := fix.Admin.DB.FindUserByEmail(ctx, target)
				if err != nil {
					return err
				}
				accessReq, err := fix.Admin.DB.FindProjectAccessRequest(ctx, proj.ID, user.ID)
				if err != nil {
					return err
				}
				_, err = env.editor.ApproveProjectAccess(ctx, &adminv1.ApproveProjectAccessRequest{Id: accessReq.ID, Role: editorRole})
				return err
			},
			promote: promoteProjectMember,
			role:    (*adminRolesEnv).projectMemberRole,
		},
		{
			name:  "project invite sent again",
			pause: "FindProjectInvite",
			setup: setupProjectViewerInvite,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{Org: env.org, Project: env.project, Email: target, Role: editorRole})
				return err
			},
			promote: promoteProjectMember,
			role: func(env *adminRolesEnv, t *testing.T, target string) string {
				return env.projectInvite(t, target).RoleName
			},
		},
		{
			name:  "project invite role set",
			pause: "FindProjectInvite",
			setup: setupProjectViewerInvite,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.SetProjectMemberUserRole(ctx, &adminv1.SetProjectMemberUserRoleRequest{Org: env.org, Project: env.project, Email: target, Role: &editorRole})
				return err
			},
			promote: promoteProjectMember,
			role: func(env *adminRolesEnv, t *testing.T, target string) string {
				return env.projectInvite(t, target).RoleName
			},
		},
		{
			name:  "project usergroup added again",
			pause: "FindProjectMemberUsergroupRole",
			setup: setupProjectViewerUsergroup,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.AddProjectMemberUsergroup(ctx, &adminv1.AddProjectMemberUsergroupRequest{Org: env.org, Project: env.project, Usergroup: target, Role: editorRole})
				return err
			},
			promote: promoteProjectUsergroup,
			role:    (*adminRolesEnv).projectUsergroupRole,
		},
		{
			name:  "project usergroup role set",
			pause: "FindProjectMemberUsergroupRole",
			setup: setupProjectViewerUsergroup,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.SetProjectMemberUsergroupRole(ctx, &adminv1.SetProjectMemberUsergroupRoleRequest{Org: env.org, Project: env.project, Usergroup: target, Role: &editorRole})
				return err
			},
			promote: promoteProjectUsergroup,
			role:    (*adminRolesEnv).projectUsergroupRole,
		},
		{
			name:  "org member role set",
			pause: "FindOrganizationMemberUserAdminStatus",
			setup: func(t *testing.T, env *adminRolesEnv) string {
				u, _ := fix.NewUser(t)
				env.addOrgMember(t, env.admin, u.Email, database.OrganizationRoleNameViewer)
				return u.Email
			},
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{Org: env.org, Email: target, Role: database.OrganizationRoleNameEditor})
				return err
			},
			promote: promoteOrgMember,
			role:    orgMemberRole,
		},
		{
			name:  "org invite sent again",
			pause: "FindOrganizationInviteAdminStatus",
			setup: setupOrgViewerInvite,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.AddOrganizationMemberUser(ctx, &adminv1.AddOrganizationMemberUserRequest{Org: env.org, Email: target, Role: database.OrganizationRoleNameEditor})
				return err
			},
			promote: promoteOrgMember,
			role: func(env *adminRolesEnv, t *testing.T, target string) string {
				return env.orgInvite(t, target).RoleName
			},
		},
		{
			name:  "org invite role set",
			pause: "FindOrganizationInviteAdminStatus",
			setup: setupOrgViewerInvite,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{Org: env.org, Email: target, Role: database.OrganizationRoleNameEditor})
				return err
			},
			promote: promoteOrgMember,
			role: func(env *adminRolesEnv, t *testing.T, target string) string {
				return env.orgInvite(t, target).RoleName
			},
		},
		{
			name:  "org usergroup role set",
			pause: "FindOrganizationMemberUsergroupRole",
			setup: setupOrgViewerUsergroup,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.SetOrganizationMemberUsergroupRole(ctx, &adminv1.SetOrganizationMemberUsergroupRoleRequest{Org: env.org, Usergroup: target, Role: database.OrganizationRoleNameEditor})
				return err
			},
			promote: promoteOrgUsergroup,
			role:    orgUsergroupRole,
		},
		{
			name:  "project member removed",
			pause: "FindProjectMemberUserRole",
			setup: setupProjectViewer,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.RemoveProjectMemberUser(ctx, &adminv1.RemoveProjectMemberUserRequest{Org: env.org, Project: env.project, Email: target})
				return err
			},
			promote: promoteProjectMember,
			role:    (*adminRolesEnv).projectMemberRole,
		},
		{
			name:  "project invite removed",
			pause: "FindProjectInvite",
			setup: setupProjectViewerInvite,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.RemoveProjectMemberUser(ctx, &adminv1.RemoveProjectMemberUserRequest{Org: env.org, Project: env.project, Email: target})
				return err
			},
			// The admin invites the same email again, now as admin.
			promote: func(env *adminRolesEnv, target string) error {
				_, err := env.admin.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{Org: env.org, Project: env.project, Email: target, Role: adminRole})
				return err
			},
			role: func(env *adminRolesEnv, t *testing.T, target string) string {
				return env.projectInvite(t, target).RoleName
			},
		},
		{
			name:  "project usergroup removed",
			pause: "FindProjectMemberUsergroupRole",
			setup: setupProjectViewerUsergroup,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.RemoveProjectMemberUsergroup(ctx, &adminv1.RemoveProjectMemberUsergroupRequest{Org: env.org, Project: env.project, Usergroup: target})
				return err
			},
			promote: promoteProjectUsergroup,
			role:    (*adminRolesEnv).projectUsergroupRole,
		},
		{
			name:  "org member removed",
			pause: "FindOrganizationMemberUserAdminStatus",
			setup: func(t *testing.T, env *adminRolesEnv) string {
				u, _ := fix.NewUser(t)
				env.addOrgMember(t, env.admin, u.Email, database.OrganizationRoleNameViewer)
				return u.Email
			},
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.RemoveOrganizationMemberUser(ctx, &adminv1.RemoveOrganizationMemberUserRequest{Org: env.org, Email: target})
				return err
			},
			promote: promoteOrgMember,
			role:    orgMemberRole,
		},
		{
			name:  "org invite removed",
			pause: "FindOrganizationInviteAdminStatus",
			setup: setupOrgViewerInvite,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.RemoveOrganizationMemberUser(ctx, &adminv1.RemoveOrganizationMemberUserRequest{Org: env.org, Email: target})
				return err
			},
			promote: promoteOrgMember,
			role: func(env *adminRolesEnv, t *testing.T, target string) string {
				return env.orgInvite(t, target).RoleName
			},
		},
		{
			name:  "org usergroup removed",
			pause: "FindOrganizationMemberUsergroupRole",
			setup: setupOrgViewerUsergroup,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.RemoveOrganizationMemberUsergroup(ctx, &adminv1.RemoveOrganizationMemberUsergroupRequest{Org: env.org, Usergroup: target})
				return err
			},
			promote: promoteOrgUsergroup,
			role:    orgUsergroupRole,
		},
		{
			name:  "usergroup deleted after it gets a project admin role",
			pause: "FindProjectIDsForAdminUsergroup",
			setup: setupProjectViewerUsergroup,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.DeleteUsergroup(ctx, &adminv1.DeleteUsergroupRequest{Org: env.org, Usergroup: target})
				return err
			},
			promote: promoteProjectUsergroup,
			role:    (*adminRolesEnv).projectUsergroupRole,
		},
		{
			name:  "usergroup deleted after it gets the org admin role",
			pause: "FindProjectIDsForAdminUsergroup",
			setup: setupOrgViewerUsergroup,
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.DeleteUsergroup(ctx, &adminv1.DeleteUsergroupRequest{Org: env.org, Usergroup: target})
				return err
			},
			promote: promoteOrgUsergroup,
			role:    orgUsergroupRole,
		},
		{
			name:  "org invite removed after it gets a usergroup with the org admin role",
			pause: "FindOrganizationInviteAdminStatus",
			setup: func(t *testing.T, env *adminRolesEnv) string {
				env.createUsergroup(t, "admins")
				_, err := env.admin.AddOrganizationMemberUsergroup(ctx, &adminv1.AddOrganizationMemberUsergroupRequest{Org: env.org, Usergroup: "admins", Role: database.OrganizationRoleNameAdmin})
				require.NoError(t, err)
				return setupOrgViewerInvite(t, env)
			},
			change: func(env *adminRolesEnv, target string) error {
				_, err := env.editor.RemoveOrganizationMemberUser(ctx, &adminv1.RemoveOrganizationMemberUserRequest{Org: env.org, Email: target})
				return err
			},
			// The admin invites the same email again with the same role, now also into the admin group.
			promote: func(env *adminRolesEnv, target string) error {
				_, err := env.admin.AddOrganizationMemberUser(ctx, &adminv1.AddOrganizationMemberUserRequest{Org: env.org, Email: target, Role: database.OrganizationRoleNameViewer, Usergroups: []string{"admins"}})
				return err
			},
			// The invite's role stays viewer, but the admin group makes the invitee an admin.
			role: func(env *adminRolesEnv, t *testing.T, target string) string {
				org, err := fix.Admin.DB.FindOrganizationByName(ctx, env.org)
				require.NoError(t, err)
				invite, err := fix.Admin.DB.FindOrganizationInvite(ctx, org.ID, target)
				require.NoError(t, err)
				isAdmin, err := fix.Admin.DB.FindOrganizationInviteAdminStatus(ctx, invite.ID)
				require.NoError(t, err)
				if isAdmin {
					return adminRole
				}
				return env.orgInvite(t, target).RoleName
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newAdminRolesEnv(t, fix)
			target := tc.setup(t, env)

			// Start the editor's request and wait until it has read the current role.
			paused, resume := db.pauseAfter(tc.pause)
			changeErr := make(chan error, 1)
			go func() { changeErr <- tc.change(env, target) }()
			select {
			case <-paused:
			case err := <-changeErr:
				require.FailNow(t, "the editor's request finished without reaching the lookup", "lookup: %s, error: %v", tc.pause, err)
			case <-time.After(30 * time.Second):
				require.FailNow(t, "timed out waiting for the editor's request to reach the lookup", tc.pause)
			}

			// The admin promotes the same assignment while the editor's request is paused.
			require.NoError(t, tc.promote(env, target))

			// The editor's request must not replace the admin role.
			resume()
			err := <-changeErr
			require.Equal(t, codes.Aborted, status.Code(err), "unexpected result of the editor's request: %v", err)
			require.Equal(t, adminRole, tc.role(env, t, target))

			// The editor's request is also rejected when retried, now because the role is an admin role.
			requireNonAdminDenied(t, tc.change(env, target))
		})
	}
}

func setupProjectViewerInvite(t *testing.T, env *adminRolesEnv) string {
	email := randomName() + "@example.com"
	env.addProjectMember(t, env.admin, email, database.ProjectRoleNameViewer)
	return email
}

func setupProjectViewerUsergroup(t *testing.T, env *adminRolesEnv) string {
	env.createUsergroup(t, "group1")
	env.addProjectUsergroup(t, env.admin, "group1", database.ProjectRoleNameViewer)
	return "group1"
}

func setupOrgViewerInvite(t *testing.T, env *adminRolesEnv) string {
	email := randomName() + "@example.com"
	env.addOrgMember(t, env.admin, email, database.OrganizationRoleNameViewer)
	return email
}

func setupOrgViewerUsergroup(t *testing.T, env *adminRolesEnv) string {
	env.createUsergroup(t, "group1")
	_, err := env.admin.AddOrganizationMemberUsergroup(context.Background(), &adminv1.AddOrganizationMemberUsergroupRequest{Org: env.org, Usergroup: "group1", Role: database.OrganizationRoleNameViewer})
	require.NoError(t, err)
	return "group1"
}

func promoteProjectMember(env *adminRolesEnv, email string) error {
	role := database.ProjectRoleNameAdmin
	_, err := env.admin.SetProjectMemberUserRole(context.Background(), &adminv1.SetProjectMemberUserRoleRequest{Org: env.org, Project: env.project, Email: email, Role: &role})
	return err
}

func promoteProjectUsergroup(env *adminRolesEnv, usergroup string) error {
	role := database.ProjectRoleNameAdmin
	_, err := env.admin.SetProjectMemberUsergroupRole(context.Background(), &adminv1.SetProjectMemberUsergroupRoleRequest{Org: env.org, Project: env.project, Usergroup: usergroup, Role: &role})
	return err
}

func promoteOrgMember(env *adminRolesEnv, email string) error {
	_, err := env.admin.SetOrganizationMemberUserRole(context.Background(), &adminv1.SetOrganizationMemberUserRoleRequest{Org: env.org, Email: email, Role: database.OrganizationRoleNameAdmin})
	return err
}

func promoteOrgUsergroup(env *adminRolesEnv, usergroup string) error {
	_, err := env.admin.SetOrganizationMemberUsergroupRole(context.Background(), &adminv1.SetOrganizationMemberUsergroupRoleRequest{Org: env.org, Usergroup: usergroup, Role: database.OrganizationRoleNameAdmin})
	return err
}

func orgMemberRole(env *adminRolesEnv, t *testing.T, email string) string {
	res, err := env.admin.GetOrganizationMemberUser(context.Background(), &adminv1.GetOrganizationMemberUserRequest{Org: env.org, Email: email})
	require.NoError(t, err)
	return res.Member.RoleName
}

func orgUsergroupRole(env *adminRolesEnv, t *testing.T, usergroup string) string {
	res, err := env.admin.ListOrganizationMemberUsergroups(context.Background(), &adminv1.ListOrganizationMemberUsergroupsRequest{Org: env.org})
	require.NoError(t, err)
	for _, m := range res.Members {
		if m.GroupName == usergroup {
			return m.RoleName
		}
	}
	require.Fail(t, "usergroup not found", usergroup)
	return ""
}

// pausingDB wraps a database.DB and can pause one call to a role lookup after the lookup has read from the database.
// It lets a test change a role between the moment a handler reads it and the moment the handler acts on it.
type pausingDB struct {
	database.DB

	mu     sync.Mutex
	lookup string        // Name of the lookup to pause, or empty if none
	paused chan struct{} // Closed when the lookup is paused
	resume chan struct{} // Closed to let the paused lookup return
}

// pauseAfter pauses the next call to the named lookup after it has read from the database.
// The returned channel is closed when the call is paused, and the returned function lets it continue.
func (d *pausingDB) pauseAfter(lookup string) (<-chan struct{}, func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lookup = lookup
	d.paused = make(chan struct{})
	d.resume = make(chan struct{})
	resume := d.resume
	return d.paused, func() { close(resume) }
}

func (d *pausingDB) afterLookup(lookup string) {
	d.mu.Lock()
	if d.lookup != lookup {
		d.mu.Unlock()
		return
	}
	d.lookup = ""
	paused, resume := d.paused, d.resume
	d.mu.Unlock()

	close(paused)
	<-resume
}

func (d *pausingDB) FindProjectMemberUserRole(ctx context.Context, projectID, userID string) (*database.ProjectRole, error) {
	res, err := d.DB.FindProjectMemberUserRole(ctx, projectID, userID)
	d.afterLookup("FindProjectMemberUserRole")
	return res, err
}

func (d *pausingDB) FindProjectInvite(ctx context.Context, projectID, userEmail string) (*database.ProjectInvite, error) {
	res, err := d.DB.FindProjectInvite(ctx, projectID, userEmail)
	d.afterLookup("FindProjectInvite")
	return res, err
}

func (d *pausingDB) FindProjectMemberUsergroupRole(ctx context.Context, groupID, projectID string) (*database.ProjectRole, error) {
	res, err := d.DB.FindProjectMemberUsergroupRole(ctx, groupID, projectID)
	d.afterLookup("FindProjectMemberUsergroupRole")
	return res, err
}

func (d *pausingDB) FindOrganizationMemberUserAdminStatus(ctx context.Context, orgID, userID string) (bool, bool, error) {
	isAdmin, isLastAdmin, err := d.DB.FindOrganizationMemberUserAdminStatus(ctx, orgID, userID)
	d.afterLookup("FindOrganizationMemberUserAdminStatus")
	return isAdmin, isLastAdmin, err
}

func (d *pausingDB) FindOrganizationInviteAdminStatus(ctx context.Context, id string) (bool, error) {
	res, err := d.DB.FindOrganizationInviteAdminStatus(ctx, id)
	d.afterLookup("FindOrganizationInviteAdminStatus")
	return res, err
}

func (d *pausingDB) FindProjectIDsForAdminUsergroup(ctx context.Context, groupID string) ([]string, error) {
	res, err := d.DB.FindProjectIDsForAdminUsergroup(ctx, groupID)
	d.afterLookup("FindProjectIDsForAdminUsergroup")
	return res, err
}

func (d *pausingDB) FindOrganizationMemberUsergroupRole(ctx context.Context, groupID, orgID string) (*database.OrganizationRole, error) {
	res, err := d.DB.FindOrganizationMemberUsergroupRole(ctx, groupID, orgID)
	d.afterLookup("FindOrganizationMemberUsergroupRole")
	return res, err
}
