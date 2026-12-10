package server_test

import (
	"context"
	"testing"

	"github.com/rilldata/rill/admin/client"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

// TestRBACAdminRoles checks that only callers who can manage admins can grant, change or revoke an admin role,
// no matter which member, invite, usergroup or access request handler the change goes through.
func TestRBACAdminRoles(t *testing.T) {
	ctx := context.Background()
	fix := testadmin.New(t)

	t.Run("Adding an existing project member again", func(t *testing.T) {
		env := newAdminRolesEnv(t, fix)

		// The admin adds a project admin and a project viewer.
		u3, _ := fix.NewUser(t)
		u4, _ := fix.NewUser(t)
		env.addProjectMember(t, env.admin, u3.Email, database.ProjectRoleNameAdmin)
		env.addProjectMember(t, env.admin, u4.Email, database.ProjectRoleNameViewer)

		// The editor can't replace the admin's role by adding them again with a non-admin role.
		_, err := env.editor.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{
			Org:     env.org,
			Project: env.project,
			Email:   u3.Email,
			Role:    database.ProjectRoleNameViewer,
		})
		requireNonAdminDenied(t, err)
		require.Equal(t, database.ProjectRoleNameAdmin, env.projectMemberRole(t, u3.Email))

		// The editor can still change a non-admin's role by adding them again, but not to an admin role.
		env.addProjectMember(t, env.editor, u4.Email, database.ProjectRoleNameEditor)
		require.Equal(t, database.ProjectRoleNameEditor, env.projectMemberRole(t, u4.Email))
		_, err = env.editor.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{
			Org:     env.org,
			Project: env.project,
			Email:   u4.Email,
			Role:    database.ProjectRoleNameAdmin,
		})
		requireNonAdminDenied(t, err)
		require.Equal(t, database.ProjectRoleNameEditor, env.projectMemberRole(t, u4.Email))

		// The admin can still demote an admin by adding them again.
		env.addProjectMember(t, env.admin, u3.Email, database.ProjectRoleNameViewer)
		require.Equal(t, database.ProjectRoleNameViewer, env.projectMemberRole(t, u3.Email))
	})

	t.Run("Adding an existing project usergroup again", func(t *testing.T) {
		env := newAdminRolesEnv(t, fix)

		// The admin gives one usergroup the admin role and another the viewer role on the project.
		env.createUsergroup(t, "admins")
		env.createUsergroup(t, "viewers")
		env.addProjectUsergroup(t, env.admin, "admins", database.ProjectRoleNameAdmin)
		env.addProjectUsergroup(t, env.admin, "viewers", database.ProjectRoleNameViewer)

		// The editor can't replace the admin role by adding the usergroup again with a non-admin role.
		_, err := env.editor.AddProjectMemberUsergroup(ctx, &adminv1.AddProjectMemberUsergroupRequest{
			Org:       env.org,
			Project:   env.project,
			Usergroup: "admins",
			Role:      database.ProjectRoleNameViewer,
		})
		requireNonAdminDenied(t, err)
		require.Equal(t, database.ProjectRoleNameAdmin, env.projectUsergroupRole(t, "admins"))

		// The editor can still change a non-admin usergroup's role by adding it again, but not to an admin role.
		env.addProjectUsergroup(t, env.editor, "viewers", database.ProjectRoleNameEditor)
		require.Equal(t, database.ProjectRoleNameEditor, env.projectUsergroupRole(t, "viewers"))
		_, err = env.editor.AddProjectMemberUsergroup(ctx, &adminv1.AddProjectMemberUsergroupRequest{
			Org:       env.org,
			Project:   env.project,
			Usergroup: "viewers",
			Role:      database.ProjectRoleNameAdmin,
		})
		requireNonAdminDenied(t, err)
		require.Equal(t, database.ProjectRoleNameEditor, env.projectUsergroupRole(t, "viewers"))

		// The admin can still demote the admin usergroup by adding it again.
		env.addProjectUsergroup(t, env.admin, "admins", database.ProjectRoleNameViewer)
		require.Equal(t, database.ProjectRoleNameViewer, env.projectUsergroupRole(t, "admins"))

		// Setting the role of a usergroup that is not a member of the project returns a not found error.
		env.createUsergroup(t, "outsiders")
		viewerRole := database.ProjectRoleNameViewer
		_, err = env.admin.SetProjectMemberUsergroupRole(ctx, &adminv1.SetProjectMemberUsergroupRoleRequest{
			Org:       env.org,
			Project:   env.project,
			Usergroup: "outsiders",
			Role:      &viewerRole,
		})
		require.Equal(t, codes.NotFound, status.Code(err), "unexpected error: %v", err)
	})

	t.Run("Pending project invites", func(t *testing.T) {
		env := newAdminRolesEnv(t, fix)

		// The admin invites one new user as a project admin and another as a project viewer.
		adminEmail := randomName() + "@example.com"
		viewerEmail := randomName() + "@example.com"
		env.addProjectMember(t, env.admin, adminEmail, database.ProjectRoleNameAdmin)
		env.addProjectMember(t, env.admin, viewerEmail, database.ProjectRoleNameViewer)

		// The editor can't downgrade the admin invite by inviting again or by setting its role.
		viewerRole := database.ProjectRoleNameViewer
		_, err := env.editor.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{
			Org:     env.org,
			Project: env.project,
			Email:   adminEmail,
			Role:    viewerRole,
		})
		requireNonAdminDenied(t, err)
		_, err = env.editor.SetProjectMemberUserRole(ctx, &adminv1.SetProjectMemberUserRoleRequest{
			Org:     env.org,
			Project: env.project,
			Email:   adminEmail,
			Role:    &viewerRole,
		})
		requireNonAdminDenied(t, err)

		// The editor can't restrict the resources of the admin invite either.
		restrict := true
		_, err = env.editor.SetProjectMemberUserRole(ctx, &adminv1.SetProjectMemberUserRoleRequest{
			Org:               env.org,
			Project:           env.project,
			Email:             adminEmail,
			RestrictResources: &restrict,
		})
		requireNonAdminDenied(t, err)

		// The editor can't cancel the admin invite.
		_, err = env.editor.RemoveProjectMemberUser(ctx, &adminv1.RemoveProjectMemberUserRequest{
			Org:     env.org,
			Project: env.project,
			Email:   adminEmail,
		})
		requireNonAdminDenied(t, err)

		// The admin invite is unchanged.
		invite := env.projectInvite(t, adminEmail)
		require.Equal(t, database.ProjectRoleNameAdmin, invite.RoleName)
		require.False(t, invite.RestrictResources)

		// The editor can still change a non-admin invite, but not to an admin role.
		editorRole := database.ProjectRoleNameEditor
		adminRole := database.ProjectRoleNameAdmin
		env.addProjectMember(t, env.editor, viewerEmail, editorRole)
		require.Equal(t, editorRole, env.projectInvite(t, viewerEmail).RoleName)
		_, err = env.editor.SetProjectMemberUserRole(ctx, &adminv1.SetProjectMemberUserRoleRequest{
			Org:     env.org,
			Project: env.project,
			Email:   viewerEmail,
			Role:    &viewerRole,
		})
		require.NoError(t, err)
		require.Equal(t, viewerRole, env.projectInvite(t, viewerEmail).RoleName)
		_, err = env.editor.SetProjectMemberUserRole(ctx, &adminv1.SetProjectMemberUserRoleRequest{
			Org:     env.org,
			Project: env.project,
			Email:   viewerEmail,
			Role:    &adminRole,
		})
		requireNonAdminDenied(t, err)
		_, err = env.editor.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{
			Org:     env.org,
			Project: env.project,
			Email:   viewerEmail,
			Role:    adminRole,
		})
		requireNonAdminDenied(t, err)
		require.Equal(t, viewerRole, env.projectInvite(t, viewerEmail).RoleName)

		// The editor can still cancel a non-admin invite.
		_, err = env.editor.RemoveProjectMemberUser(ctx, &adminv1.RemoveProjectMemberUserRequest{
			Org:     env.org,
			Project: env.project,
			Email:   viewerEmail,
		})
		require.NoError(t, err)

		// The admin can still downgrade and cancel the admin invite.
		_, err = env.admin.SetProjectMemberUserRole(ctx, &adminv1.SetProjectMemberUserRoleRequest{
			Org:     env.org,
			Project: env.project,
			Email:   adminEmail,
			Role:    &editorRole,
		})
		require.NoError(t, err)
		env.addProjectMember(t, env.admin, adminEmail, adminRole)
		require.Equal(t, adminRole, env.projectInvite(t, adminEmail).RoleName)
		_, err = env.admin.RemoveProjectMemberUser(ctx, &adminv1.RemoveProjectMemberUserRequest{
			Org:     env.org,
			Project: env.project,
			Email:   adminEmail,
		})
		require.NoError(t, err)
	})

	t.Run("Pending org invites", func(t *testing.T) {
		env := newAdminRolesEnv(t, fix)

		// The admin invites one new user as an org admin and another as an org viewer.
		adminEmail := randomName() + "@example.com"
		viewerEmail := randomName() + "@example.com"
		env.addOrgMember(t, env.admin, adminEmail, database.OrganizationRoleNameAdmin)
		env.addOrgMember(t, env.admin, viewerEmail, database.OrganizationRoleNameViewer)

		// The editor can't downgrade the admin invite by inviting again or by setting its role.
		_, err := env.editor.AddOrganizationMemberUser(ctx, &adminv1.AddOrganizationMemberUserRequest{
			Org:   env.org,
			Email: adminEmail,
			Role:  database.OrganizationRoleNameViewer,
		})
		requireNonAdminDenied(t, err)
		_, err = env.editor.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{
			Org:   env.org,
			Email: adminEmail,
			Role:  database.OrganizationRoleNameViewer,
		})
		requireNonAdminDenied(t, err)

		// The editor can't cancel the admin invite.
		_, err = env.editor.RemoveOrganizationMemberUser(ctx, &adminv1.RemoveOrganizationMemberUserRequest{
			Org:   env.org,
			Email: adminEmail,
		})
		requireNonAdminDenied(t, err)
		require.Equal(t, database.OrganizationRoleNameAdmin, env.orgInvite(t, adminEmail).RoleName)

		// The editor can still change a non-admin invite, but not to an admin role.
		env.addOrgMember(t, env.editor, viewerEmail, database.OrganizationRoleNameEditor)
		require.Equal(t, database.OrganizationRoleNameEditor, env.orgInvite(t, viewerEmail).RoleName)
		_, err = env.editor.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{
			Org:   env.org,
			Email: viewerEmail,
			Role:  database.OrganizationRoleNameViewer,
		})
		require.NoError(t, err)
		require.Equal(t, database.OrganizationRoleNameViewer, env.orgInvite(t, viewerEmail).RoleName)
		_, err = env.editor.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{
			Org:   env.org,
			Email: viewerEmail,
			Role:  database.OrganizationRoleNameAdmin,
		})
		requireNonAdminDenied(t, err)
		_, err = env.editor.AddOrganizationMemberUser(ctx, &adminv1.AddOrganizationMemberUserRequest{
			Org:   env.org,
			Email: viewerEmail,
			Role:  database.OrganizationRoleNameAdmin,
		})
		requireNonAdminDenied(t, err)
		require.Equal(t, database.OrganizationRoleNameViewer, env.orgInvite(t, viewerEmail).RoleName)

		// The editor can still cancel a non-admin invite.
		_, err = env.editor.RemoveOrganizationMemberUser(ctx, &adminv1.RemoveOrganizationMemberUserRequest{
			Org:   env.org,
			Email: viewerEmail,
		})
		require.NoError(t, err)

		// An invite that adds the user to a usergroup with an admin role is protected like an admin invite.
		env.createUsergroup(t, "admins")
		_, err = env.admin.AddOrganizationMemberUsergroup(ctx, &adminv1.AddOrganizationMemberUsergroupRequest{
			Org:       env.org,
			Usergroup: "admins",
			Role:      database.OrganizationRoleNameAdmin,
		})
		require.NoError(t, err)
		groupAdminEmail := randomName() + "@example.com"
		_, err = env.admin.AddOrganizationMemberUser(ctx, &adminv1.AddOrganizationMemberUserRequest{
			Org:        env.org,
			Email:      groupAdminEmail,
			Role:       database.OrganizationRoleNameViewer,
			Usergroups: []string{"admins"},
		})
		require.NoError(t, err)
		_, err = env.editor.RemoveOrganizationMemberUser(ctx, &adminv1.RemoveOrganizationMemberUserRequest{
			Org:   env.org,
			Email: groupAdminEmail,
		})
		requireNonAdminDenied(t, err)
		_, err = env.editor.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{
			Org:   env.org,
			Email: groupAdminEmail,
			Role:  database.OrganizationRoleNameEditor,
		})
		requireNonAdminDenied(t, err)
		require.Equal(t, []string{"admins"}, env.orgInvite(t, groupAdminEmail).Usergroups)

		// The admin can still downgrade and cancel the admin invites.
		_, err = env.admin.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{
			Org:   env.org,
			Email: adminEmail,
			Role:  database.OrganizationRoleNameViewer,
		})
		require.NoError(t, err)
		env.addOrgMember(t, env.admin, adminEmail, database.OrganizationRoleNameAdmin)
		require.Equal(t, database.OrganizationRoleNameAdmin, env.orgInvite(t, adminEmail).RoleName)
		for _, email := range []string{adminEmail, groupAdminEmail} {
			_, err = env.admin.RemoveOrganizationMemberUser(ctx, &adminv1.RemoveOrganizationMemberUserRequest{
				Org:   env.org,
				Email: email,
			})
			require.NoError(t, err)
		}
	})

	t.Run("Org members who are admins through a usergroup", func(t *testing.T) {
		env := newAdminRolesEnv(t, fix)

		// The admin creates a usergroup with the org admin role and adds a viewer to it.
		env.createUsergroup(t, "admins")
		_, err := env.admin.AddOrganizationMemberUsergroup(ctx, &adminv1.AddOrganizationMemberUsergroupRequest{
			Org:       env.org,
			Usergroup: "admins",
			Role:      database.OrganizationRoleNameAdmin,
		})
		require.NoError(t, err)
		u3, c3 := fix.NewUser(t)
		env.addOrgMember(t, env.admin, u3.Email, database.OrganizationRoleNameViewer)
		_, err = env.admin.AddUsergroupMemberUser(ctx, &adminv1.AddUsergroupMemberUserRequest{
			Org:       env.org,
			Usergroup: "admins",
			Email:     u3.Email,
		})
		require.NoError(t, err)

		// Sanity check that the usergroup makes the viewer an admin.
		org, err := c3.GetOrganization(ctx, &adminv1.GetOrganizationRequest{Org: env.org})
		require.NoError(t, err)
		require.True(t, org.Permissions.ManageOrgAdmins)

		// The editor can't remove them from the org, which would also remove them from the usergroup.
		_, err = env.editor.RemoveOrganizationMemberUser(ctx, &adminv1.RemoveOrganizationMemberUserRequest{
			Org:   env.org,
			Email: u3.Email,
		})
		requireNonAdminDenied(t, err)

		// The editor can't change their role either.
		_, err = env.editor.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{
			Org:   env.org,
			Email: u3.Email,
			Role:  database.OrganizationRoleNameEditor,
		})
		requireNonAdminDenied(t, err)

		// They are still an admin through the usergroup.
		org, err = c3.GetOrganization(ctx, &adminv1.GetOrganizationRequest{Org: env.org})
		require.NoError(t, err)
		require.True(t, org.Permissions.ManageOrgAdmins)

		// Being an admin through a usergroup does not count for the last admin check: the org's only directly assigned admin still can't be demoted.
		adminUser, err := env.admin.GetCurrentUser(ctx, &adminv1.GetCurrentUserRequest{})
		require.NoError(t, err)
		_, err = c3.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{
			Org:   env.org,
			Email: adminUser.User.Email,
			Role:  database.OrganizationRoleNameViewer,
		})
		require.ErrorContains(t, err, "last admin")

		// The admin can still remove them.
		_, err = env.admin.RemoveOrganizationMemberUser(ctx, &adminv1.RemoveOrganizationMemberUserRequest{
			Org:   env.org,
			Email: u3.Email,
		})
		require.NoError(t, err)
		_, err = c3.GetOrganization(ctx, &adminv1.GetOrganizationRequest{Org: env.org})
		require.Error(t, err)
	})

	t.Run("Removing org members and invites that have a project admin role", func(t *testing.T) {
		env := newAdminRolesEnv(t, fix)

		// The admin makes one org viewer a project admin directly, and another through a usergroup.
		u3, _ := fix.NewUser(t)
		env.addOrgMember(t, env.admin, u3.Email, database.OrganizationRoleNameViewer)
		env.addProjectMember(t, env.admin, u3.Email, database.ProjectRoleNameAdmin)
		u4, _ := fix.NewUser(t)
		env.addOrgMember(t, env.admin, u4.Email, database.OrganizationRoleNameViewer)
		env.createUsergroup(t, "project-admins")
		env.addProjectUsergroup(t, env.admin, "project-admins", database.ProjectRoleNameAdmin)
		_, err := env.admin.AddUsergroupMemberUser(ctx, &adminv1.AddUsergroupMemberUserRequest{
			Org:       env.org,
			Usergroup: "project-admins",
			Email:     u4.Email,
		})
		require.NoError(t, err)

		// The admin also invites a new user to the project as an admin, which invites them to the org as a guest.
		invitee := randomName() + "@example.com"
		env.addProjectMember(t, env.admin, invitee, database.ProjectRoleNameAdmin)

		// The editor can't remove any of them from the org, since that would also revoke their project admin role.
		for _, email := range []string{u3.Email, u4.Email, invitee} {
			_, err = env.editor.RemoveOrganizationMemberUser(ctx, &adminv1.RemoveOrganizationMemberUserRequest{
				Org:   env.org,
				Email: email,
			})
			requireNonAdminDenied(t, err)
		}
		require.Equal(t, database.ProjectRoleNameAdmin, env.projectMemberRole(t, u3.Email))
		require.Equal(t, database.ProjectRoleNameAdmin, env.projectInvite(t, invitee).RoleName)

		// The editor can still remove an org member who has no admin role on a project.
		u5, _ := fix.NewUser(t)
		env.addOrgMember(t, env.admin, u5.Email, database.OrganizationRoleNameViewer)
		env.addProjectMember(t, env.admin, u5.Email, database.ProjectRoleNameViewer)
		_, err = env.editor.RemoveOrganizationMemberUser(ctx, &adminv1.RemoveOrganizationMemberUserRequest{
			Org:   env.org,
			Email: u5.Email,
		})
		require.NoError(t, err)

		// The admin can remove all of them.
		for _, email := range []string{u3.Email, u4.Email, invitee} {
			_, err = env.admin.RemoveOrganizationMemberUser(ctx, &adminv1.RemoveOrganizationMemberUserRequest{
				Org:   env.org,
				Email: email,
			})
			require.NoError(t, err)
		}
	})

	t.Run("Attributes of an org admin", func(t *testing.T) {
		env := newAdminRolesEnv(t, fix)
		attrs, err := structpb.NewStruct(map[string]any{"region": "emea"})
		require.NoError(t, err)

		// The editor can't change the attributes of an admin or of a pending admin invite, since they feed security policies.
		adminUser, err := env.admin.GetCurrentUser(ctx, &adminv1.GetCurrentUserRequest{})
		require.NoError(t, err)
		invitee := randomName() + "@example.com"
		env.addOrgMember(t, env.admin, invitee, database.OrganizationRoleNameAdmin)
		for _, email := range []string{adminUser.User.Email, invitee} {
			_, err = env.editor.UpdateOrganizationMemberUserAttributes(ctx, &adminv1.UpdateOrganizationMemberUserAttributesRequest{
				Org:        env.org,
				Email:      email,
				Attributes: attrs,
			})
			requireNonAdminDenied(t, err)
		}

		// The editor can still change the attributes of a non-admin, and the admin those of an admin.
		_, err = env.editor.UpdateOrganizationMemberUserAttributes(ctx, &adminv1.UpdateOrganizationMemberUserAttributesRequest{
			Org:        env.org,
			Email:      env.editorUser.Email,
			Attributes: attrs,
		})
		require.NoError(t, err)
		_, err = env.admin.UpdateOrganizationMemberUserAttributes(ctx, &adminv1.UpdateOrganizationMemberUserAttributesRequest{
			Org:        env.org,
			Email:      adminUser.User.Email,
			Attributes: attrs,
		})
		require.NoError(t, err)
	})

	t.Run("Deleting a usergroup that has an admin role", func(t *testing.T) {
		env := newAdminRolesEnv(t, fix)

		// The admin creates usergroups with an org admin role, a project admin role and non-admin roles.
		for _, name := range []string{"org-admins", "project-admins", "viewers"} {
			env.createUsergroup(t, name)
		}
		_, err := env.admin.AddOrganizationMemberUsergroup(ctx, &adminv1.AddOrganizationMemberUsergroupRequest{
			Org:       env.org,
			Usergroup: "org-admins",
			Role:      database.OrganizationRoleNameAdmin,
		})
		require.NoError(t, err)
		env.addProjectUsergroup(t, env.admin, "project-admins", database.ProjectRoleNameAdmin)
		_, err = env.admin.AddOrganizationMemberUsergroup(ctx, &adminv1.AddOrganizationMemberUsergroupRequest{
			Org:       env.org,
			Usergroup: "viewers",
			Role:      database.OrganizationRoleNameViewer,
		})
		require.NoError(t, err)
		env.addProjectUsergroup(t, env.admin, "viewers", database.ProjectRoleNameViewer)

		// The editor can't delete the usergroups that have an admin role.
		for _, name := range []string{"org-admins", "project-admins"} {
			_, err = env.editor.DeleteUsergroup(ctx, &adminv1.DeleteUsergroupRequest{Org: env.org, Usergroup: name})
			requireNonAdminDenied(t, err)
			_, err = env.admin.GetUsergroup(ctx, &adminv1.GetUsergroupRequest{Org: env.org, Usergroup: name})
			require.NoError(t, err)
		}

		// The editor can still delete the usergroup that only has non-admin roles.
		_, err = env.editor.DeleteUsergroup(ctx, &adminv1.DeleteUsergroupRequest{Org: env.org, Usergroup: "viewers"})
		require.NoError(t, err)

		// The admin can still delete the usergroups that have an admin role.
		for _, name := range []string{"org-admins", "project-admins"} {
			_, err = env.admin.DeleteUsergroup(ctx, &adminv1.DeleteUsergroupRequest{Org: env.org, Usergroup: name})
			require.NoError(t, err)
		}
	})

	t.Run("Members of a usergroup that has a project admin role", func(t *testing.T) {
		env := newAdminRolesEnv(t, fix)

		// The admin creates a usergroup with the admin role on the project and adds a member to it.
		env.createUsergroup(t, "project-admins")
		env.addProjectUsergroup(t, env.admin, "project-admins", database.ProjectRoleNameAdmin)
		u3, _ := fix.NewUser(t)
		env.addOrgMember(t, env.admin, u3.Email, database.OrganizationRoleNameViewer)
		_, err := env.admin.AddUsergroupMemberUser(ctx, &adminv1.AddUsergroupMemberUserRequest{
			Org:       env.org,
			Usergroup: "project-admins",
			Email:     u3.Email,
		})
		require.NoError(t, err)

		// The editor can't make themselves a project admin by joining the usergroup.
		_, err = env.editor.AddUsergroupMemberUser(ctx, &adminv1.AddUsergroupMemberUserRequest{
			Org:       env.org,
			Usergroup: "project-admins",
			Email:     env.editorUser.Email,
		})
		requireNonAdminDenied(t, err)
		proj, err := env.editor.GetProject(ctx, &adminv1.GetProjectRequest{Org: env.org, Project: env.project})
		require.NoError(t, err)
		require.False(t, proj.ProjectPermissions.ManageProject)
		require.False(t, proj.ProjectPermissions.ManageProjectAdmins)

		// The editor can't add other users to the usergroup either, directly or when adding them to the org or project.
		u4, _ := fix.NewUser(t)
		_, err = env.editor.AddOrganizationMemberUser(ctx, &adminv1.AddOrganizationMemberUserRequest{
			Org:        env.org,
			Email:      u4.Email,
			Role:       database.OrganizationRoleNameViewer,
			Usergroups: []string{"project-admins"},
		})
		requireNonAdminDenied(t, err)
		_, err = env.editor.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{
			Org:        env.org,
			Project:    env.project,
			Email:      u4.Email,
			Role:       database.ProjectRoleNameViewer,
			Usergroups: []string{"project-admins"},
		})
		requireNonAdminDenied(t, err)
		_, err = env.editor.AddOrganizationMemberUser(ctx, &adminv1.AddOrganizationMemberUserRequest{
			Org:        env.org,
			Email:      randomName() + "@example.com",
			Role:       database.OrganizationRoleNameViewer,
			Usergroups: []string{"project-admins"},
		})
		requireNonAdminDenied(t, err)

		// The editor can't remove a member from the usergroup, which would revoke their admin role on the project.
		_, err = env.editor.RemoveUsergroupMemberUser(ctx, &adminv1.RemoveUsergroupMemberUserRequest{
			Org:       env.org,
			Usergroup: "project-admins",
			Email:     u3.Email,
		})
		requireNonAdminDenied(t, err)
		members, err := env.admin.ListUsergroupMemberUsers(ctx, &adminv1.ListUsergroupMemberUsersRequest{Org: env.org, Usergroup: "project-admins"})
		require.NoError(t, err)
		require.Len(t, members.Members, 1)
		require.Equal(t, u3.Email, members.Members[0].UserEmail)

		// An org editor who is an admin of the project can change the usergroup's members.
		u5, c5 := fix.NewUser(t)
		env.addOrgMember(t, env.admin, u5.Email, database.OrganizationRoleNameEditor)
		env.addProjectMember(t, env.admin, u5.Email, database.ProjectRoleNameAdmin)
		_, err = c5.AddUsergroupMemberUser(ctx, &adminv1.AddUsergroupMemberUserRequest{
			Org:       env.org,
			Usergroup: "project-admins",
			Email:     u4.Email,
		})
		require.ErrorContains(t, err, "not a member of the organization") // Passed the permission checks
		env.addOrgMember(t, env.admin, u4.Email, database.OrganizationRoleNameViewer)
		_, err = c5.AddUsergroupMemberUser(ctx, &adminv1.AddUsergroupMemberUserRequest{
			Org:       env.org,
			Usergroup: "project-admins",
			Email:     u4.Email,
		})
		require.NoError(t, err)

		// But not once the usergroup is also an admin of a project they are not an admin of.
		_, err = env.admin.CreateProject(ctx, &adminv1.CreateProjectRequest{
			Org:        env.org,
			Project:    "proj2",
			ProdSlots:  1,
			SkipDeploy: true,
		})
		require.NoError(t, err)
		_, err = env.admin.AddProjectMemberUsergroup(ctx, &adminv1.AddProjectMemberUsergroupRequest{
			Org:       env.org,
			Project:   "proj2",
			Usergroup: "project-admins",
			Role:      database.ProjectRoleNameAdmin,
		})
		require.NoError(t, err)
		_, err = c5.RemoveUsergroupMemberUser(ctx, &adminv1.RemoveUsergroupMemberUserRequest{
			Org:       env.org,
			Usergroup: "project-admins",
			Email:     u4.Email,
		})
		requireNonAdminDenied(t, err)

		// The admin can still change the usergroup's members.
		_, err = env.admin.RemoveUsergroupMemberUser(ctx, &adminv1.RemoveUsergroupMemberUserRequest{
			Org:       env.org,
			Usergroup: "project-admins",
			Email:     u4.Email,
		})
		require.NoError(t, err)
	})

	t.Run("Managed usergroups that have a project admin role", func(t *testing.T) {
		env := newAdminRolesEnv(t, fix)

		// The admin gives the managed usergroup for guests the admin role on the project.
		env.addProjectUsergroup(t, env.admin, database.UsergroupNameAutogroupGuests, database.ProjectRoleNameAdmin)
		requireEditorIsNotProjectAdmin := func() {
			t.Helper()
			proj, err := env.editor.GetProject(ctx, &adminv1.GetProjectRequest{Org: env.org, Project: env.project})
			require.NoError(t, err)
			require.False(t, proj.ProjectPermissions.ManageProjectAdmins)
		}
		requireEditorIsNotProjectAdmin()

		// The editor can't make themselves a project admin by changing their own org role to guest, which would add them to the usergroup.
		_, err := env.editor.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{
			Org:   env.org,
			Email: env.editorUser.Email,
			Role:  database.OrganizationRoleNameGuest,
		})
		requireNonAdminDenied(t, err)
		requireEditorIsNotProjectAdmin()

		// The editor can't add guests to the org, as members or invites.
		u3, _ := fix.NewUser(t)
		for _, email := range []string{u3.Email, randomName() + "@example.com"} {
			_, err = env.editor.AddOrganizationMemberUser(ctx, &adminv1.AddOrganizationMemberUserRequest{
				Org:   env.org,
				Email: email,
				Role:  database.OrganizationRoleNameGuest,
			})
			requireNonAdminDenied(t, err)
		}

		// The editor can't add users from outside the org to the project, since it makes them guests of the org.
		for _, email := range []string{u3.Email, randomName() + "@example.com"} {
			_, err = env.editor.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{
				Org:     env.org,
				Project: env.project,
				Email:   email,
				Role:    database.ProjectRoleNameViewer,
			})
			requireNonAdminDenied(t, err)
		}
		u4, c4 := fix.NewUser(t)
		_, err = c4.RequestProjectAccess(ctx, &adminv1.RequestProjectAccessRequest{
			Org:     env.org,
			Project: env.project,
			Role:    database.ProjectRoleNameViewer,
		})
		require.NoError(t, err)
		proj, err := fix.Admin.DB.FindProjectByName(ctx, env.org, env.project)
		require.NoError(t, err)
		accessReq, err := fix.Admin.DB.FindProjectAccessRequest(ctx, proj.ID, u4.ID)
		require.NoError(t, err)
		_, err = env.editor.ApproveProjectAccess(ctx, &adminv1.ApproveProjectAccessRequest{
			Id:   accessReq.ID,
			Role: database.ProjectRoleNameViewer,
		})
		requireNonAdminDenied(t, err)

		// Nor can an admin of another project, by whitelisting a domain on it.
		u5, c5 := fix.NewUserWithDomain(t, "managed-groups.test")
		env.addOrgMember(t, env.admin, u5.Email, database.OrganizationRoleNameViewer)
		_, err = env.admin.CreateProject(ctx, &adminv1.CreateProjectRequest{
			Org:        env.org,
			Project:    "proj2",
			ProdSlots:  1,
			SkipDeploy: true,
		})
		require.NoError(t, err)
		_, err = env.admin.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{
			Org:     env.org,
			Project: "proj2",
			Email:   u5.Email,
			Role:    database.ProjectRoleNameAdmin,
		})
		require.NoError(t, err)
		_, err = c5.CreateProjectWhitelistedDomain(ctx, &adminv1.CreateProjectWhitelistedDomainRequest{
			Org:     env.org,
			Project: "proj2",
			Domain:  "managed-groups.test",
			Role:    database.ProjectRoleNameViewer,
		})
		requireNonAdminDenied(t, err)

		// None of the requests left a member, invite or whitelist behind.
		invites, err := env.admin.ListOrganizationInvites(ctx, &adminv1.ListOrganizationInvitesRequest{Org: env.org})
		require.NoError(t, err)
		require.Empty(t, invites.Invites)
		guests, err := env.admin.ListUsergroupMemberUsers(ctx, &adminv1.ListUsergroupMemberUsersRequest{Org: env.org, Usergroup: database.UsergroupNameAutogroupGuests})
		require.NoError(t, err)
		require.Empty(t, guests.Members)
		whitelist, err := env.admin.ListProjectWhitelistedDomains(ctx, &adminv1.ListProjectWhitelistedDomainsRequest{Org: env.org, Project: "proj2"})
		require.NoError(t, err)
		require.Empty(t, whitelist.Domains)

		// The admin adds a guest and invites another. The editor can't take them out of the usergroup by giving them a non-guest role.
		env.addOrgMember(t, env.admin, u3.Email, database.OrganizationRoleNameGuest)
		guestEmail := randomName() + "@example.com"
		env.addOrgMember(t, env.admin, guestEmail, database.OrganizationRoleNameGuest)
		for _, email := range []string{u3.Email, guestEmail} {
			_, err = env.editor.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{
				Org:   env.org,
				Email: email,
				Role:  database.OrganizationRoleNameViewer,
			})
			requireNonAdminDenied(t, err)
		}
		_, err = env.editor.AddOrganizationMemberUser(ctx, &adminv1.AddOrganizationMemberUserRequest{
			Org:   env.org,
			Email: guestEmail,
			Role:  database.OrganizationRoleNameViewer,
		})
		requireNonAdminDenied(t, err)
		require.Equal(t, database.OrganizationRoleNameGuest, env.orgInvite(t, guestEmail).RoleName)

		// The editor can still add non-guest members and invites, and change their role to another non-guest role.
		u6, _ := fix.NewUser(t)
		for _, email := range []string{u6.Email, randomName() + "@example.com"} {
			env.addOrgMember(t, env.editor, email, database.OrganizationRoleNameViewer)
			_, err = env.editor.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{
				Org:   env.org,
				Email: email,
				Role:  database.OrganizationRoleNameEditor,
			})
			require.NoError(t, err)
		}

		// The admin can still do all of it.
		_, err = env.admin.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{
			Org:   env.org,
			Email: u3.Email,
			Role:  database.OrganizationRoleNameViewer,
		})
		require.NoError(t, err)
		_, err = env.admin.ApproveProjectAccess(ctx, &adminv1.ApproveProjectAccessRequest{
			Id:   accessReq.ID,
			Role: database.ProjectRoleNameViewer,
		})
		require.NoError(t, err)
		guests, err = env.admin.ListUsergroupMemberUsers(ctx, &adminv1.ListUsergroupMemberUsersRequest{Org: env.org, Usergroup: database.UsergroupNameAutogroupGuests})
		require.NoError(t, err)
		require.Len(t, guests.Members, 1)
		require.Equal(t, u4.Email, guests.Members[0].UserEmail)
	})

	t.Run("Managed usergroups that make the caller a project admin", func(t *testing.T) {
		env := newAdminRolesEnv(t, fix)

		// The admin gives the managed usergroup for non-guest members the admin role on the project, like an org's default project role can.
		adminRole := database.ProjectRoleNameAdmin
		_, err := env.admin.SetProjectMemberUsergroupRole(ctx, &adminv1.SetProjectMemberUsergroupRoleRequest{
			Org:       env.org,
			Project:   env.project,
			Usergroup: database.UsergroupNameAutogroupMembers,
			Role:      &adminRole,
		})
		require.NoError(t, err)

		// The editor is in that usergroup, so they are a project admin and can add or remove others from it by managing org members.
		proj, err := env.editor.GetProject(ctx, &adminv1.GetProjectRequest{Org: env.org, Project: env.project})
		require.NoError(t, err)
		require.True(t, proj.ProjectPermissions.ManageProjectAdmins)
		u3, _ := fix.NewUser(t)
		env.addOrgMember(t, env.editor, u3.Email, database.OrganizationRoleNameViewer)
		for _, role := range []string{database.OrganizationRoleNameGuest, database.OrganizationRoleNameViewer} {
			_, err = env.editor.SetOrganizationMemberUserRole(ctx, &adminv1.SetOrganizationMemberUserRoleRequest{
				Org:   env.org,
				Email: u3.Email,
				Role:  role,
			})
			require.NoError(t, err)
		}
	})

	t.Run("Approving an access request from a project admin", func(t *testing.T) {
		env := newAdminRolesEnv(t, fix)

		// A user requests access to the project, and is then added to the project as an admin without the request being resolved.
		u3, c3 := fix.NewUser(t)
		_, err := c3.RequestProjectAccess(ctx, &adminv1.RequestProjectAccessRequest{
			Org:     env.org,
			Project: env.project,
			Role:    database.ProjectRoleNameViewer,
		})
		require.NoError(t, err)
		env.addProjectMember(t, env.admin, u3.Email, database.ProjectRoleNameAdmin)
		proj, err := fix.Admin.DB.FindProjectByName(ctx, env.org, env.project)
		require.NoError(t, err)
		accessReq, err := fix.Admin.DB.FindProjectAccessRequest(ctx, proj.ID, u3.ID)
		require.NoError(t, err)

		// The editor can't demote the admin by approving the stale request with a non-admin role.
		_, err = env.editor.ApproveProjectAccess(ctx, &adminv1.ApproveProjectAccessRequest{
			Id:   accessReq.ID,
			Role: database.ProjectRoleNameViewer,
		})
		requireNonAdminDenied(t, err)
		require.Equal(t, database.ProjectRoleNameAdmin, env.projectMemberRole(t, u3.Email))

		// The admin can still approve it.
		_, err = env.admin.ApproveProjectAccess(ctx, &adminv1.ApproveProjectAccessRequest{
			Id:   accessReq.ID,
			Role: database.ProjectRoleNameViewer,
		})
		require.NoError(t, err)
		require.Equal(t, database.ProjectRoleNameViewer, env.projectMemberRole(t, u3.Email))

		// The editor can still approve a request from a user who is not an admin, but not with an admin role.
		u4, c4 := fix.NewUser(t)
		_, err = c4.RequestProjectAccess(ctx, &adminv1.RequestProjectAccessRequest{
			Org:     env.org,
			Project: env.project,
			Role:    database.ProjectRoleNameViewer,
		})
		require.NoError(t, err)
		accessReq, err = fix.Admin.DB.FindProjectAccessRequest(ctx, proj.ID, u4.ID)
		require.NoError(t, err)
		_, err = env.editor.ApproveProjectAccess(ctx, &adminv1.ApproveProjectAccessRequest{
			Id:   accessReq.ID,
			Role: database.ProjectRoleNameAdmin,
		})
		requireNonAdminDenied(t, err)
		_, err = env.editor.ApproveProjectAccess(ctx, &adminv1.ApproveProjectAccessRequest{
			Id:   accessReq.ID,
			Role: database.ProjectRoleNameViewer,
		})
		require.NoError(t, err)
		require.Equal(t, database.ProjectRoleNameViewer, env.projectMemberRole(t, u4.Email))
	})
}

// adminRolesEnv is an org with one project, an admin, and an editor who has the editor role on both the org and the project.
// The editor can manage members, but not admins.
type adminRolesEnv struct {
	org        string
	project    string
	admin      *client.Client
	editor     *client.Client
	editorUser *database.User
}

func newAdminRolesEnv(t *testing.T, fix *testadmin.Fixture) *adminRolesEnv {
	ctx := t.Context()

	_, adminClient := fix.NewUser(t)
	org, err := adminClient.CreateOrganization(ctx, &adminv1.CreateOrganizationRequest{Name: randomName()})
	require.NoError(t, err)
	proj, err := adminClient.CreateProject(ctx, &adminv1.CreateProjectRequest{
		Org:        org.Organization.Name,
		Project:    "proj1",
		ProdSlots:  1,
		SkipDeploy: true,
	})
	require.NoError(t, err)

	env := &adminRolesEnv{
		org:     org.Organization.Name,
		project: proj.Project.Name,
		admin:   adminClient,
	}

	env.editorUser, env.editor = fix.NewUser(t)
	env.addOrgMember(t, env.admin, env.editorUser.Email, database.OrganizationRoleNameEditor)
	env.addProjectMember(t, env.admin, env.editorUser.Email, database.ProjectRoleNameEditor)

	return env
}

func (e *adminRolesEnv) addOrgMember(t *testing.T, c *client.Client, email, role string) {
	_, err := c.AddOrganizationMemberUser(t.Context(), &adminv1.AddOrganizationMemberUserRequest{
		Org:   e.org,
		Email: email,
		Role:  role,
	})
	require.NoError(t, err)
}

func (e *adminRolesEnv) addProjectMember(t *testing.T, c *client.Client, email, role string) {
	_, err := c.AddProjectMemberUser(t.Context(), &adminv1.AddProjectMemberUserRequest{
		Org:     e.org,
		Project: e.project,
		Email:   email,
		Role:    role,
	})
	require.NoError(t, err)
}

func (e *adminRolesEnv) createUsergroup(t *testing.T, name string) {
	_, err := e.admin.CreateUsergroup(t.Context(), &adminv1.CreateUsergroupRequest{
		Org:  e.org,
		Name: name,
	})
	require.NoError(t, err)
}

func (e *adminRolesEnv) addProjectUsergroup(t *testing.T, c *client.Client, usergroup, role string) {
	_, err := c.AddProjectMemberUsergroup(t.Context(), &adminv1.AddProjectMemberUsergroupRequest{
		Org:       e.org,
		Project:   e.project,
		Usergroup: usergroup,
		Role:      role,
	})
	require.NoError(t, err)
}

func (e *adminRolesEnv) projectMemberRole(t *testing.T, email string) string {
	res, err := e.admin.GetProjectMemberUser(t.Context(), &adminv1.GetProjectMemberUserRequest{
		Org:     e.org,
		Project: e.project,
		Email:   email,
	})
	require.NoError(t, err)
	return res.Member.RoleName
}

func (e *adminRolesEnv) projectUsergroupRole(t *testing.T, usergroup string) string {
	res, err := e.admin.ListProjectMemberUsergroups(t.Context(), &adminv1.ListProjectMemberUsergroupsRequest{
		Org:     e.org,
		Project: e.project,
	})
	require.NoError(t, err)
	for _, m := range res.Members {
		if m.GroupName == usergroup {
			return m.RoleName
		}
	}
	require.Fail(t, "usergroup is not a member of the project", usergroup)
	return ""
}

func (e *adminRolesEnv) projectInvite(t *testing.T, email string) *adminv1.ProjectInvite {
	res, err := e.admin.ListProjectInvites(t.Context(), &adminv1.ListProjectInvitesRequest{
		Org:     e.org,
		Project: e.project,
	})
	require.NoError(t, err)
	for _, invite := range res.Invites {
		if invite.Email == email {
			return invite
		}
	}
	require.Fail(t, "project invite not found", email)
	return nil
}

func (e *adminRolesEnv) orgInvite(t *testing.T, email string) *adminv1.OrganizationInvite {
	res, err := e.admin.ListOrganizationInvites(t.Context(), &adminv1.ListOrganizationInvitesRequest{Org: e.org})
	require.NoError(t, err)
	for _, invite := range res.Invites {
		if invite.Email == email {
			return invite
		}
	}
	require.Fail(t, "org invite not found", email)
	return nil
}

// requireNonAdminDenied checks that the error is the permission error returned to callers who try to grant, change or revoke an admin role without being allowed to manage admins.
func requireNonAdminDenied(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	require.Equal(t, codes.PermissionDenied, status.Code(err), "unexpected error: %v", err)
	require.ErrorContains(t, err, "non-admin")
}
