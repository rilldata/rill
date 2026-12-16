package server

import (
	"context"
	"errors"
	"slices"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/server/auth"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *Server) ListUsergroupsForOrganizationAndUser(ctx context.Context, req *adminv1.ListUsergroupsForOrganizationAndUserRequest) (*adminv1.ListUsergroupsForOrganizationAndUserResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.user_id", req.UserId),
	)

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	if !auth.GetClaims(ctx).OrganizationPermissions(ctx, org.ID).ReadOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to list user groups for user")
	}

	pageToken, err := unmarshalPageToken(req.PageToken)
	if err != nil {
		return nil, err
	}
	pageSize := validPageSize(req.PageSize)

	usergroups, err := s.admin.DB.FindUsergroupsForOrganizationAndUser(ctx, org.ID, req.UserId, pageToken.Val, pageSize)
	if err != nil {
		return nil, err
	}

	nextToken := ""
	if len(usergroups) >= pageSize {
		nextToken = marshalPageToken(usergroups[len(usergroups)-1].Name)
	}

	dtos := make([]*adminv1.Usergroup, len(usergroups))
	for i, group := range usergroups {
		dtos[i] = usergroupToPB(group)
	}

	return &adminv1.ListUsergroupsForOrganizationAndUserResponse{
		Usergroups:    dtos,
		NextPageToken: nextToken,
	}, nil
}

func (s *Server) CreateUsergroup(ctx context.Context, req *adminv1.CreateUsergroupRequest) (*adminv1.CreateUsergroupResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.name", req.Name),
	)

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, org.ID).ManageOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to add org user group")
	}

	grp, err := s.admin.DB.InsertUsergroup(ctx, &database.InsertUsergroupOptions{
		Name:    req.Name,
		OrgID:   org.ID,
		Managed: false,
	})
	if err != nil {
		return nil, err
	}

	return &adminv1.CreateUsergroupResponse{
		Usergroup: usergroupToPB(grp),
	}, nil
}

func (s *Server) GetUsergroup(ctx context.Context, req *adminv1.GetUsergroupRequest) (*adminv1.GetUsergroupResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.usergroup", req.Usergroup),
	)

	usergroup, err := s.admin.DB.FindUsergroupByName(ctx, req.Org, req.Usergroup)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, usergroup.OrgID).ReadOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to get org user group")
	}

	return &adminv1.GetUsergroupResponse{
		Usergroup: usergroupToPB(usergroup),
	}, nil
}

func (s *Server) UpdateUsergroup(ctx context.Context, req *adminv1.UpdateUsergroupRequest) (*adminv1.UpdateUsergroupResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.usergroup", req.Usergroup),
	)
	if req.NewName != nil {
		observability.AddRequestAttributes(ctx, attribute.String("args.new_name", *req.NewName))
	}
	if req.Description != nil {
		observability.AddRequestAttributes(ctx, attribute.String("args.description", *req.Description))
	}

	usergroup, err := s.admin.DB.FindUsergroupByName(ctx, req.Org, req.Usergroup)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, usergroup.OrgID).ManageOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to update org user group")
	}

	if usergroup.Managed {
		return nil, status.Error(codes.FailedPrecondition, "cannot edit managed user group")
	}

	if req.NewName != nil {
		usergroup, err = s.admin.DB.UpdateUsergroupName(ctx, *req.NewName, usergroup.ID)
		if err != nil {
			return nil, err
		}
	}

	if req.Description != nil {
		usergroup, err = s.admin.DB.UpdateUsergroupDescription(ctx, *req.Description, usergroup.ID)
		if err != nil {
			return nil, err
		}
	}

	return &adminv1.UpdateUsergroupResponse{
		Usergroup: usergroupToPB(usergroup),
	}, nil
}

func (s *Server) ListOrganizationMemberUsergroups(ctx context.Context, req *adminv1.ListOrganizationMemberUsergroupsRequest) (*adminv1.ListOrganizationMemberUsergroupsResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
	)

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, org.ID).ReadOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to list org user groups")
	}

	token, err := unmarshalPageToken(req.PageToken)
	if err != nil {
		return nil, err
	}
	pageSize := validPageSize(req.PageSize)

	var roleID string
	if req.Role != "" {
		role, err := s.admin.DB.FindOrganizationRole(ctx, req.Role)
		if err != nil {
			return nil, err
		}
		roleID = role.ID
	}

	members, err := s.admin.DB.FindOrganizationMemberUsergroups(ctx, org.ID, roleID, req.IncludeCounts, token.Val, pageSize)
	if err != nil {
		return nil, err
	}

	nextToken := ""
	if len(members) >= pageSize {
		nextToken = marshalPageToken(members[len(members)-1].Name)
	}

	dtos := make([]*adminv1.MemberUsergroup, len(members))
	for i, usergroup := range members {
		dtos[i] = memberUsergroupToPB(usergroup)
	}

	return &adminv1.ListOrganizationMemberUsergroupsResponse{
		Members:       dtos,
		NextPageToken: nextToken,
	}, nil
}

func (s *Server) ListProjectMemberUsergroups(ctx context.Context, req *adminv1.ListProjectMemberUsergroupsRequest) (*adminv1.ListProjectMemberUsergroupsResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.project", req.Project),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID).ReadProjectMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to list project user groups")
	}

	token, err := unmarshalPageToken(req.PageToken)
	if err != nil {
		return nil, err
	}
	pageSize := validPageSize(req.PageSize)

	var roleID string
	if req.Role != "" {
		role, err := s.admin.DB.FindProjectRole(ctx, req.Role)
		if err != nil {
			return nil, err
		}
		roleID = role.ID
	}

	members, err := s.admin.DB.FindProjectMemberUsergroups(ctx, proj.ID, roleID, req.IncludeCounts, token.Val, pageSize)
	if err != nil {
		return nil, err
	}

	nextToken := ""
	if len(members) >= pageSize {
		nextToken = marshalPageToken(members[len(members)-1].Name)
	}

	dtos := make([]*adminv1.MemberUsergroup, len(members))
	for i, m := range members {
		dtos[i] = memberUsergroupToPB(m)
	}

	return &adminv1.ListProjectMemberUsergroupsResponse{
		Members:       dtos,
		NextPageToken: nextToken,
	}, nil
}

func (s *Server) DeleteUsergroup(ctx context.Context, req *adminv1.DeleteUsergroupRequest) (*adminv1.DeleteUsergroupResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.usergroup", req.Usergroup),
	)

	usergroup, err := s.admin.DB.FindUsergroupByName(ctx, req.Org, req.Usergroup)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, usergroup.OrgID).ManageOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to delete org user group")
	}

	if usergroup.Managed {
		return nil, status.Error(codes.FailedPrecondition, "cannot edit managed user group")
	}

	// Deleting the group revokes the roles it gives its members.
	adminRoles, err := s.checkUsergroupAdminRoles(ctx, usergroup)
	if err != nil {
		return nil, err
	}

	// The group is only deleted if its admin roles are still the ones checked here.
	err = s.admin.DB.DeleteUsergroup(ctx, usergroup.ID, adminRoles)
	if err != nil {
		return nil, roleUpdateError(err)
	}

	return &adminv1.DeleteUsergroupResponse{}, nil
}

func (s *Server) AddOrganizationMemberUsergroup(ctx context.Context, req *adminv1.AddOrganizationMemberUsergroupRequest) (*adminv1.AddOrganizationMemberUsergroupResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.usergroup", req.Usergroup),
		attribute.String("args.role", req.Role),
	)

	usergroup, err := s.admin.DB.FindUsergroupByName(ctx, req.Org, req.Usergroup)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, usergroup.OrgID).ManageOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to set org user group role")
	}

	if usergroup.Managed {
		return nil, status.Error(codes.FailedPrecondition, "cannot edit managed user group")
	}

	role, err := s.admin.DB.FindOrganizationRole(ctx, req.Role)
	if err != nil {
		return nil, err
	}
	err = checkAdminRoleChange(claims.OrganizationPermissions(ctx, usergroup.OrgID).ManageOrgAdmins, false, role.Admin)
	if err != nil {
		return nil, err
	}

	err = s.admin.DB.InsertOrganizationMemberUsergroup(ctx, usergroup.ID, usergroup.OrgID, role.ID)
	if err != nil {
		return nil, err
	}

	return &adminv1.AddOrganizationMemberUsergroupResponse{}, nil
}

func (s *Server) SetOrganizationMemberUsergroupRole(ctx context.Context, req *adminv1.SetOrganizationMemberUsergroupRoleRequest) (*adminv1.SetOrganizationMemberUsergroupRoleResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.usergroup", req.Usergroup),
		attribute.String("args.role", req.Role),
	)

	usergroup, err := s.admin.DB.FindUsergroupByName(ctx, req.Org, req.Usergroup)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, usergroup.OrgID).ManageOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to set org user group role")
	}

	if usergroup.Managed {
		return nil, status.Error(codes.FailedPrecondition, "cannot edit managed user group")
	}

	role, err := s.admin.DB.FindOrganizationRole(ctx, req.Role)
	if err != nil {
		return nil, err
	}
	currentRole, err := s.admin.DB.FindOrganizationMemberUsergroupRole(ctx, usergroup.ID, usergroup.OrgID)
	if err != nil {
		return nil, err
	}
	err = checkAdminRoleChange(claims.OrganizationPermissions(ctx, usergroup.OrgID).ManageOrgAdmins, currentRole.Admin, role.Admin)
	if err != nil {
		return nil, err
	}

	err = s.admin.DB.UpdateOrganizationMemberUsergroup(ctx, usergroup.ID, usergroup.OrgID, currentRole.ID, role.ID)
	if err != nil {
		return nil, roleUpdateError(err)
	}

	return &adminv1.SetOrganizationMemberUsergroupRoleResponse{}, nil
}

func (s *Server) RemoveOrganizationMemberUsergroup(ctx context.Context, req *adminv1.RemoveOrganizationMemberUsergroupRequest) (*adminv1.RemoveOrganizationMemberUsergroupResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.usergroup", req.Usergroup),
	)

	usergroup, err := s.admin.DB.FindUsergroupByName(ctx, req.Org, req.Usergroup)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, usergroup.OrgID).ManageOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to revoke org user group role")
	}

	if usergroup.Managed {
		return nil, status.Error(codes.FailedPrecondition, "cannot edit managed user group")
	}

	currentRole, err := s.admin.DB.FindOrganizationMemberUsergroupRole(ctx, usergroup.ID, usergroup.OrgID)
	if err != nil {
		return nil, err
	}
	err = checkAdminRoleChange(claims.OrganizationPermissions(ctx, usergroup.OrgID).ManageOrgAdmins, currentRole.Admin, false)
	if err != nil {
		return nil, err
	}

	// The role is only removed if it is still the role checked here.
	err = s.admin.DB.DeleteOrganizationMemberUsergroup(ctx, usergroup.ID, usergroup.OrgID, currentRole.ID)
	if err != nil {
		return nil, roleUpdateError(err)
	}

	return &adminv1.RemoveOrganizationMemberUsergroupResponse{}, nil
}

func (s *Server) AddProjectMemberUsergroup(ctx context.Context, req *adminv1.AddProjectMemberUsergroupRequest) (*adminv1.AddProjectMemberUsergroupResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.usergroup", req.Usergroup),
		attribute.String("args.role", req.Role),
	)
	if req.RestrictResources != nil {
		observability.AddRequestAttributes(ctx, attribute.Bool("args.restrict_resources", req.GetRestrictResources()))
	}
	if len(req.Resources) > 0 {
		observability.AddRequestAttributes(ctx, attribute.StringSlice("args.resources", resourcesString(req.Resources)))
	}

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID).ManageProjectMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to add project user group role")
	}

	role, err := s.admin.DB.FindProjectRole(ctx, req.Role)
	if err != nil {
		return nil, err
	}
	canManageAdmins := claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID).ManageProjectAdmins
	err = checkAdminRoleChange(canManageAdmins, false, role.Admin)
	if err != nil {
		return nil, err
	}

	usergroup, err := s.admin.DB.FindUsergroupByName(ctx, req.Org, req.Usergroup)
	if err != nil {
		return nil, err
	}

	keepExistingRestrictions := req.RestrictResources == nil && len(req.Resources) == 0
	restrictResources := valOrDefault(req.RestrictResources, false) || len(req.Resources) > 0
	resources := resourceNamesFromProto(req.Resources)

	err = s.admin.DB.InsertProjectMemberUsergroup(ctx, usergroup.ID, proj.ID, role.ID, restrictResources, resources)
	if err != nil {
		if !errors.Is(err, database.ErrNotUnique) {
			return nil, err
		}
		// The group is already a member, so this replaces its current role.
		currentRole, err := s.admin.DB.FindProjectMemberUsergroupRole(ctx, usergroup.ID, proj.ID)
		if err != nil {
			return nil, err
		}
		err = checkAdminRoleChange(canManageAdmins, currentRole.Admin, role.Admin)
		if err != nil {
			return nil, err
		}
		if keepExistingRestrictions {
			ug, err := s.admin.DB.FindProjectMemberUsergroup(ctx, usergroup.ID, proj.ID)
			if err != nil {
				return nil, err
			}
			restrictResources = ug.RestrictResources
			resources = ug.Resources
		}
		if err := s.admin.DB.UpdateProjectMemberUsergroup(ctx, usergroup.ID, proj.ID, currentRole.ID, role.ID, restrictResources, resources); err != nil {
			return nil, roleUpdateError(err)
		}
	}

	return &adminv1.AddProjectMemberUsergroupResponse{}, nil
}

func (s *Server) SetProjectMemberUsergroupRole(ctx context.Context, req *adminv1.SetProjectMemberUsergroupRoleRequest) (*adminv1.SetProjectMemberUsergroupRoleResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.usergroup", req.Usergroup),
	)
	if req.Role != nil {
		observability.AddRequestAttributes(ctx, attribute.String("args.role", *req.Role))
	}
	if req.RestrictResources != nil {
		observability.AddRequestAttributes(ctx, attribute.Bool("args.restrict_resources", *req.RestrictResources))
	}
	if len(req.Resources) > 0 {
		observability.AddRequestAttributes(ctx, attribute.StringSlice("args.resources", resourcesString(req.Resources)))
	}

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID).ManageProjectMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to set project user group role")
	}

	usergroup, err := s.admin.DB.FindUsergroupByName(ctx, req.Org, req.Usergroup)
	if err != nil {
		return nil, err
	}

	// figure out role to assign
	currentRole, err := s.admin.DB.FindProjectMemberUsergroupRole(ctx, usergroup.ID, proj.ID)
	if err != nil {
		return nil, err
	}
	role := currentRole // keep existing
	if req.Role != nil {
		role, err = s.admin.DB.FindProjectRole(ctx, *req.Role)
		if err != nil {
			return nil, err
		}
	}
	err = checkAdminRoleChange(claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID).ManageProjectAdmins, currentRole.Admin, role.Admin)
	if err != nil {
		return nil, err
	}

	keepExistingRestrictions := req.RestrictResources == nil && len(req.Resources) == 0
	restrictResources := valOrDefault(req.RestrictResources, false)
	resources := resourceNamesFromProto(req.Resources)

	if keepExistingRestrictions {
		ug, err := s.admin.DB.FindProjectMemberUsergroup(ctx, usergroup.ID, proj.ID)
		if err != nil {
			return nil, err
		}
		restrictResources = ug.RestrictResources
		resources = ug.Resources
	}

	err = s.admin.DB.UpdateProjectMemberUsergroup(ctx, usergroup.ID, proj.ID, currentRole.ID, role.ID, restrictResources, resources)
	if err != nil {
		return nil, roleUpdateError(err)
	}

	return &adminv1.SetProjectMemberUsergroupRoleResponse{}, nil
}

func (s *Server) RemoveProjectMemberUsergroup(ctx context.Context, req *adminv1.RemoveProjectMemberUsergroupRequest) (*adminv1.RemoveProjectMemberUsergroupResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.usergroup", req.Usergroup),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID).ManageProjectMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to revoke project user group role")
	}

	usergroup, err := s.admin.DB.FindUsergroupByName(ctx, req.Org, req.Usergroup)
	if err != nil {
		return nil, err
	}

	currentRole, err := s.admin.DB.FindProjectMemberUsergroupRole(ctx, usergroup.ID, proj.ID)
	if err != nil {
		return nil, err
	}
	err = checkAdminRoleChange(claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID).ManageProjectAdmins, currentRole.Admin, false)
	if err != nil {
		return nil, err
	}

	// The role is only removed if it is still the role checked here.
	err = s.admin.DB.DeleteProjectMemberUsergroup(ctx, usergroup.ID, proj.ID, currentRole.ID)
	if err != nil {
		return nil, roleUpdateError(err)
	}

	return &adminv1.RemoveProjectMemberUsergroupResponse{}, nil
}

func (s *Server) AddUsergroupMemberUser(ctx context.Context, req *adminv1.AddUsergroupMemberUserRequest) (*adminv1.AddUsergroupMemberUserResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.usergroup", req.Usergroup),
		attribute.String("args.email", req.Email),
	)

	groups, err := s.resolveUsergroupsForMembership(ctx, req.Org, []string{req.Usergroup}, false)
	if err != nil {
		return nil, err
	}
	group := groups[0]

	user, err := s.admin.DB.FindUserByEmail(ctx, req.Email)
	if err != nil {
		if !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}
		// did not find user, check if there is any pending invite
		invite, err := s.admin.DB.FindOrganizationInvite(ctx, group.OrgID, req.Email)
		if err != nil {
			if !errors.Is(err, database.ErrNotFound) {
				return nil, err
			}
			// there is no pending invite return error
			return nil, status.Error(codes.FailedPrecondition, "user is not a member of the organization")
		}
		// add group to the invite, dedupe the group ids
		groupIDs, changed := mergeUnique(invite.UsergroupIDs, []string{group.ID})
		if changed {
			err = s.admin.DB.UpdateOrganizationInviteUsergroups(ctx, invite.ID, groupIDs)
			if err != nil {
				return nil, err
			}
		}

		return &adminv1.AddUsergroupMemberUserResponse{}, nil
	}

	isOrgMember, err := s.admin.DB.CheckUserIsAnOrganizationMember(ctx, user.ID, group.OrgID)
	if err != nil {
		return nil, err
	}
	if !isOrgMember {
		return nil, status.Error(codes.FailedPrecondition, "user is not a member of the organization")
	}

	err = s.admin.DB.InsertUsergroupMemberUser(ctx, group.ID, user.ID)
	if err != nil {
		return nil, err
	}

	return &adminv1.AddUsergroupMemberUserResponse{}, nil
}

// resolveUsergroupsForMembership looks up the named user groups in the org and checks that the caller may add or remove members from them.
// It is shared by the handlers that add users to groups directly or through an invite, so the rules cannot drift between them.
// The returned groups are deduplicated and preserve the order of names.
// With forceAccess (superuser), the permission checks are skipped but managed groups are still rejected.
func (s *Server) resolveUsergroupsForMembership(ctx context.Context, orgName string, names []string, forceAccess bool) ([]*database.Usergroup, error) {
	claims := auth.GetClaims(ctx)
	groups := make([]*database.Usergroup, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		group, err := s.admin.DB.FindUsergroupByName(ctx, orgName, name)
		if err != nil {
			return nil, err
		}
		if seen[group.ID] {
			continue
		}
		seen[group.ID] = true

		if !forceAccess && !claims.OrganizationPermissions(ctx, group.OrgID).ManageOrgMembers {
			return nil, status.Error(codes.PermissionDenied, "not allowed to manage user group members")
		}

		if group.Managed {
			return nil, status.Error(codes.FailedPrecondition, "cannot edit managed user group")
		}

		// Changing the group's members grants or revokes the roles it gives them.
		if !forceAccess {
			_, err = s.checkUsergroupAdminRoles(ctx, group)
			if err != nil {
				return nil, err
			}
		}

		groups = append(groups, group)
	}
	return groups, nil
}

// checkUsergroupAdminRoles checks that the caller may manage admins in the org and in every project where the user group has an admin role.
// It guards operations that change who the group's roles apply to (changing its members or deleting it),
// since a caller who can't manage admins could otherwise use the group to grant or revoke an admin role.
// It returns the admin roles it checked.
func (s *Server) checkUsergroupAdminRoles(ctx context.Context, group *database.Usergroup) (*database.UsergroupAdminRoles, error) {
	claims := auth.GetClaims(ctx)
	res := &database.UsergroupAdminRoles{}

	// Managed groups can't have an org role.
	if !group.Managed {
		orgRole, err := s.admin.DB.FindOrganizationMemberUsergroupRole(ctx, group.ID, group.OrgID)
		if err != nil && !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}
		res.OrgAdmin = orgRole != nil && orgRole.Admin
		if res.OrgAdmin && !claims.OrganizationPermissions(ctx, group.OrgID).ManageOrgAdmins {
			return nil, status.Error(codes.PermissionDenied, "as a non-admin you are not allowed to edit a group that has an admin role")
		}
	}

	projectIDs, err := s.admin.DB.FindProjectIDsForAdminUsergroup(ctx, group.ID)
	if err != nil {
		return nil, err
	}
	for _, projectID := range projectIDs {
		if !claims.ProjectPermissions(ctx, group.OrgID, projectID).ManageProjectAdmins {
			return nil, status.Errorf(codes.PermissionDenied, "as a non-admin you are not allowed to edit or change the members of group %q since it has an admin role on a project", group.Name)
		}
	}
	res.ProjectIDs = projectIDs

	return res, nil
}

// checkManagedUsergroupsAdminRoles applies checkUsergroupAdminRoles to the managed user groups that a user joins or leaves when their org role changes from currentRole to newRole.
// Every org member is in autogroup:users, and in either autogroup:members or autogroup:guests depending on whether their role is a guest role.
// So giving a user a role in the org, or switching them between a guest and a non-guest role, also grants or revokes the project roles of those groups.
// Pass nil for currentRole if the user is not a member of the org yet. It also applies to invites, since accepting one gives the user the invite's role.
func (s *Server) checkManagedUsergroupsAdminRoles(ctx context.Context, orgName string, currentRole, newRole *database.OrganizationRole) error {
	var names []string
	switch {
	case currentRole == nil && newRole.Guest:
		names = []string{database.UsergroupNameAutogroupUsers, database.UsergroupNameAutogroupGuests}
	case currentRole == nil:
		names = []string{database.UsergroupNameAutogroupUsers, database.UsergroupNameAutogroupMembers}
	case currentRole.Guest != newRole.Guest:
		names = []string{database.UsergroupNameAutogroupMembers, database.UsergroupNameAutogroupGuests}
	}

	for _, name := range names {
		group, err := s.admin.DB.FindUsergroupByName(ctx, orgName, name)
		if err != nil {
			return err
		}
		_, err = s.checkUsergroupAdminRoles(ctx, group)
		if err != nil {
			return err
		}
	}

	return nil
}

// checkAddOrganizationGuest checks that the caller may add a user to the org as a guest, considering the managed user groups that guests are in.
// It applies when a user who is not a member of the org is given access to one of its projects, which also makes them a guest of the org.
func (s *Server) checkAddOrganizationGuest(ctx context.Context, orgName string) error {
	guestRole, err := s.admin.DB.FindOrganizationRole(ctx, database.OrganizationRoleNameGuest)
	if err != nil {
		return err
	}
	return s.checkManagedUsergroupsAdminRoles(ctx, orgName, nil, guestRole)
}

func (s *Server) ListUsergroupMemberUsers(ctx context.Context, req *adminv1.ListUsergroupMemberUsersRequest) (*adminv1.ListUsergroupMemberUsersResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.usergroup", req.Usergroup),
	)

	group, err := s.admin.DB.FindUsergroupByName(ctx, req.Org, req.Usergroup)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, group.OrgID).ReadOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to list user group members")
	}

	token, err := unmarshalPageToken(req.PageToken)
	if err != nil {
		return nil, err
	}
	pageSize := validPageSize(req.PageSize)

	members, err := s.admin.DB.FindUsergroupMemberUsers(ctx, group.ID, token.Val, pageSize)
	if err != nil {
		return nil, err
	}

	nextToken := ""
	if len(members) >= pageSize {
		nextToken = marshalPageToken(members[len(members)-1].Email)
	}

	dtos := make([]*adminv1.UsergroupMemberUser, len(members))
	for i, member := range members {
		dtos[i] = usergroupMemberUserToPB(member)
	}

	return &adminv1.ListUsergroupMemberUsersResponse{
		Members:       dtos,
		NextPageToken: nextToken,
	}, nil
}

func (s *Server) ListUsergroupsForProjectAndUser(ctx context.Context, req *adminv1.ListUsergroupsForProjectAndUserRequest) (*adminv1.ListUsergroupsForProjectAndUserResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.email", req.Email),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	if !auth.GetClaims(ctx).ProjectPermissions(ctx, proj.OrganizationID, proj.ID).ReadProjectMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to read project members")
	}

	user, err := s.admin.DB.FindUserByEmail(ctx, req.Email)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil, status.Error(codes.NotFound, "user not found")
		}
		return nil, err
	}

	usergroups, err := s.admin.DB.FindProjectMemberUsergroupsForUser(ctx, proj.ID, user.ID)
	if err != nil {
		return nil, err
	}

	return &adminv1.ListUsergroupsForProjectAndUserResponse{
		Usergroups: memberUsergroupsToPB(usergroups),
	}, nil
}

func (s *Server) RemoveUsergroupMemberUser(ctx context.Context, req *adminv1.RemoveUsergroupMemberUserRequest) (*adminv1.RemoveUsergroupMemberUserResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.usergroup", req.Usergroup),
		attribute.String("args.email", req.Email),
	)

	groups, err := s.resolveUsergroupsForMembership(ctx, req.Org, []string{req.Usergroup}, false)
	if err != nil {
		return nil, err
	}
	group := groups[0]

	user, err := s.admin.DB.FindUserByEmail(ctx, req.Email)
	if err != nil {
		if !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}
		// did not find user, check if there is a pending invite that would add them to the group on acceptance
		invite, err := s.admin.DB.FindOrganizationInvite(ctx, group.OrgID, req.Email)
		if err != nil {
			if !errors.Is(err, database.ErrNotFound) {
				return nil, err
			}
			return nil, status.Error(codes.NotFound, "user not found")
		}
		if !slices.Contains(invite.UsergroupIDs, group.ID) {
			return nil, status.Error(codes.NotFound, "user is not a member of the usergroup")
		}
		groupIDs := slices.DeleteFunc(slices.Clone(invite.UsergroupIDs), func(id string) bool { return id == group.ID })
		err = s.admin.DB.UpdateOrganizationInviteUsergroups(ctx, invite.ID, groupIDs)
		if err != nil {
			return nil, err
		}
		return &adminv1.RemoveUsergroupMemberUserResponse{}, nil
	}

	err = s.admin.DB.DeleteUsergroupMemberUser(ctx, group.ID, user.ID)
	if err != nil {
		return nil, err
	}

	return &adminv1.RemoveUsergroupMemberUserResponse{}, nil
}

// usergroupIDs returns the IDs of the given groups.
func usergroupIDs(groups []*database.Usergroup) []string {
	ids := make([]string, len(groups))
	for i, g := range groups {
		ids[i] = g.ID
	}
	return ids
}

// mergeUnique appends the values in add that are not already in existing, preserving order.
// It reports whether anything was added, so callers can skip a no-op write.
func mergeUnique(existing, add []string) ([]string, bool) {
	res := slices.Clone(existing)
	for _, v := range add {
		if !slices.Contains(res, v) {
			res = append(res, v)
		}
	}
	return res, len(res) != len(existing)
}

func usergroupToPB(group *database.Usergroup) *adminv1.Usergroup {
	return &adminv1.Usergroup{
		GroupId:          group.ID,
		GroupName:        group.Name,
		GroupDescription: group.Description,
		Managed:          group.Managed,
		CreatedOn:        timestamppb.New(group.CreatedOn),
		UpdatedOn:        timestamppb.New(group.UpdatedOn),
	}
}

func memberUsergroupToPB(member *database.MemberUsergroup) *adminv1.MemberUsergroup {
	return &adminv1.MemberUsergroup{
		GroupId:           member.ID,
		GroupName:         member.Name,
		GroupManaged:      member.Managed,
		RoleName:          member.RoleName,
		UsersCount:        uint32(member.UsersCount),
		CreatedOn:         timestamppb.New(member.CreatedOn),
		UpdatedOn:         timestamppb.New(member.UpdatedOn),
		Resources:         resourceNamesToPB(member.Resources),
		RestrictResources: member.RestrictResources,
	}
}

func memberUsergroupsToPB(groups []*database.MemberUsergroup) []*adminv1.MemberUsergroup {
	dtos := make([]*adminv1.MemberUsergroup, len(groups))
	for i, group := range groups {
		dtos[i] = memberUsergroupToPB(group)
	}
	return dtos
}
