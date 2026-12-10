package server

import (
	"context"
	"errors"

	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/admin/database"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *Server) ListRoles(ctx context.Context, req *adminv1.ListRolesRequest) (*adminv1.ListRolesResponse, error) {
	orgRoles, err := s.admin.DB.FindOrganizationRoles(ctx)
	if err != nil {
		return nil, err
	}

	projRoles, err := s.admin.DB.FindProjectRoles(ctx)
	if err != nil {
		return nil, err
	}

	orgRolesPB := make([]*adminv1.OrganizationRole, len(orgRoles))
	for i, r := range orgRoles {
		orgRolesPB[i] = organizationRoleToDTO(r)
	}

	projRolesPB := make([]*adminv1.ProjectRole, len(projRoles))
	for i, r := range projRoles {
		projRolesPB[i] = projectRoleToDTO(r)
	}

	return &adminv1.ListRolesResponse{
		OrganizationRoles: orgRolesPB,
		ProjectRoles:      projRolesPB,
	}, nil
}

func organizationRoleToDTO(r *database.OrganizationRole) *adminv1.OrganizationRole {
	perms := admin.UnionOrgRoles(&adminv1.OrganizationPermissions{}, r)
	return &adminv1.OrganizationRole{
		Id:          r.ID,
		Name:        r.Name,
		Permissions: perms,
	}
}

func projectRoleToDTO(r *database.ProjectRole) *adminv1.ProjectRole {
	perms := admin.UnionProjectRoles(&adminv1.ProjectPermissions{}, r)
	return &adminv1.ProjectRole{
		Id:          r.ID,
		Name:        r.Name,
		Permissions: perms,
	}
}

// checkAdminRoleChange checks that the caller may change a role assignment from its current role to a new role.
// Assigning, changing and revoking an admin role all require permission to manage admins (ManageOrgAdmins or ManageProjectAdmins).
// It must be called for every change to the role of a member, usergroup or invite, including when an existing assignment is replaced or removed as part of another operation.
// Pass false for currentIsAdmin if there is no current assignment, and false for newIsAdmin if the assignment is being removed.
func checkAdminRoleChange(canManageAdmins, currentIsAdmin, newIsAdmin bool) error {
	if canManageAdmins {
		return nil
	}
	if currentIsAdmin {
		return status.Error(codes.PermissionDenied, "as a non-admin you are not allowed to change or remove an admin role")
	}
	if newIsAdmin {
		return status.Error(codes.PermissionDenied, "as a non-admin you are not allowed to assign an admin role")
	}
	return nil
}

// roleUpdateError maps the error from a role update or removal that is conditional on the role the caller was authorized against.
// Such an update or removal doesn't find the assignment when its role was changed or removed by another request in the meantime,
// in which case the request is rejected rather than overwriting or removing a role that the checks didn't cover.
// A retry then finds the new role, or returns a not found error if the assignment is gone.
func roleUpdateError(err error) error {
	if errors.Is(err, database.ErrNotFound) {
		return status.Error(codes.Aborted, "the role was changed or removed by another request, please try again")
	}
	return err
}
