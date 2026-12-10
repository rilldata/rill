package server

import (
	"context"
	"fmt"
	"path"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/server/auth"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/fileutil"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
	"gopkg.in/yaml.v3"
)

// GetEmbedUser returns the external user ID of an embed user.
// It is only available to users who can manage reports, since it shows who created reports from an embed.
func (s *Server) GetEmbedUser(ctx context.Context, req *adminv1.GetEmbedUserRequest) (*adminv1.GetEmbedUserResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.id", req.Id),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	permissions := claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID)
	if !permissions.ManageReports {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read embed users")
	}

	embedUser, err := s.admin.DB.FindEmbedUser(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if embedUser.ProjectID != proj.ID {
		return nil, status.Error(codes.NotFound, "embed user not found")
	}

	return &adminv1.GetEmbedUserResponse{
		ExternalUserId: embedUser.ExternalUserID,
	}, nil
}

func (s *Server) ListEmbedUsers(ctx context.Context, req *adminv1.ListEmbedUsersRequest) (*adminv1.ListEmbedUsersResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
	)

	token, err := unmarshalPageToken(req.PageToken)
	if err != nil {
		return nil, err
	}
	pageSize := validPageSize(req.PageSize)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID).ManageProject {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to manage embed users")
	}

	users, err := s.admin.DB.FindEmbedUsers(ctx, proj.ID, req.SearchPattern, token.Val, pageSize)
	if err != nil {
		return nil, err
	}

	nextPageToken := ""
	if len(users) >= pageSize {
		nextPageToken = marshalPageToken(users[len(users)-1].ExternalUserID)
	}

	pbs := make([]*adminv1.EmbedUser, len(users))
	for i, u := range users {
		pbs[i], err = embedUserToPB(u)
		if err != nil {
			return nil, err
		}
	}

	return &adminv1.ListEmbedUsersResponse{
		Users:         pbs,
		NextPageToken: nextPageToken,
	}, nil
}

func (s *Server) ListEmbedUserResources(ctx context.Context, req *adminv1.ListEmbedUserResourcesRequest) (*adminv1.ListEmbedUserResourcesResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.id", req.Id),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID).ManageProject {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to manage embed users")
	}

	embedUser, err := s.admin.DB.FindEmbedUser(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if embedUser.ProjectID != proj.ID {
		return nil, status.Error(codes.NotFound, "embed user not found")
	}

	files, err := s.admin.DB.FindVirtualFilesByEmbedOwner(ctx, proj.ID, "prod", embedUser.ID)
	if err != nil {
		return nil, err
	}
	resources := make([]*adminv1.EmbedUserResource, 0, len(files))
	for _, f := range files {
		var kind string
		switch path.Dir(f.Path) {
		case "reports":
			kind = runtime.ResourceKindReport
		case "alerts":
			kind = runtime.ResourceKindAlert
		case "personal":
			kind = runtime.ResourceKindCanvas
		default:
			continue
		}

		// Reports and alerts may still use the deprecated title instead of display_name.
		var doc struct {
			DisplayName string `yaml:"display_name"`
			Title       string `yaml:"title"`
		}
		_ = yaml.Unmarshal(f.Data, &doc) // The display name is cosmetic, so a malformed file shouldn't fail the request.
		displayName := doc.DisplayName
		if displayName == "" {
			displayName = doc.Title
		}

		resources = append(resources, &adminv1.EmbedUserResource{
			Kind:        kind,
			Name:        fileutil.Stem(f.Path),
			DisplayName: displayName,
			UpdatedOn:   timestamppb.New(f.UpdatedOn),
		})
	}

	bookmarks, err := s.admin.DB.FindBookmarksByEmbedOwner(ctx, proj.ID, "", "", embedUser.ID)
	if err != nil {
		return nil, err
	}
	bookmarkPBs := make([]*adminv1.Bookmark, len(bookmarks))
	for i, b := range bookmarks {
		bookmarkPBs[i] = bookmarkToPB(b, false)
	}

	return &adminv1.ListEmbedUserResourcesResponse{
		Resources: resources,
		Bookmarks: bookmarkPBs,
	}, nil
}

// DeleteEmbedUser marks an embed user as deleting and enqueues a job that deletes their resources and the user.
// Calling it again for a user that is being deleted re-enqueues the job, so it can recover from a failed enqueue.
func (s *Server) DeleteEmbedUser(ctx context.Context, req *adminv1.DeleteEmbedUserRequest) (*adminv1.DeleteEmbedUserResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.id", req.Id),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	if !claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID).ManageProject {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to manage embed users")
	}

	embedUser, err := s.admin.DB.FindEmbedUserIncludingDeleted(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if embedUser.ProjectID != proj.ID {
		return nil, status.Error(codes.NotFound, "embed user not found")
	}

	deletedOn, err := s.admin.DB.UpdateEmbedUserDeleted(ctx, embedUser.ID)
	if err != nil {
		return nil, err
	}

	_, err = s.admin.Jobs.DeleteEmbedUser(ctx, embedUser.ID, deletedOn)
	if err != nil {
		return nil, fmt.Errorf("failed to enqueue embed user deletion: %w", err)
	}

	return &adminv1.DeleteEmbedUserResponse{}, nil
}

func embedUserToPB(u *database.EmbedUserWithCounts) (*adminv1.EmbedUser, error) {
	var email string
	if u.Email != nil {
		email = *u.Email
	}

	var attrs *structpb.Struct
	if u.Attributes != nil {
		var err error
		attrs, err = structpb.NewStruct(u.Attributes)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "failed to convert embed user attributes: %s", err.Error())
		}
	}

	return &adminv1.EmbedUser{
		Id:             u.ID,
		ExternalUserId: u.ExternalUserID,
		Email:          email,
		Attributes:     attrs,
		ReportsCount:   uint32(u.ReportsCount),
		AlertsCount:    uint32(u.AlertsCount),
		CanvasesCount:  uint32(u.CanvasesCount),
		BookmarksCount: uint32(u.BookmarksCount),
		Deleting:       u.DeletedOn != nil,
		LastSeenOn:     timestamppb.New(u.LastSeenOn),
		CreatedOn:      timestamppb.New(u.CreatedOn),
	}, nil
}
