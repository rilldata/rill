package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/rilldata/rill/admin/billing"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/pkg/publicemail"
	"github.com/rilldata/rill/admin/provisioner"
	"github.com/rilldata/rill/admin/server/auth"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *Server) ListOrganizations(ctx context.Context, req *adminv1.ListOrganizationsRequest) (*adminv1.ListOrganizationsResponse, error) {
	// Check the request is made by an authenticated user
	claims := auth.GetClaims(ctx)
	if claims.OwnerType() != auth.OwnerTypeUser {
		return nil, status.Error(codes.Unauthenticated, "not authenticated as a user")
	}

	token, err := unmarshalPageToken(req.PageToken)
	if err != nil {
		return nil, err
	}
	pageSize := validPageSize(req.PageSize)

	orgs, err := s.admin.DB.FindOrganizationsForUser(ctx, claims.OwnerID(), token.Val, pageSize)
	if err != nil {
		return nil, err
	}

	nextToken := ""
	if len(orgs) >= pageSize {
		nextToken = marshalPageToken(orgs[len(orgs)-1].Name)
	}

	pbs := make([]*adminv1.Organization, len(orgs))
	for i, org := range orgs {
		pbs[i] = s.organizationToDTO(org, false)
	}

	return &adminv1.ListOrganizationsResponse{Organizations: pbs, NextPageToken: nextToken}, nil
}

func (s *Server) GetOrganization(ctx context.Context, req *adminv1.GetOrganizationRequest) (*adminv1.GetOrganizationResponse, error) {
	observability.AddRequestAttributes(ctx, attribute.String("args.org", req.Org))

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	perms := claims.OrganizationPermissions(ctx, org.ID)
	forceAccess := claims.Superuser(ctx) && req.SuperuserForceAccess
	if !perms.ReadOrg && !forceAccess {
		ok, err := s.admin.DB.CheckOrganizationHasPublicProjects(ctx, org.ID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, status.Error(codes.PermissionDenied, "not allowed to read org")
		}

		perms.Guest = true
		perms.ReadOrg = true
		perms.ReadProjects = true
	}

	// TODO: This is used to update plan name cache and can be removed a few months after Feb 2025 when plans have been cached for most orgs.
	// after that we can return nil plan name for uncached orgs, discussion - https://github.com/rilldata/rill/pull/6338#discussion_r1952713404
	if org.BillingPlanName == nil && org.BillingCustomerID != "" {
		_, org, err = s.getSubscriptionAndUpdateOrg(ctx, org)
		if err != nil {
			return nil, err
		}
	}

	return &adminv1.GetOrganizationResponse{
		Organization: s.organizationToDTO(org, perms.ManageOrg || forceAccess),
		Permissions:  perms,
	}, nil
}

func (s *Server) GetOrganizationNameForDomain(ctx context.Context, req *adminv1.GetOrganizationNameForDomainRequest) (*adminv1.GetOrganizationNameForDomainResponse, error) {
	observability.AddRequestAttributes(ctx, attribute.String("args.domain", req.Domain))

	org, err := s.admin.DB.FindOrganizationByCustomDomain(ctx, req.Domain)
	if err != nil {
		return nil, err
	}

	// NOTE: Not checking auth on purpose. This needs to be a public endpoint.

	return &adminv1.GetOrganizationNameForDomainResponse{
		Name: org.Name,
	}, nil
}

func (s *Server) CreateOrganization(ctx context.Context, req *adminv1.CreateOrganizationRequest) (*adminv1.CreateOrganizationResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Name),
		attribute.String("args.description", req.Description),
	)

	// Check the request is made by an authenticated user
	claims := auth.GetClaims(ctx)
	if claims.OwnerType() != auth.OwnerTypeUser {
		return nil, status.Error(codes.Unauthenticated, "not authenticated as a user")
	}

	user, err := s.admin.DB.FindUser(ctx, claims.OwnerID())
	if err != nil {
		return nil, err
	}

	if s.opts.DisableOrgCreation {
		return nil, status.Error(codes.FailedPrecondition, "creating organizations is currently disabled")
	}

	if !claims.Superuser(ctx) {
		// check single user org limit for this user
		count, err := s.admin.DB.CountSingleuserOrganizationsForMemberUser(ctx, user.ID)
		if err != nil {
			return nil, err
		}
		if user.QuotaSingleuserOrgs >= 0 && count >= user.QuotaSingleuserOrgs {
			return nil, status.Errorf(codes.FailedPrecondition, "quota exceeded: you can only create %d single-user orgs", user.QuotaSingleuserOrgs)
		}
	}

	org, err := s.admin.CreateOrganizationForUser(ctx, user.ID, user.Email, req.Name, req.DisplayName, req.Description)
	if err != nil {
		return nil, err
	}

	return &adminv1.CreateOrganizationResponse{
		Organization: s.organizationToDTO(org, true),
	}, nil
}

func (s *Server) DeleteOrganization(ctx context.Context, req *adminv1.DeleteOrganizationRequest) (*adminv1.DeleteOrganizationResponse, error) {
	observability.AddRequestAttributes(ctx, attribute.String("args.org", req.Org))

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, org.ID).ManageOrg {
		return nil, status.Error(codes.PermissionDenied, "not allowed to delete org")
	}

	_, err = s.admin.Jobs.DeleteOrg(ctx, org.ID)
	if err != nil {
		return nil, err
	}

	return &adminv1.DeleteOrganizationResponse{}, nil
}

func (s *Server) UpdateOrganization(ctx context.Context, req *adminv1.UpdateOrganizationRequest) (*adminv1.UpdateOrganizationResponse, error) {
	observability.AddRequestAttributes(ctx, attribute.String("args.org", req.Org))
	if req.Description != nil {
		observability.AddRequestAttributes(ctx, attribute.String("args.description", *req.Description))
	}
	if req.NewName != nil {
		observability.AddRequestAttributes(ctx, attribute.String("args.new_name", *req.NewName))
	}
	if req.BillingEmail != nil {
		observability.AddRequestAttributes(ctx, attribute.String("args.billing_email", *req.BillingEmail))
	}
	if req.DisableProjectDomainAccess != nil {
		observability.AddRequestAttributes(ctx, attribute.Bool("args.disable_project_domain_access", *req.DisableProjectDomainAccess))
	}
	if req.DisplayName != nil {
		observability.AddRequestAttributes(ctx, attribute.String("args.display_name", *req.DisplayName))
	}

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, org.ID).ManageOrg {
		return nil, status.Error(codes.PermissionDenied, "not allowed to update org")
	}

	logoAssetID := org.LogoAssetID
	if req.LogoAssetId != nil { // Means it should be updated
		if *req.LogoAssetId == "" { // Means it should be cleared
			logoAssetID = nil
		} else {
			logoAssetID = req.LogoAssetId
		}
	}

	logoDarkAssetID := org.LogoDarkAssetID
	if req.LogoDarkAssetId != nil { // Means it should be updated
		if *req.LogoDarkAssetId == "" { // Means it should be cleared
			logoDarkAssetID = nil
		} else {
			logoDarkAssetID = req.LogoDarkAssetId
		}
	}

	faviconAssetID := org.FaviconAssetID
	if req.FaviconAssetId != nil { // Means it should be updated
		if *req.FaviconAssetId == "" { // Means it should be cleared
			faviconAssetID = nil
		} else {
			faviconAssetID = req.FaviconAssetId
		}
	}

	thumbnailAssetID := org.ThumbnailAssetID
	if req.ThumbnailAssetId != nil { // Means it should be updated
		if *req.ThumbnailAssetId == "" { // Means it should be cleared
			thumbnailAssetID = nil
		} else {
			thumbnailAssetID = req.ThumbnailAssetId
		}
	}

	defaultProjectRoleID := org.DefaultProjectRoleID
	if req.DefaultProjectRole != nil {
		if *req.DefaultProjectRole == "" {
			defaultProjectRoleID = nil
		} else {
			role, err := s.admin.DB.FindProjectRole(ctx, *req.DefaultProjectRole)
			if err != nil {
				return nil, fmt.Errorf("failed to find role %q: %w", *req.DefaultProjectRole, err)
			}
			defaultProjectRoleID = &role.ID
		}
	}

	nameChanged := req.NewName != nil && *req.NewName != org.Name
	emailChanged := req.BillingEmail != nil && *req.BillingEmail != org.BillingEmail
	org, err = s.admin.DB.UpdateOrganization(ctx, org.ID, &database.UpdateOrganizationOptions{
		Name:                                valOrDefault(req.NewName, org.Name),
		DisplayName:                         valOrDefault(req.DisplayName, org.DisplayName),
		Description:                         valOrDefault(req.Description, org.Description),
		LogoAssetID:                         logoAssetID,
		LogoDarkAssetID:                     logoDarkAssetID,
		FaviconAssetID:                      faviconAssetID,
		ThumbnailAssetID:                    thumbnailAssetID,
		CustomDomain:                        org.CustomDomain,
		DefaultProjectRoleID:                defaultProjectRoleID,
		DefaultProvisioner:                  org.DefaultProvisioner,
		DisableProjectDomainAccess:          req.DisableProjectDomainAccess,
		QuotaProjects:                       org.QuotaProjects,
		QuotaDeployments:                    org.QuotaDeployments,
		QuotaSlotsTotal:                     org.QuotaSlotsTotal,
		QuotaSlotsPerDeployment:             org.QuotaSlotsPerDeployment,
		QuotaOutstandingInvites:             org.QuotaOutstandingInvites,
		QuotaStorageLimitBytesPerDeployment: org.QuotaStorageLimitBytesPerDeployment,
		QuotaSeats:                          org.QuotaSeats,
		BillingCustomerID:                   org.BillingCustomerID,
		PaymentCustomerID:                   org.PaymentCustomerID,
		BillingEmail:                        valOrDefault(req.BillingEmail, org.BillingEmail),
		BillingPlanName:                     org.BillingPlanName,
		BillingPlanDisplayName:              org.BillingPlanDisplayName,
		CreatedByUserID:                     org.CreatedByUserID,
	})
	if err != nil {
		return nil, err
	}

	if nameChanged {
		err := s.admin.UpdateOrgDeploymentAnnotations(ctx, org)
		if err != nil {
			return nil, err
		}
	}

	if emailChanged {
		if org.BillingCustomerID != "" {
			err = s.admin.Biller.UpdateCustomerEmail(ctx, org.BillingCustomerID, org.BillingEmail)
			if err != nil {
				return nil, fmt.Errorf("failed to update billing email in biller: %w", err)
			}
		}
		if org.PaymentCustomerID != "" {
			err = s.admin.PaymentProvider.UpdateCustomerEmail(ctx, org.PaymentCustomerID, org.BillingEmail)
			if err != nil {
				return nil, fmt.Errorf("failed to update billing email in payment provider: %w", err)
			}
		}
	}

	return &adminv1.UpdateOrganizationResponse{
		Organization: s.organizationToDTO(org, true),
	}, nil
}

func (s *Server) ListOrganizationMemberUsers(ctx context.Context, req *adminv1.ListOrganizationMemberUsersRequest) (*adminv1.ListOrganizationMemberUsersResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.role", req.Role),
		attribute.Bool("include_counts", req.IncludeCounts),
	)

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	forceAccess := claims.Superuser(ctx) && req.SuperuserForceAccess
	if !claims.OrganizationPermissions(ctx, org.ID).ReadOrgMembers && !forceAccess {
		return nil, status.Error(codes.PermissionDenied, "not authorized to read org members")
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

	members, err := s.admin.DB.FindOrganizationMemberUsers(ctx, org.ID, roleID, req.IncludeCounts, token.Val, pageSize, req.SearchPattern)
	if err != nil {
		return nil, err
	}

	count, err := s.admin.DB.CountOrganizationMemberUsers(ctx, org.ID, roleID, req.SearchPattern, false)
	if err != nil {
		return nil, err
	}

	nextToken := ""
	if len(members) >= pageSize {
		nextToken = marshalPageToken(members[len(members)-1].Email)
	}

	dtos := make([]*adminv1.OrganizationMemberUser, len(members))
	for i, user := range members {
		dtos[i] = orgMemberUserToPB(user)
	}

	return &adminv1.ListOrganizationMemberUsersResponse{
		Members:       dtos,
		TotalCount:    uint32(count),
		NextPageToken: nextToken,
	}, nil
}

func (s *Server) ListOrganizationInvites(ctx context.Context, req *adminv1.ListOrganizationInvitesRequest) (*adminv1.ListOrganizationInvitesResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
	)

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, org.ID).ReadOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not authorized to read org members")
	}

	token, err := unmarshalPageToken(req.PageToken)
	if err != nil {
		return nil, err
	}
	pageSize := validPageSize(req.PageSize)

	// get pending user invites for this org
	userInvites, err := s.admin.DB.FindOrganizationInvites(ctx, org.ID, token.Val, pageSize)
	if err != nil {
		return nil, err
	}

	count, err := s.admin.DB.CountInvitesForOrganization(ctx, org.ID)
	if err != nil {
		return nil, err
	}

	nextToken := ""
	if len(userInvites) >= pageSize {
		nextToken = marshalPageToken(userInvites[len(userInvites)-1].Email)
	}

	invitesDtos := make([]*adminv1.OrganizationInvite, len(userInvites))
	for i, invite := range userInvites {
		invitesDtos[i] = orgInviteToPB(invite)
	}

	return &adminv1.ListOrganizationInvitesResponse{
		Invites:       invitesDtos,
		TotalCount:    uint32(count),
		NextPageToken: nextToken,
	}, nil
}

func (s *Server) AddOrganizationMemberUser(ctx context.Context, req *adminv1.AddOrganizationMemberUserRequest) (*adminv1.AddOrganizationMemberUserResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.email", req.Email),
		attribute.String("args.role", req.Role),
	)

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	forceAccess := claims.Superuser(ctx) && req.SuperuserForceAccess
	if !claims.OrganizationPermissions(ctx, org.ID).ManageOrgMembers && !forceAccess {
		return nil, status.Error(codes.PermissionDenied, "not allowed to add org members")
	}

	count, err := s.admin.DB.CountInvitesForOrganization(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	if org.QuotaOutstandingInvites >= 0 && count >= org.QuotaOutstandingInvites {
		return nil, status.Errorf(codes.FailedPrecondition, "quota exceeded: org can at most have %d outstanding invitations", org.QuotaOutstandingInvites)
	}

	role, err := s.admin.DB.FindOrganizationRole(ctx, req.Role)
	if err != nil {
		return nil, err
	}
	canManageAdmins := claims.OrganizationPermissions(ctx, org.ID).ManageOrgAdmins || forceAccess
	err = checkAdminRoleChange(canManageAdmins, false, role.Admin)
	if err != nil {
		return nil, err
	}

	var invitedByUserID, invitedByName string
	if claims.OwnerType() == auth.OwnerTypeUser {
		user, err := s.admin.DB.FindUser(ctx, claims.OwnerID())
		if err != nil && !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}
		if user != nil {
			invitedByUserID = user.ID
			invitedByName = user.DisplayName
		}
	}

	var attrs map[string]any
	if req.Attributes != nil {
		attrs = req.Attributes.AsMap()
	}

	// Resolve and validate the user groups up front, so an invalid group fails the request before anything is written or emailed.
	groups, err := s.resolveUsergroupsForMembership(ctx, org.Name, req.Usergroups, forceAccess)
	if err != nil {
		return nil, err
	}
	groupIDs := usergroupIDs(groups)

	user, err := s.admin.DB.FindUserByEmail(ctx, req.Email)
	if err != nil {
		if !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}

		// Accepting the invite adds the user to the managed user groups for the role.
		if !forceAccess {
			err = s.checkManagedUsergroupsAdminRoles(ctx, org.Name, nil, role)
			if err != nil {
				return nil, err
			}
		}

		// Invite user to join org
		err := s.admin.DB.InsertOrganizationInvite(ctx, &database.InsertOrganizationInviteOptions{
			Email:        req.Email,
			InviterID:    invitedByUserID,
			OrgID:        org.ID,
			RoleID:       role.ID,
			UsergroupIDs: groupIDs,
			Attributes:   attrs,
		})
		if err != nil {
			if !errors.Is(err, database.ErrNotUnique) {
				return nil, err
			}
			// Already invited. Update the invitation role.
			invite, err := s.admin.DB.FindOrganizationInvite(ctx, org.ID, req.Email)
			if err != nil {
				return nil, err
			}
			// Replacing the invite's role is subject to the same check as changing a member's role.
			inviteIsAdmin, err := s.admin.DB.FindOrganizationInviteAdminStatus(ctx, invite.ID)
			if err != nil {
				return nil, err
			}
			err = checkAdminRoleChange(canManageAdmins, inviteIsAdmin, role.Admin)
			if err != nil {
				return nil, err
			}
			inviteRole, err := s.admin.DB.FindOrganizationRoleByID(ctx, invite.OrgRoleID)
			if err != nil {
				return nil, err
			}
			if !forceAccess {
				err = s.checkManagedUsergroupsAdminRoles(ctx, org.Name, inviteRole, role)
				if err != nil {
					return nil, err
				}
			}
			// Update the role of the invite
			err = s.admin.DB.UpdateOrganizationInviteRole(ctx, invite.ID, invite.OrgRoleID, role.ID)
			if err != nil {
				return nil, roleUpdateError(err)
			}
			// Update the invite's attributes only when explicitly provided, to avoid clearing them on a plain re-invite.
			if req.Attributes != nil {
				err = s.admin.DB.UpdateOrganizationInviteAttributes(ctx, invite.ID, attrs)
				if err != nil {
					return nil, err
				}
			}
			// User groups are additive: merge them with the groups already on the invite.
			if mergedGroupIDs, changed := mergeUnique(invite.UsergroupIDs, groupIDs); changed {
				err = s.admin.DB.UpdateOrganizationInviteUsergroups(ctx, invite.ID, mergedGroupIDs)
				if err != nil {
					return nil, err
				}
			}
			// Fallthrough so we send the email again.
		}

		// Send invitation email
		err = s.admin.Email.SendOrganizationInvite(&email.OrganizationInvite{
			ToEmail:       req.Email,
			ToName:        "",
			AcceptURL:     s.admin.URLs.WithCustomDomain(org.CustomDomain).OrganizationInviteAccept(org.Name),
			OrgName:       org.Name,
			RoleName:      role.Name,
			InvitedByName: invitedByName,
		})
		if err != nil {
			return nil, err
		}

		return &adminv1.AddOrganizationMemberUserResponse{
			PendingSignup: true,
		}, nil
	}

	// Check the membership before inserting instead of relying on the unique violation:
	// a failed statement aborts the whole transaction, which would take the user group additions below with it.
	_, err = s.admin.DB.FindOrganizationMemberUser(ctx, org.ID, user.ID)
	if err != nil && !errors.Is(err, database.ErrNotFound) {
		return nil, err
	}
	alreadyMember := err == nil

	// A new member is added to the managed user groups for the role.
	if !alreadyMember && !forceAccess {
		err = s.checkManagedUsergroupsAdminRoles(ctx, org.Name, nil, role)
		if err != nil {
			return nil, err
		}
	}

	// Enforce the seat quota (counts billable member users, excluding internal Rill users; invites are limited by QuotaOutstandingInvites above).
	// An existing member already holds a seat, so only a new membership is charged against the quota.
	if !alreadyMember {
		seats, err := s.admin.DB.CountOrganizationMemberUsers(ctx, org.ID, "", "%@"+billing.InternalEmailDomain, true)
		if err != nil {
			return nil, err
		}
		if org.QuotaSeats >= 0 && seats >= org.QuotaSeats {
			return nil, status.Errorf(codes.FailedPrecondition, "quota exceeded: org %q is limited to %d seats", org.Name, org.QuotaSeats)
		}
	}

	// Insert the user in the org, its managed usergroups and the requested usergroups transactionally.
	// NOTE: txCtx carries the transaction, so it must be passed to the DB calls below, but not used after the commit.
	txCtx, tx, err := s.admin.DB.NewTx(ctx, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// An existing member keeps their current role and attributes, and we report the conflict after the commit below.
	// Unlike those, user groups are additive and org-scoped, so they are applied either way (like in AddProjectMemberUser).
	if !alreadyMember {
		err = s.admin.InsertOrganizationMemberUser(txCtx, org.ID, user.ID, role.ID, attrs, false)
		if err != nil {
			if !errors.Is(err, database.ErrNotUnique) {
				return nil, err
			}
			return nil, status.Error(codes.AlreadyExists, "user is already a member of the organization")
		}
	}

	err = s.admin.DB.InsertUsergroupsMemberUser(txCtx, user.ID, groupIDs)
	if err != nil {
		return nil, err
	}

	err = tx.Commit()
	if err != nil {
		return nil, err
	}

	if alreadyMember {
		return nil, status.Error(codes.AlreadyExists, "user is already a member of the organization")
	}

	err = s.admin.Email.SendOrganizationAddition(&email.OrganizationAddition{
		ToEmail:       req.Email,
		ToName:        "",
		OpenURL:       s.admin.URLs.WithCustomDomain(org.CustomDomain).Organization(org.Name),
		OrgName:       org.Name,
		RoleName:      role.Name,
		InvitedByName: invitedByName,
	})
	if err != nil {
		return nil, err
	}

	return &adminv1.AddOrganizationMemberUserResponse{
		PendingSignup: false,
	}, nil
}

func (s *Server) RemoveOrganizationMemberUser(ctx context.Context, req *adminv1.RemoveOrganizationMemberUserRequest) (*adminv1.RemoveOrganizationMemberUserResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.email", req.Email),
	)

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	user, err := s.admin.DB.FindUserByEmail(ctx, req.Email)
	if err != nil {
		if !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}

		// Only callers who can manage members can remove pending invites.
		// NOTE: If we change invites to accept/decline (instead of auto-accept on signup), we need to revisit this.
		claims := auth.GetClaims(ctx)
		if !claims.OrganizationPermissions(ctx, org.ID).ManageOrgMembers {
			return nil, status.Error(codes.PermissionDenied, "not allowed to remove org members")
		}

		// Check if there is a pending invite
		invite, err := s.admin.DB.FindOrganizationInvite(ctx, org.ID, req.Email)
		if err != nil {
			return nil, err
		}

		// Removing an invite is subject to the same check as removing a member.
		inviteIsAdmin, err := s.admin.DB.FindOrganizationInviteAdminStatus(ctx, invite.ID)
		if err != nil {
			return nil, err
		}
		err = checkAdminRoleChange(claims.OrganizationPermissions(ctx, org.ID).ManageOrgAdmins, inviteIsAdmin, false)
		if err != nil {
			return nil, err
		}
		// Deleting the invite also deletes its project invites, and the user no longer joins its usergroups,
		// so it is also subject to the check for every project where it would have made the user an admin.
		projectIDs, err := s.admin.DB.FindProjectIDsForAdminOrganizationInvite(ctx, invite.ID)
		if err != nil {
			return nil, err
		}
		for _, projectID := range projectIDs {
			err = checkAdminRoleChange(claims.ProjectPermissions(ctx, org.ID, projectID).ManageProjectAdmins, true, false)
			if err != nil {
				return nil, err
			}
		}

		// The invite is only deleted if its role and usergroups, which decide its admin status, are still the ones read with it.
		err = s.admin.DB.DeleteOrganizationInvite(ctx, invite.ID, invite.OrgRoleID, invite.UsergroupIDs)
		if err != nil {
			return nil, roleUpdateError(err)
		}

		return &adminv1.RemoveOrganizationMemberUserResponse{}, nil
	}

	// The caller must either have ManageOrgMembers permission or be the user being removed.
	claims := auth.GetClaims(ctx)
	isManager := claims.OrganizationPermissions(ctx, org.ID).ManageOrgMembers
	isSelf := claims.OwnerType() == auth.OwnerTypeUser && claims.OwnerID() == user.ID
	if !isManager && !isSelf {
		return nil, status.Error(codes.PermissionDenied, "not allowed to remove org members")
	}

	if org.BillingEmail == user.Email {
		return nil, status.Error(codes.FailedPrecondition, "this user is the billing email for the organization, please update the billing email before removing")
	}

	// The user is only removed if their role is still the role read here.
	// It is read before the admin status, so a role that changes after either check fails the removal.
	currentRole, err := s.admin.DB.FindOrganizationMemberUserRole(ctx, org.ID, user.ID)
	if err != nil {
		return nil, err
	}

	// Check admin status edge cases.
	// The user counts as an admin if they have an admin role directly or through a usergroup, since removing them from the org also removes them from its usergroups.
	isAdmin, isLastAdmin, err := s.admin.DB.FindOrganizationMemberUserAdminStatus(ctx, org.ID, user.ID)
	if err != nil {
		return nil, err
	}
	err = checkAdminRoleChange(claims.OrganizationPermissions(ctx, org.ID).ManageOrgAdmins, isAdmin, false)
	if err != nil {
		return nil, err
	}
	if isLastAdmin {
		return nil, status.Error(codes.FailedPrecondition, "cannot remove the last admin member")
	}

	// Removing the user from the org also removes them from its projects and usergroups,
	// so it is also subject to the check for every project where they are an admin, directly or through a usergroup.
	// Users may remove themselves whatever their project roles are.
	if !isSelf {
		projectIDs, err := s.admin.DB.FindProjectIDsForAdminOrganizationMemberUser(ctx, org.ID, user.ID)
		if err != nil {
			return nil, err
		}
		for _, projectID := range projectIDs {
			err = checkAdminRoleChange(claims.ProjectPermissions(ctx, org.ID, projectID).ManageProjectAdmins, true, false)
			if err != nil {
				return nil, err
			}
		}
	}

	err = s.admin.DeleteOrganizationMemberUser(ctx, org.ID, user.ID, currentRole.ID)
	if err != nil {
		return nil, roleUpdateError(err)
	}

	return &adminv1.RemoveOrganizationMemberUserResponse{}, nil
}

func (s *Server) SetOrganizationMemberUserRole(ctx context.Context, req *adminv1.SetOrganizationMemberUserRoleRequest) (*adminv1.SetOrganizationMemberUserRoleResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.email", req.Email),
		attribute.String("args.role", req.Role),
	)

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	forceAccess := claims.Superuser(ctx) && req.SuperuserForceAccess
	if !claims.OrganizationPermissions(ctx, org.ID).ManageOrgMembers && !forceAccess {
		return nil, status.Error(codes.PermissionDenied, "not allowed to set org members role")
	}

	role, err := s.admin.DB.FindOrganizationRole(ctx, req.Role)
	if err != nil {
		return nil, err
	}
	canManageAdmins := claims.OrganizationPermissions(ctx, org.ID).ManageOrgAdmins || forceAccess
	err = checkAdminRoleChange(canManageAdmins, false, role.Admin)
	if err != nil {
		return nil, err
	}

	user, err := s.admin.DB.FindUserByEmail(ctx, req.Email)
	if err != nil {
		if !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}
		// Check if there is a pending invite for this user
		invite, err := s.admin.DB.FindOrganizationInvite(ctx, org.ID, req.Email)
		if err != nil {
			return nil, err
		}
		inviteIsAdmin, err := s.admin.DB.FindOrganizationInviteAdminStatus(ctx, invite.ID)
		if err != nil {
			return nil, err
		}
		err = checkAdminRoleChange(canManageAdmins, inviteIsAdmin, role.Admin)
		if err != nil {
			return nil, err
		}
		inviteRole, err := s.admin.DB.FindOrganizationRoleByID(ctx, invite.OrgRoleID)
		if err != nil {
			return nil, err
		}
		if !forceAccess {
			err = s.checkManagedUsergroupsAdminRoles(ctx, org.Name, inviteRole, role)
			if err != nil {
				return nil, err
			}
		}
		err = s.admin.DB.UpdateOrganizationInviteRole(ctx, invite.ID, invite.OrgRoleID, role.ID)
		if err != nil {
			return nil, roleUpdateError(err)
		}
		return &adminv1.SetOrganizationMemberUserRoleResponse{}, nil
	}

	// The role is only updated if it is still the role read here.
	// It is read before the admin status, so a role that changes after either check fails the update instead of being overwritten.
	currentRole, err := s.admin.DB.FindOrganizationMemberUserRole(ctx, org.ID, user.ID)
	if err != nil {
		return nil, err
	}

	// Check admin status edge cases
	isAdmin, isLastAdmin, err := s.admin.DB.FindOrganizationMemberUserAdminStatus(ctx, org.ID, user.ID)
	if err != nil {
		return nil, err
	}
	err = checkAdminRoleChange(canManageAdmins, isAdmin, role.Admin)
	if err != nil {
		return nil, err
	}
	if isLastAdmin {
		return nil, status.Error(codes.FailedPrecondition, "cannot remove the last admin member")
	}

	// Switching between a guest and a non-guest role moves the user between managed user groups.
	if !forceAccess {
		err = s.checkManagedUsergroupsAdminRoles(ctx, org.Name, currentRole, role)
		if err != nil {
			return nil, err
		}
	}

	err = s.admin.UpdateOrganizationMemberUserRole(ctx, org.ID, user.ID, currentRole.ID, role.ID)
	if err != nil {
		return nil, roleUpdateError(err)
	}

	return &adminv1.SetOrganizationMemberUserRoleResponse{}, nil
}

func (s *Server) GetOrganizationMemberUser(ctx context.Context, req *adminv1.GetOrganizationMemberUserRequest) (*adminv1.GetOrganizationMemberUserResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.email", req.Email),
	)

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, org.ID).ReadOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to read org member")
	}

	user, err := s.admin.DB.FindUserByEmail(ctx, req.Email)
	if err != nil {
		return nil, err
	}

	// Find the organization member
	member, err := s.admin.DB.FindOrganizationMemberUser(ctx, org.ID, user.ID)
	if err != nil {
		return nil, err
	}

	return &adminv1.GetOrganizationMemberUserResponse{
		Member: orgMemberUserToPB(member),
	}, nil
}

func (s *Server) UpdateOrganizationMemberUserAttributes(ctx context.Context, req *adminv1.UpdateOrganizationMemberUserAttributesRequest) (*adminv1.UpdateOrganizationMemberUserAttributesResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.email", req.Email),
	)

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, org.ID).ManageOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to update org member attributes")
	}
	// Attributes feed the security policies of the org's projects, so changing those of an admin requires permission to manage admins, like changing their role.
	canManageAdmins := claims.OrganizationPermissions(ctx, org.ID).ManageOrgAdmins

	// Convert protobuf Struct to map[string]any
	var attributes map[string]any
	if req.Attributes != nil {
		attributes = req.Attributes.AsMap()
	}

	user, err := s.admin.DB.FindUserByEmail(ctx, req.Email)
	if err != nil {
		if !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}
		// Check if there is a pending invite for this user
		invite, err := s.admin.DB.FindOrganizationInvite(ctx, org.ID, req.Email)
		if err != nil {
			return nil, err
		}
		inviteIsAdmin, err := s.admin.DB.FindOrganizationInviteAdminStatus(ctx, invite.ID)
		if err != nil {
			return nil, err
		}
		if inviteIsAdmin && !canManageAdmins {
			return nil, status.Error(codes.PermissionDenied, "as a non-admin you are not allowed to update the attributes of an admin")
		}
		err = s.admin.DB.UpdateOrganizationInviteAttributes(ctx, invite.ID, attributes)
		if err != nil {
			return nil, err
		}
		return &adminv1.UpdateOrganizationMemberUserAttributesResponse{}, nil
	}

	isAdmin, _, err := s.admin.DB.FindOrganizationMemberUserAdminStatus(ctx, org.ID, user.ID)
	if err != nil {
		return nil, err
	}
	if isAdmin && !canManageAdmins {
		return nil, status.Error(codes.PermissionDenied, "as a non-admin you are not allowed to update the attributes of an admin")
	}

	// Update the attributes
	_, err = s.admin.DB.UpdateOrganizationMemberUserAttributes(ctx, org.ID, user.ID, attributes)
	if err != nil {
		return nil, err
	}

	return &adminv1.UpdateOrganizationMemberUserAttributesResponse{}, nil
}

func (s *Server) LeaveOrganization(ctx context.Context, req *adminv1.LeaveOrganizationRequest) (*adminv1.LeaveOrganizationResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
	)

	// Check the request is made by an authenticated user
	claims := auth.GetClaims(ctx)
	if claims.OwnerType() != auth.OwnerTypeUser {
		return nil, status.Error(codes.Unauthenticated, "not authenticated as a user")
	}

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	if !claims.OrganizationPermissions(ctx, org.ID).ManageOrgMembers {
		return nil, status.Error(codes.PermissionDenied, "not allowed to remove org members")
	}

	user, err := s.admin.DB.FindUser(ctx, claims.OwnerID())
	if err != nil {
		return nil, err
	}

	if org.BillingEmail == user.Email {
		return nil, status.Error(codes.FailedPrecondition, "this user is the billing email for the organization, please update the billing email before leaving")
	}

	// check if the user is the last admin
	_, isLastAdmin, err := s.admin.DB.FindOrganizationMemberUserAdminStatus(ctx, org.ID, user.ID)
	if err != nil {
		return nil, err
	}
	if isLastAdmin {
		return nil, status.Error(codes.FailedPrecondition, "cannot leave because you are the last admin")
	}

	// Users may leave whatever their role is.
	err = s.admin.DeleteOrganizationMemberUser(ctx, org.ID, user.ID, "")
	if err != nil {
		return nil, err
	}

	return &adminv1.LeaveOrganizationResponse{}, nil
}

func (s *Server) CreateWhitelistedDomain(ctx context.Context, req *adminv1.CreateWhitelistedDomainRequest) (*adminv1.CreateWhitelistedDomainResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.domain", req.Domain),
		attribute.String("args.role", req.Role),
	)

	claims := auth.GetClaims(ctx)
	if claims.OwnerType() != auth.OwnerTypeUser {
		return nil, status.Error(codes.Unauthenticated, "not authenticated as a user")
	}

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	if !claims.Superuser(ctx) {
		// NOTE: Purposefully checking for ManageOrg permission instead of ManageOrgMembers.
		// Only real admins should be able to add whitelisted domains.
		if !claims.OrganizationPermissions(ctx, org.ID).ManageOrg {
			return nil, status.Error(codes.PermissionDenied, "only org admins can add whitelisted domain")
		}
		// check if the user's domain matches the whitelist domain
		user, err := s.admin.DB.FindUser(ctx, claims.OwnerID())
		if err != nil {
			return nil, err
		}
		if !strings.HasSuffix(user.Email, "@"+req.Domain) {
			return nil, status.Error(codes.PermissionDenied, "Domain name doesn’t match verified email domain. Please contact Rill support.")
		}
		if publicemail.IsPublic(req.Domain) {
			return nil, status.Errorf(codes.InvalidArgument, "Public Domain %s cannot be whitelisted", req.Domain)
		}
	}

	role, err := s.admin.DB.FindOrganizationRole(ctx, req.Role)
	if err != nil {
		return nil, err
	}
	err = checkAdminRoleChange(claims.OrganizationPermissions(ctx, org.ID).ManageOrgAdmins, false, role.Admin)
	if err != nil {
		return nil, err
	}

	// find existing users belonging to the whitelisted domain to the org
	users, err := s.admin.DB.FindUsersByEmailPattern(ctx, "%@"+req.Domain, "", math.MaxInt)
	if err != nil {
		return nil, err
	}

	// filter out users who are already members of the org
	newUsers := make([]*database.User, 0)
	for _, user := range users {
		// check if user is already a member of the org
		exists, err := s.admin.DB.CheckUserIsAnOrganizationMember(ctx, user.ID, org.ID)
		if err != nil {
			return nil, err
		}
		if !exists {
			newUsers = append(newUsers, user)
		}
	}

	ctx, tx, err := s.admin.DB.NewTx(ctx, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = s.admin.DB.InsertOrganizationWhitelistedDomain(ctx, &database.InsertOrganizationWhitelistedDomainOptions{
		OrgID:     org.ID,
		OrgRoleID: role.ID,
		Domain:    req.Domain,
	})
	if err != nil {
		return nil, err
	}

	for _, user := range newUsers {
		err = s.admin.InsertOrganizationMemberUser(ctx, org.ID, user.ID, role.ID, nil, false)
		if err != nil {
			return nil, err
		}
	}

	err = tx.Commit()
	if err != nil {
		return nil, err
	}

	return &adminv1.CreateWhitelistedDomainResponse{}, nil
}

func (s *Server) RemoveWhitelistedDomain(ctx context.Context, req *adminv1.RemoveWhitelistedDomainRequest) (*adminv1.RemoveWhitelistedDomainResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.domain", req.Domain),
	)

	claims := auth.GetClaims(ctx)

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	if !(claims.OrganizationPermissions(ctx, org.ID).ManageOrg || claims.Superuser(ctx)) {
		return nil, status.Error(codes.PermissionDenied, "only org admins can remove whitelisted domain")
	}

	invite, err := s.admin.DB.FindOrganizationWhitelistedDomain(ctx, org.ID, req.Domain)
	if err != nil {
		return nil, err
	}

	err = s.admin.DB.DeleteOrganizationWhitelistedDomain(ctx, invite.ID)
	if err != nil {
		return nil, err
	}

	return &adminv1.RemoveWhitelistedDomainResponse{}, nil
}

func (s *Server) ListWhitelistedDomains(ctx context.Context, req *adminv1.ListWhitelistedDomainsRequest) (*adminv1.ListWhitelistedDomainsResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
	)

	claims := auth.GetClaims(ctx)

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	if !(claims.OrganizationPermissions(ctx, org.ID).ManageOrg || claims.Superuser(ctx)) {
		return nil, status.Error(codes.PermissionDenied, "only org admins can list whitelisted domain")
	}

	whitelistedDomains, err := s.admin.DB.FindOrganizationWhitelistedDomainForOrganizationWithJoinedRoleNames(ctx, org.ID)
	if err != nil {
		return nil, err
	}

	whitelistedDomainDtos := make([]*adminv1.WhitelistedDomain, len(whitelistedDomains))
	for i, whitelistedDomain := range whitelistedDomains {
		whitelistedDomainDtos[i] = whitelistedDomainToPB(whitelistedDomain)
	}

	return &adminv1.ListWhitelistedDomainsResponse{
		Domains: whitelistedDomainDtos,
	}, nil
}

func (s *Server) SudoUpdateOrganizationQuotas(ctx context.Context, req *adminv1.SudoUpdateOrganizationQuotasRequest) (*adminv1.SudoUpdateOrganizationQuotasResponse, error) {
	observability.AddRequestAttributes(ctx, attribute.String("args.org", req.Org))
	if req.Projects != nil {
		observability.AddRequestAttributes(ctx, attribute.Int("args.projects", int(*req.Projects)))
	}
	if req.Deployments != nil {
		observability.AddRequestAttributes(ctx, attribute.Int("args.deployments", int(*req.Deployments)))
	}
	if req.SlotsTotal != nil {
		observability.AddRequestAttributes(ctx, attribute.Int("args.slots_total", int(*req.SlotsTotal)))
	}
	if req.SlotsPerDeployment != nil {
		observability.AddRequestAttributes(ctx, attribute.Int("args.slots_per_deployment", int(*req.SlotsPerDeployment)))
	}
	if req.OutstandingInvites != nil {
		observability.AddRequestAttributes(ctx, attribute.Int("args.outstanding_invites", int(*req.OutstandingInvites)))
	}
	if req.Seats != nil {
		observability.AddRequestAttributes(ctx, attribute.Int("args.seats", int(*req.Seats)))
	}

	claims := auth.GetClaims(ctx)
	if !claims.Superuser(ctx) {
		return nil, status.Error(codes.PermissionDenied, "only superusers can manage quotas")
	}

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	opts := &database.UpdateOrganizationOptions{
		Name:                                req.Org,
		DisplayName:                         org.DisplayName,
		Description:                         org.Description,
		LogoAssetID:                         org.LogoAssetID,
		LogoDarkAssetID:                     org.LogoDarkAssetID,
		FaviconAssetID:                      org.FaviconAssetID,
		CustomDomain:                        org.CustomDomain,
		ThumbnailAssetID:                    org.ThumbnailAssetID,
		DefaultProjectRoleID:                org.DefaultProjectRoleID,
		DefaultProvisioner:                  org.DefaultProvisioner,
		DisableProjectDomainAccess:          nil,
		QuotaProjects:                       int(valOrDefault(req.Projects, int32(org.QuotaProjects))),
		QuotaDeployments:                    int(valOrDefault(req.Deployments, int32(org.QuotaDeployments))),
		QuotaSlotsTotal:                     int(valOrDefault(req.SlotsTotal, int32(org.QuotaSlotsTotal))),
		QuotaSlotsPerDeployment:             int(valOrDefault(req.SlotsPerDeployment, int32(org.QuotaSlotsPerDeployment))),
		QuotaOutstandingInvites:             int(valOrDefault(req.OutstandingInvites, int32(org.QuotaOutstandingInvites))),
		QuotaStorageLimitBytesPerDeployment: valOrDefault(req.StorageLimitBytesPerDeployment, org.QuotaStorageLimitBytesPerDeployment),
		QuotaSeats:                          int(valOrDefault(req.Seats, int32(org.QuotaSeats))),
		BillingCustomerID:                   org.BillingCustomerID,
		PaymentCustomerID:                   org.PaymentCustomerID,
		BillingEmail:                        org.BillingEmail,
		BillingPlanName:                     org.BillingPlanName,
		BillingPlanDisplayName:              org.BillingPlanDisplayName,
		CreatedByUserID:                     org.CreatedByUserID,
	}

	updatedOrg, err := s.admin.DB.UpdateOrganization(ctx, org.ID, opts)
	if err != nil {
		return nil, err
	}

	return &adminv1.SudoUpdateOrganizationQuotasResponse{
		Organization: s.organizationToDTO(updatedOrg, true),
	}, nil
}

func (s *Server) SudoUpdateOrganizationCustomDomain(ctx context.Context, req *adminv1.SudoUpdateOrganizationCustomDomainRequest) (*adminv1.SudoUpdateOrganizationCustomDomainResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Name),
		attribute.String("args.custom_domain", req.CustomDomain),
	)

	claims := auth.GetClaims(ctx)
	if !claims.Superuser(ctx) {
		return nil, status.Error(codes.PermissionDenied, "only superusers can manage custom domains")
	}

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Name)
	if err != nil {
		return nil, err
	}

	org, err = s.admin.DB.UpdateOrganization(ctx, org.ID, &database.UpdateOrganizationOptions{
		Name:                                org.Name,
		DisplayName:                         org.DisplayName,
		Description:                         org.Description,
		LogoAssetID:                         org.LogoAssetID,
		LogoDarkAssetID:                     org.LogoDarkAssetID,
		FaviconAssetID:                      org.FaviconAssetID,
		CustomDomain:                        req.CustomDomain,
		ThumbnailAssetID:                    org.ThumbnailAssetID,
		DefaultProjectRoleID:                org.DefaultProjectRoleID,
		DefaultProvisioner:                  org.DefaultProvisioner,
		DisableProjectDomainAccess:          nil,
		QuotaProjects:                       org.QuotaProjects,
		QuotaDeployments:                    org.QuotaDeployments,
		QuotaSlotsTotal:                     org.QuotaSlotsTotal,
		QuotaSlotsPerDeployment:             org.QuotaSlotsPerDeployment,
		QuotaOutstandingInvites:             org.QuotaOutstandingInvites,
		QuotaStorageLimitBytesPerDeployment: org.QuotaStorageLimitBytesPerDeployment,
		QuotaSeats:                          org.QuotaSeats,
		BillingCustomerID:                   org.BillingCustomerID,
		PaymentCustomerID:                   org.PaymentCustomerID,
		BillingEmail:                        org.BillingEmail,
		BillingPlanName:                     org.BillingPlanName,
		BillingPlanDisplayName:              org.BillingPlanDisplayName,
		CreatedByUserID:                     org.CreatedByUserID,
	})
	if err != nil {
		return nil, err
	}

	// If the custom domain changed, we need to update the deployment annotations for this org so that the new custom domain is picked up.
	if req.CustomDomain != org.CustomDomain {
		if err := s.admin.UpdateOrgDeploymentAnnotations(ctx, org); err != nil {
			return nil, err
		}
	}

	return &adminv1.SudoUpdateOrganizationCustomDomainResponse{
		Organization: s.organizationToDTO(org, true),
	}, nil
}

func (s *Server) SudoUpdateOrganizationDefaultProvisioner(ctx context.Context, req *adminv1.SudoUpdateOrganizationDefaultProvisionerRequest) (*adminv1.SudoUpdateOrganizationDefaultProvisionerResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.org", req.Org),
		attribute.String("args.default_provisioner", req.DefaultProvisioner),
	)

	claims := auth.GetClaims(ctx)
	if !claims.Superuser(ctx) {
		return nil, status.Error(codes.PermissionDenied, "only superusers can manage default provisioners")
	}

	err := s.validateRuntimeProvisioner(req.DefaultProvisioner)
	if err != nil {
		return nil, err
	}

	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	org, err = s.admin.DB.UpdateOrganization(ctx, org.ID, &database.UpdateOrganizationOptions{
		Name:                                org.Name,
		DisplayName:                         org.DisplayName,
		Description:                         org.Description,
		LogoAssetID:                         org.LogoAssetID,
		LogoDarkAssetID:                     org.LogoDarkAssetID,
		FaviconAssetID:                      org.FaviconAssetID,
		ThumbnailAssetID:                    org.ThumbnailAssetID,
		CustomDomain:                        org.CustomDomain,
		DefaultProjectRoleID:                org.DefaultProjectRoleID,
		DefaultProvisioner:                  req.DefaultProvisioner,
		DisableProjectDomainAccess:          nil,
		QuotaProjects:                       org.QuotaProjects,
		QuotaDeployments:                    org.QuotaDeployments,
		QuotaSlotsTotal:                     org.QuotaSlotsTotal,
		QuotaSlotsPerDeployment:             org.QuotaSlotsPerDeployment,
		QuotaOutstandingInvites:             org.QuotaOutstandingInvites,
		QuotaStorageLimitBytesPerDeployment: org.QuotaStorageLimitBytesPerDeployment,
		QuotaSeats:                          org.QuotaSeats,
		BillingCustomerID:                   org.BillingCustomerID,
		PaymentCustomerID:                   org.PaymentCustomerID,
		BillingEmail:                        org.BillingEmail,
		BillingPlanName:                     org.BillingPlanName,
		BillingPlanDisplayName:              org.BillingPlanDisplayName,
		CreatedByUserID:                     org.CreatedByUserID,
	})
	if err != nil {
		return nil, err
	}

	return &adminv1.SudoUpdateOrganizationDefaultProvisionerResponse{
		Organization: s.organizationToDTO(org, true),
	}, nil
}

// validateRuntimeProvisioner checks that the named provisioner is present in the provisioner set
// and is able to provision runtimes. An empty name is valid and means the provisioner is not
// pinned at this level, i.e. that provisioning should fall back to the next level of defaulting.
func (s *Server) validateRuntimeProvisioner(name string) error {
	if name == "" {
		return nil
	}

	p, ok := s.admin.ProvisionerSet[name]
	if !ok {
		return status.Errorf(codes.InvalidArgument, "provisioner %q is not configured", name)
	}

	if !p.Supports(provisioner.ResourceTypeRuntime) {
		return status.Errorf(codes.InvalidArgument, "provisioner %q does not support runtimes", name)
	}

	return nil
}

func (s *Server) organizationToDTO(o *database.Organization, privileged bool) *adminv1.Organization {
	var logoURL string
	if o.LogoAssetID != nil {
		logoURL = s.admin.URLs.WithCustomDomain(o.CustomDomain).Asset(*o.LogoAssetID)
	}

	var logoDarkURL string
	if o.LogoDarkAssetID != nil {
		logoDarkURL = s.admin.URLs.WithCustomDomain(o.CustomDomain).Asset(*o.LogoDarkAssetID)
	}

	var faviconURL string
	if o.FaviconAssetID != nil {
		faviconURL = s.admin.URLs.WithCustomDomain(o.CustomDomain).Asset(*o.FaviconAssetID)
	}

	var thumbnailURL string
	if o.ThumbnailAssetID != nil {
		thumbnailURL = s.admin.URLs.WithCustomDomain(o.CustomDomain).Asset(*o.ThumbnailAssetID)
	}

	var defaultProjectRoleID string
	if o.DefaultProjectRoleID != nil {
		defaultProjectRoleID = *o.DefaultProjectRoleID
	}

	res := &adminv1.Organization{
		Id:                         o.ID,
		Name:                       o.Name,
		DisplayName:                o.DisplayName,
		Description:                o.Description,
		LogoUrl:                    logoURL,
		LogoDarkUrl:                logoDarkURL,
		FaviconUrl:                 faviconURL,
		ThumbnailUrl:               thumbnailURL,
		CustomDomain:               o.CustomDomain,
		DefaultProjectRoleId:       defaultProjectRoleID,
		DisableProjectDomainAccess: o.DisableProjectDomainAccess,
		Quotas: &adminv1.OrganizationQuotas{
			Projects:                       int32(o.QuotaProjects),
			Deployments:                    int32(o.QuotaDeployments),
			SlotsTotal:                     int32(o.QuotaSlotsTotal),
			SlotsPerDeployment:             int32(o.QuotaSlotsPerDeployment),
			OutstandingInvites:             int32(o.QuotaOutstandingInvites),
			StorageLimitBytesPerDeployment: o.QuotaStorageLimitBytesPerDeployment,
			Seats:                          int32(o.QuotaSeats),
		},
		CreatedOn: timestamppb.New(o.CreatedOn),
		UpdatedOn: timestamppb.New(o.UpdatedOn),
	}

	if privileged {
		res.DefaultProvisioner = o.DefaultProvisioner
		res.BillingCustomerId = o.BillingCustomerID
		res.PaymentCustomerId = o.PaymentCustomerID
		res.BillingEmail = o.BillingEmail
		res.BillingPlanName = o.BillingPlanName
		res.BillingPlanDisplayName = o.BillingPlanDisplayName
	}

	return res
}

func valOrEmptyString(v *int) string {
	if v != nil {
		return strconv.Itoa(*v)
	}
	return ""
}

func val64OrEmptyString(v *int64) string {
	if v != nil {
		return strconv.FormatInt(*v, 10)
	}
	return ""
}

func whitelistedDomainToPB(a *database.OrganizationWhitelistedDomainWithJoinedRoleNames) *adminv1.WhitelistedDomain {
	return &adminv1.WhitelistedDomain{
		Domain: a.Domain,
		Role:   a.RoleName,
	}
}
