package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/server/auth"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"gopkg.in/yaml.v3"
)

// resolverResourceStatus is the resolver for project-owned alerts on resource reconcile errors.
const resolverResourceStatus = "resource_status"

// resourceStatusDefaultCron is the refresh schedule for resource status alerts that don't set one.
const resourceStatusDefaultCron = "*/5 * * * *"

func (s *Server) GetAlertMeta(ctx context.Context, req *adminv1.GetAlertMetaRequest) (*adminv1.GetAlertMetaResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.project_id", req.ProjectId),
		attribute.String("args.alert", req.Alert),
		attribute.Bool("args.query_for", req.GetQueryFor() != nil),
		attribute.StringSlice("args.email_recipients", req.EmailRecipients),
		attribute.String("args.owner_id", req.OwnerId),
	)

	proj, err := s.admin.DB.FindProject(ctx, req.ProjectId)
	if err != nil {
		return nil, err
	}

	permissions := auth.GetClaims(ctx).ProjectPermissions(ctx, proj.OrganizationID, proj.ID)
	if !permissions.ReadProdStatus {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read alert meta")
	}

	org, err := s.admin.DB.FindOrganization(ctx, proj.OrganizationID)
	if err != nil {
		return nil, err
	}

	// Alerts created from an embed run as the embed user, and are handled separately.
	// The lookup is skipped for other alerts (including all alerts defined in code), since only alerts created from an embed have the embed owner annotation.
	// The lookup still checks the virtual file, so the annotation alone doesn't make an alert run as an embed user.
	if req.Annotations["admin_embed_owner_id"] != "" {
		embedInfo, err := s.embedCreatedInfo(ctx, proj.ID, virtualFilePathForManagedAlert(req.Alert))
		if err != nil {
			return nil, err
		}
		if embedInfo != nil {
			return s.getEmbedAlertMeta(ctx, org, proj, req, embedInfo)
		}
	}

	var attr map[string]any
	if req.QueryFor != nil {
		switch forVal := req.QueryFor.(type) {
		case *adminv1.GetAlertMetaRequest_QueryForUserId:
			attr, _, _, err = s.getAttributesForUser(ctx, proj.OrganizationID, proj.ID, forVal.QueryForUserId, "")
			if err != nil {
				return nil, err
			}
		case *adminv1.GetAlertMetaRequest_QueryForUserEmail:
			attr, _, _, err = s.getAttributesForUser(ctx, proj.OrganizationID, proj.ID, "", forVal.QueryForUserEmail)
			if err != nil {
				return nil, err
			}
		default:
			return nil, status.Error(codes.InvalidArgument, "invalid 'for' type")
		}
	}

	var attrPB *structpb.Struct
	if attr != nil {
		attrPB, err = structpb.NewStruct(attr)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	// Handle email recipients - create magic tokens for all recipients
	recipientURLs := make(map[string]*adminv1.GetAlertMetaResponse_URLs)

	var recipients []string
	recipients = append(recipients, req.EmailRecipients...)
	if req.AnonRecipients {
		// add empty email for slack and other notifiers token
		recipients = append(recipients, "")
	}

	if len(recipients) > 0 {
		// Get owner email for comparison
		var ownerEmail string
		if req.OwnerId != "" {
			owner, err := s.admin.DB.FindUser(ctx, req.OwnerId)
			if err == nil {
				ownerEmail = owner.Email
			}
		}

		// Create magic tokens for all recipients
		emailTokens, err := s.createMagicTokensAlert(ctx, proj.ID, req.Alert, req.OwnerId, recipients, attr)
		if err != nil {
			return nil, fmt.Errorf("failed to issue magic auth tokens: %w", err)
		}

		for email, token := range emailTokens {
			// For the owner and anonymous recipients (e.g. slack), provide OpenUrl with token and plain EditUrl
			if email == "" || email == ownerEmail {
				recipientURLs[email] = &adminv1.GetAlertMetaResponse_URLs{
					OpenUrl: s.admin.URLs.WithCustomDomain(org.CustomDomain).AlertOpen(org.Name, proj.Name, req.Alert, token),
					EditUrl: s.admin.URLs.WithCustomDomain(org.CustomDomain).AlertEdit(org.Name, proj.Name, req.Alert),
				}
				continue
			}
			// For email recipients, provide open and unsubscribe links with token
			recipientURLs[email] = &adminv1.GetAlertMetaResponse_URLs{
				OpenUrl:        s.admin.URLs.WithCustomDomain(org.CustomDomain).AlertOpen(org.Name, proj.Name, req.Alert, token),
				UnsubscribeUrl: s.admin.URLs.WithCustomDomain(org.CustomDomain).AlertUnsubscribe(org.Name, proj.Name, req.Alert, token, email),
			}
		}
	}

	return &adminv1.GetAlertMetaResponse{
		RecipientUrls:      recipientURLs,
		QueryForAttributes: attrPB,
	}, nil
}

// getEmbedAlertMeta returns the alert metadata for an alert created from an embed.
// The alert runs as the identity of the embed user's latest iframe, and fails if the embed user is missing or inactive.
// Recipients only get an unsubscribe link, since they open the alert through the embedder's app (if at all).
// The URLs of the creator's saved email are marked, so the runtime only adds the open link to the embedder's app to them;
// they get no unsubscribe link, since the creator can't unsubscribe from their own alert (see UnsubscribeAlert).
func (s *Server) getEmbedAlertMeta(ctx context.Context, org *database.Organization, proj *database.Project, req *adminv1.GetAlertMetaRequest, info *embedOwnerInfo) (*adminv1.GetAlertMetaResponse, error) {
	identity, err := s.resolveEmbedOwnerIdentity(ctx, proj, info, "alert")
	if err != nil {
		return nil, err
	}

	// Recipients can be any address, so each of them except the creator gets an unsubscribe link.
	// Alerts created from an embed can't be sent to Slack (see yamlForManagedAlert), so anonymous recipients are ignored.
	tokens, err := s.createUnsubMagicTokens(ctx, proj.ID, runtime.ResourceKindAlert, req.Alert, "", info.ownerEmail, req.EmailRecipients)
	if err != nil {
		return nil, fmt.Errorf("failed to issue magic auth tokens: %w", err)
	}

	recipientURLs := make(map[string]*adminv1.GetAlertMetaResponse_URLs, len(req.EmailRecipients))
	for _, recipient := range req.EmailRecipients {
		urls := &adminv1.GetAlertMetaResponse_URLs{
			// Only the creator gets an open link, since it only works with their external user ID (see GetIFrame).
			EmbedOwner: info.isOwnerEmail(recipient),
		}
		if tkn, ok := tokens[recipient]; ok {
			urls.UnsubscribeUrl = s.admin.URLs.WithCustomDomain(org.CustomDomain).AlertUnsubscribe(org.Name, proj.Name, req.Alert, tkn, recipient)
		}
		recipientURLs[recipient] = urls
	}

	return &adminv1.GetAlertMetaResponse{
		RecipientUrls:      recipientURLs,
		QueryForAttributes: identity.attributes,
		QueryForUserId:     identity.userID,
		RestrictResources:  identity.restrictResources,
		Resources:          identity.resources,
	}, nil
}

func (s *Server) CreateAlert(ctx context.Context, req *adminv1.CreateAlertRequest) (*adminv1.CreateAlertResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	permissions := claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID)
	if req.Options.Resolver == resolverResourceStatus {
		if !permissions.ManageProject {
			return nil, status.Error(codes.PermissionDenied, "does not have permission to manage resource status alerts")
		}
	} else if !permissions.CreateAlerts {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read project repo")
	}

	ownerID := ""
	embedOwnerID := ""
	embedOwnerEmail := ""
	var embedResources []database.ResourceName
	switch claims.OwnerType() {
	case auth.OwnerTypeUser:
		ownerID = claims.OwnerID()
	case auth.OwnerTypeEmbed:
		mdl, ok := claims.AuthTokenModel().(*admin.EmbedToken)
		if !ok {
			return nil, status.Error(codes.PermissionDenied, "invalid embed token")
		}
		embedOwnerID = mdl.EmbedUserID
		embedOwnerEmail, err = s.embedOwnerEmail(ctx, embedOwnerID, req.Options.EmbedOwnerEmail)
		if err != nil {
			return nil, err
		}
		// Unlike reports, the alert's target dashboard isn't checked against the embed's resources, since the embedder controls which dashboards it embeds.
		// The alert's data is still limited to the embed's resources when it runs.
		embedResources, err = embedAlertResources(mdl.Resources)
		if err != nil {
			return nil, err
		}
	default:
		return nil, status.Error(codes.PermissionDenied, "only users can create alerts")
	}

	err = s.validateAlertOptions(ctx, proj, req.Options)
	if err != nil {
		return nil, err
	}

	name, err := s.createManagedAlert(ctx, proj, req.Options, ownerID, embedOwnerID, embedOwnerEmail, embedResources)
	if err != nil {
		return nil, err
	}

	return &adminv1.CreateAlertResponse{
		Name: name,
	}, nil
}

// CreateAlertForUser creates an alert owned by a user, like CreateAlert does for the calling user.
func (s *Server) CreateAlertForUser(ctx context.Context, req *adminv1.CreateAlertForUserRequest) (*adminv1.CreateAlertForUserResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.project_id", req.ProjectId),
		attribute.String("args.user_id", req.UserId),
	)

	proj, err := s.admin.DB.FindProject(ctx, req.ProjectId)
	if err != nil {
		return nil, err
	}

	user, permissions, err := s.userForPrimaryDeployment(ctx, proj, req.UserId)
	if err != nil {
		return nil, err
	}
	if !permissions.CreateAlerts {
		return nil, status.Error(codes.PermissionDenied, "user does not have permission to create alerts")
	}
	if req.Options.Resolver == resolverResourceStatus {
		return nil, status.Error(codes.InvalidArgument, "resource status alerts can't be created for a user")
	}

	req.Options.EmailRecipients, err = s.recipientsForUser(ctx, proj, user, req.Options.EmailRecipients, req.Options.SlackUsers, req.Options.SlackChannels, req.Options.SlackWebhooks)
	if err != nil {
		return nil, err
	}

	name, err := s.createManagedAlert(ctx, proj, req.Options, user.ID, "", "", nil)
	if err != nil {
		return nil, err
	}

	return &adminv1.CreateAlertForUserResponse{Name: name}, nil
}

// createManagedAlert adds a virtual file for an alert created from the UI or by the AI, and waits for the alert to be added to the runtime catalog.
// It returns the alert's name.
func (s *Server) createManagedAlert(ctx context.Context, proj *database.Project, opts *adminv1.AlertOptions, ownerID, embedOwnerID, embedOwnerEmail string, embedResources []database.ResourceName) (string, error) {
	if proj.PrimaryDeploymentID == nil {
		return "", status.Error(codes.FailedPrecondition, "project does not have a production deployment")
	}

	depl, err := s.admin.DB.FindDeployment(ctx, *proj.PrimaryDeploymentID)
	if err != nil {
		return "", err
	}

	name, err := s.generateVirtualFileName(ctx, opts.DisplayName, func(ctx context.Context, name string) error {
		_, err := s.admin.LookupAlert(ctx, depl, name)
		return err
	})
	if err != nil {
		return "", err
	}

	data, err := s.yamlForManagedAlert(opts, ownerID, embedOwnerID, embedOwnerEmail, embedResources)
	if err != nil {
		return "", status.Errorf(codes.InvalidArgument, "failed to generate alert YAML: %s", err.Error())
	}

	var embedOwnerIDPtr *string
	if embedOwnerID != "" {
		embedOwnerIDPtr = &embedOwnerID
	}
	err = s.admin.DB.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{
		ProjectID:    proj.ID,
		Environment:  "prod",
		Path:         virtualFilePathForManagedAlert(name),
		Data:         data,
		OwnerID:      nil,
		EmbedOwnerID: embedOwnerIDPtr,
	})
	if err != nil {
		return "", fmt.Errorf("failed to insert virtual file: %w", err)
	}

	err = s.admin.TriggerParserAndAwaitResource(ctx, depl, name, runtime.ResourceKindAlert, virtualFilePathForManagedAlert(name))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "", status.Error(codes.DeadlineExceeded, "timed out waiting for alert to be created")
		}
		return "", fmt.Errorf("failed to reconcile alert: %w", err)
	}

	return name, nil
}

func (s *Server) EditAlert(ctx context.Context, req *adminv1.EditAlertRequest) (*adminv1.EditAlertResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.name", req.Name),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	permissions := claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID)
	if !permissions.ReadProd {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read project repo")
	}

	if proj.PrimaryDeploymentID == nil {
		return nil, status.Error(codes.FailedPrecondition, "project does not have a production deployment")
	}

	depl, err := s.admin.DB.FindDeployment(ctx, *proj.PrimaryDeploymentID)
	if err != nil {
		return nil, err
	}

	specAnnotations, err := s.managedAnnotations(ctx, proj, depl, runtime.ResourceKindAlert, req.Name)
	if err != nil {
		return nil, fmt.Errorf("could not get alert: %w", err)
	}
	annotations := parseAlertAnnotations(specAnnotations)

	// Only alerts created from an embed have the embed owner annotation, so the lookup is skipped for other alerts.
	var embedInfo *embedOwnerInfo
	if annotations.AdminEmbedOwnerID != "" {
		embedInfo, err = s.embedCreatedInfo(ctx, proj.ID, virtualFilePathForManagedAlert(req.Name))
		if err != nil {
			return nil, err
		}
	}
	err = checkCanManageManagedAlert(claims, permissions, annotations, embedInfo)
	if err != nil {
		return nil, err
	}

	if annotations.AdminSystem != (req.Options.Resolver == resolverResourceStatus) {
		return nil, status.Error(codes.InvalidArgument, "can't change the resolver of an existing alert")
	}

	err = s.validateAlertOptions(ctx, proj, req.Options)
	if err != nil {
		return nil, err
	}

	embedOwnerID, embedOwnerEmail, err := s.embedOwnerForEdit(ctx, claims, embedInfo, req.Options.EmbedOwnerEmail, "alert")
	if err != nil {
		return nil, err
	}
	embedResources, err := narrowEmbedResources(claims, annotations.AdminEmbedResources, "alert")
	if err != nil {
		return nil, err
	}
	embedResources, err = embedAlertResources(embedResources)
	if err != nil {
		return nil, err
	}

	data, err := s.yamlForManagedAlert(req.Options, annotations.AdminOwnerUserID, embedOwnerID, embedOwnerEmail, embedResources)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "failed to generate alert YAML: %s", err.Error())
	}

	var embedOwnerIDPtr *string
	if embedOwnerID != "" {
		embedOwnerIDPtr = &embedOwnerID
	}
	err = s.admin.DB.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{
		ProjectID:    proj.ID,
		Environment:  "prod",
		Path:         virtualFilePathForManagedAlert(req.Name),
		Data:         data,
		OwnerID:      nil,
		EmbedOwnerID: embedOwnerIDPtr,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to update virtual file: %w", err)
	}

	err = s.admin.TriggerParserAndAwaitResource(ctx, depl, req.Name, runtime.ResourceKindAlert, virtualFilePathForManagedAlert(req.Name))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, status.Error(codes.DeadlineExceeded, "timed out waiting for alert to be updated")
		}
		return nil, fmt.Errorf("failed to reconcile alert: %w", err)
	}

	return &adminv1.EditAlertResponse{}, nil
}

func (s *Server) UnsubscribeAlert(ctx context.Context, req *adminv1.UnsubscribeAlertRequest) (*adminv1.UnsubscribeAlertResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.name", req.Name),
	)
	if req.Email != "" {
		observability.AddRequestAttributes(ctx, attribute.String("args.email", req.Email))
	}

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	permissions := claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID)
	if !permissions.ReadProd {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read project repo")
	}

	if proj.PrimaryDeploymentID == nil {
		return nil, status.Error(codes.FailedPrecondition, "project does not have a production deployment")
	}

	depl, err := s.admin.DB.FindDeployment(ctx, *proj.PrimaryDeploymentID)
	if err != nil {
		return nil, err
	}

	spec, err := s.admin.LookupAlert(ctx, depl, req.Name)
	if err != nil {
		return nil, fmt.Errorf("could not get alert: %w", err)
	}
	annotations := parseAlertAnnotations(spec.Annotations)

	if !annotations.AdminManaged {
		return nil, status.Error(codes.FailedPrecondition, "can't edit alert because it was not created from the UI")
	}

	if claims.OwnerType() != auth.OwnerTypeUser && claims.OwnerType() != auth.OwnerTypeMagicAuthToken {
		return nil, status.Error(codes.PermissionDenied, "only users can unsubscribe from alerts")
	}

	var userEmail string
	if claims.OwnerType() == auth.OwnerTypeUser {
		user, err := s.admin.DB.FindUser(ctx, claims.OwnerID())
		if err != nil {
			return nil, err
		}
		userEmail = user.Email
	}

	var slackEmail string
	if claims.OwnerType() == auth.OwnerTypeMagicAuthToken {
		alertTkn, err := s.admin.DB.FindNotificationTokenForMagicAuthToken(ctx, claims.OwnerID())
		if err != nil {
			return nil, fmt.Errorf("failed to find notification token: %w", err)
		}

		if alertTkn.ResourceKind != runtime.ResourceKindAlert || alertTkn.ResourceName != req.Name {
			return nil, status.Error(codes.PermissionDenied, "token is not valid for this alert")
		}

		if alertTkn.RecipientEmail == "" {
			if req.Email != "" {
				return nil, status.Error(codes.InvalidArgument, "anon token cannot be used for unsubscribing email recipients")
			}
			if req.SlackUser == "" {
				return nil, status.Error(codes.InvalidArgument, "no slack user provided for unsubscribing")
			}
			slackEmail = req.SlackUser
		} else {
			userEmail = alertTkn.RecipientEmail
			if req.Email != "" && !strings.EqualFold(userEmail, req.Email) {
				return nil, status.Error(codes.InvalidArgument, "email does not match token")
			}
		}
	}

	file, err := s.admin.DB.FindVirtualFile(ctx, proj.ID, "prod", virtualFilePathForManagedAlert(req.Name))
	if err != nil {
		return nil, err
	}

	// Unmarshal file data to alertYAML
	var alert alertYAML
	err = yaml.Unmarshal(file.Data, &alert)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to unmarshal alert YAML: %s", err.Error())
	}

	// The creator of an alert created from an embed always gets it, since only their email has the open link to the embedder's app.
	// They stop it by deleting the alert instead.
	if userEmail != "" && strings.EqualFold(userEmail, alert.Annotations.AdminEmbedOwnerEmail) {
		return nil, status.Error(codes.FailedPrecondition, "the creator of an alert can't unsubscribe from it")
	}

	found := false
	// Exclude email recipient
	for idx, recipient := range alert.Notify.Email.Recipients {
		if strings.EqualFold(userEmail, recipient) {
			alert.Notify.Email.Recipients = slices.Delete(alert.Notify.Email.Recipients, idx, idx+1)
			found = true
			break
		}
	}

	// Exclude slack user
	for idx, email := range alert.Notify.Slack.Users {
		if strings.EqualFold(slackEmail, email) {
			alert.Notify.Slack.Users = slices.Delete(alert.Notify.Slack.Users, idx, idx+1)
			found = true
			break
		}
	}

	if !found {
		return nil, status.Error(codes.FailedPrecondition, "user is not subscribed to alert")
	}

	// Without recipients left, the alert is deleted.
	deleted := len(alert.Notify.Email.Recipients) == 0 && len(alert.Notify.Slack.Users) == 0 && len(alert.Notify.Slack.Channels) == 0 && len(alert.Notify.Slack.Webhooks) == 0
	if deleted {
		err = s.admin.DB.UpdateVirtualFileDeleted(ctx, proj.ID, "prod", virtualFilePathForManagedAlert(req.Name))
		if err != nil {
			return nil, fmt.Errorf("failed to update virtual file: %w", err)
		}
	} else {
		data, err := yaml.Marshal(alert)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "failed to generate alert YAML: %s", err.Error())
		}

		err = s.admin.DB.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{
			ProjectID:    proj.ID,
			Environment:  "prod",
			Path:         virtualFilePathForManagedAlert(req.Name),
			Data:         data,
			OwnerID:      nil,
			EmbedOwnerID: file.EmbedOwnerID, // Preserve the embed owner of alerts created from an embed
		})
		if err != nil {
			return nil, fmt.Errorf("failed to update virtual file: %w", err)
		}
	}

	if deleted {
		err = s.admin.TriggerParserAndAwaitResourceDeleted(ctx, depl, req.Name, runtime.ResourceKindAlert)
	} else {
		err = s.admin.TriggerParserAndAwaitResource(ctx, depl, req.Name, runtime.ResourceKindAlert, virtualFilePathForManagedAlert(req.Name))
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, status.Error(codes.DeadlineExceeded, "timed out waiting for alert to be updated")
		}
		return nil, fmt.Errorf("failed to reconcile alert: %w", err)
	}

	return &adminv1.UnsubscribeAlertResponse{}, nil
}

func (s *Server) DeleteAlert(ctx context.Context, req *adminv1.DeleteAlertRequest) (*adminv1.DeleteAlertResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.name", req.Name),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	permissions := claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID)
	if !permissions.ReadProd {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read project repo")
	}

	if proj.PrimaryDeploymentID == nil {
		return nil, status.Error(codes.FailedPrecondition, "project does not have a production deployment")
	}

	depl, err := s.admin.DB.FindDeployment(ctx, *proj.PrimaryDeploymentID)
	if err != nil {
		return nil, err
	}

	specAnnotations, err := s.managedAnnotations(ctx, proj, depl, runtime.ResourceKindAlert, req.Name)
	if err != nil {
		return nil, fmt.Errorf("could not get alert: %w", err)
	}
	annotations := parseAlertAnnotations(specAnnotations)

	// Only alerts created from an embed have the embed owner annotation, so the lookup is skipped for other alerts.
	var embedInfo *embedOwnerInfo
	if annotations.AdminEmbedOwnerID != "" {
		embedInfo, err = s.embedCreatedInfo(ctx, proj.ID, virtualFilePathForManagedAlert(req.Name))
		if err != nil {
			return nil, err
		}
	}
	err = checkCanManageManagedAlert(claims, permissions, annotations, embedInfo)
	if err != nil {
		return nil, err
	}

	err = s.deleteManagedAlert(ctx, proj, depl, req.Name)
	if err != nil {
		return nil, err
	}

	return &adminv1.DeleteAlertResponse{}, nil
}

// DeleteAlertForUser deletes an alert owned by a user, like DeleteAlert does for the calling user.
// Unlike DeleteAlert, it only deletes the user's own alerts, even if the user can manage other users' alerts.
func (s *Server) DeleteAlertForUser(ctx context.Context, req *adminv1.DeleteAlertForUserRequest) (*adminv1.DeleteAlertForUserResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.project_id", req.ProjectId),
		attribute.String("args.user_id", req.UserId),
		attribute.String("args.name", req.Name),
	)

	proj, err := s.admin.DB.FindProject(ctx, req.ProjectId)
	if err != nil {
		return nil, err
	}

	user, _, err := s.userForPrimaryDeployment(ctx, proj, req.UserId)
	if err != nil {
		return nil, err
	}

	depl, err := s.admin.DB.FindDeployment(ctx, *proj.PrimaryDeploymentID)
	if err != nil {
		return nil, err
	}

	specAnnotations, err := s.managedAnnotations(ctx, proj, depl, runtime.ResourceKindAlert, req.Name)
	if err != nil {
		return nil, fmt.Errorf("could not get alert: %w", err)
	}
	annotations := parseAlertAnnotations(specAnnotations)
	if !annotations.AdminManaged || annotations.AdminOwnerUserID != user.ID {
		return nil, status.Error(codes.PermissionDenied, "can only delete alerts the user owns")
	}

	err = s.deleteManagedAlert(ctx, proj, depl, req.Name)
	if err != nil {
		return nil, err
	}

	return &adminv1.DeleteAlertForUserResponse{}, nil
}

// deleteManagedAlert deletes the virtual file of an alert created from the UI or by the AI, and waits for the alert to be removed from the runtime catalog.
func (s *Server) deleteManagedAlert(ctx context.Context, proj *database.Project, depl *database.Deployment, name string) error {
	err := s.admin.DB.UpdateVirtualFileDeleted(ctx, proj.ID, "prod", virtualFilePathForManagedAlert(name))
	if err != nil {
		return fmt.Errorf("failed to delete virtual file: %w", err)
	}

	err = s.admin.TriggerParserAndAwaitResourceDeleted(ctx, depl, name, runtime.ResourceKindAlert)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return status.Error(codes.DeadlineExceeded, "timed out waiting for alert to be deleted")
		}
		return fmt.Errorf("failed to reconcile alert: %w", err)
	}
	return nil
}

func (s *Server) GenerateAlertYAML(ctx context.Context, req *adminv1.GenerateAlertYAMLRequest) (*adminv1.GenerateAlertYAMLResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
	)

	data, err := s.yamlForCommittedAlert(req.Options)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "failed to generate alert YAML: %s", err.Error())
	}

	return &adminv1.GenerateAlertYAMLResponse{
		Yaml: string(data),
	}, nil
}

func (s *Server) GetAlertYAML(ctx context.Context, req *adminv1.GetAlertYAMLRequest) (*adminv1.GetAlertYAMLResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.name", req.Name),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	permissions := claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID)
	if !permissions.ReadProd {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read project repo")
	}

	if proj.PrimaryDeploymentID == nil {
		return nil, status.Error(codes.FailedPrecondition, "project does not have a production deployment")
	}

	vf, err := s.admin.DB.FindVirtualFile(ctx, proj.ID, "prod", virtualFilePathForManagedAlert(req.Name))
	if err != nil {
		return nil, err
	}
	if vf == nil {
		return nil, status.Error(codes.NotFound, fmt.Sprintf("failed to find file for alert %s", req.Name))
	}

	return &adminv1.GetAlertYAMLResponse{
		Yaml: string(vf.Data),
	}, nil
}

// validateAlertOptions validates alert options received from a client.
// Other resolvers than resource_status are checked by managedResolverProperties.
func (s *Server) validateAlertOptions(ctx context.Context, proj *database.Project, opts *adminv1.AlertOptions) error {
	if opts.Resolver != resolverResourceStatus {
		return nil
	}

	// Errors may contain sensitive details (e.g. SQL, paths, hosts), so only project admins can receive them by email.
	for _, email := range opts.EmailRecipients {
		user, err := s.admin.DB.FindUserByEmail(ctx, email)
		if err != nil {
			if errors.Is(err, database.ErrNotFound) {
				return status.Errorf(codes.InvalidArgument, "email recipient %q is not a project admin", email)
			}
			return err
		}
		orgPerms, err := s.admin.OrganizationPermissionsForUser(ctx, proj.OrganizationID, user.ID)
		if err != nil {
			return err
		}
		projPerms, err := s.admin.ProjectPermissionsForUser(ctx, proj.ID, user.ID, orgPerms)
		if err != nil {
			return err
		}
		if !projPerms.ManageProject {
			return status.Errorf(codes.InvalidArgument, "email recipient %q is not a project admin", email)
		}
	}

	return nil
}

// embedAlertResources returns the resources to limit an alert created from an embed to (see embedDashboardResources).
// An empty list of resources means the embed is not limited, in which case it returns an empty list as well.
// If the embed is limited but none of its resources are dashboards, it fails,
// since an empty list would otherwise leave the alert unlimited.
func embedAlertResources(resources []database.ResourceName) ([]database.ResourceName, error) {
	if len(resources) == 0 {
		return nil, nil
	}
	res := embedDashboardResources(resources)
	if len(res) == 0 {
		return nil, status.Error(codes.PermissionDenied, "alerts aren't supported for embeds that aren't limited to any dashboards")
	}
	return res, nil
}

// yamlForManagedAlert generates the YAML for an alert created from the UI.
// For alerts created from an embed, embedOwnerID is the ID of the embed user who created it,
// embedOwnerEmail is their saved email (optional; it's always added to the recipients, since the creator can't unsubscribe),
// and embedResources optionally limits the alert's data to the resources the embed was limited to.
func (s *Server) yamlForManagedAlert(opts *adminv1.AlertOptions, ownerUserID, embedOwnerID, embedOwnerEmail string, embedResources []database.ResourceName) ([]byte, error) {
	res := alertYAML{}
	res.Type = "alert"
	res.DisplayName = opts.DisplayName
	if opts.RefreshCron != "" {
		res.Refresh.Cron = opts.RefreshCron
		res.Refresh.TimeZone = opts.RefreshTimeZone
	}
	res.Intervals.Duration = opts.IntervalDuration
	if opts.Resolver == resolverResourceStatus {
		res.Data = map[string]any{opts.Resolver: opts.ResolverProperties.AsMap()}
	} else if opts.Resolver != "" {
		props, err := managedResolverProperties(opts.Resolver, opts.ResolverProperties)
		if err != nil {
			return nil, err
		}
		res.Data = map[string]any{opts.Resolver: props}
	}
	if opts.Resolver == resolverResourceStatus {
		// Resource status alerts are owned by the project and only run on their refresh schedule.
		// They must not ref the watched resources since errors in refs fail the alert's execution instead of triggering it.
		if res.Refresh.Cron == "" {
			res.Refresh.Cron = resourceStatusDefaultCron
		}
		res.OnRecover = true
		res.Annotations.AdminSystem = true
	} else {
		// Trigger the alert when the metrics view refreshes.
		res.Refs = []string{fmt.Sprintf("MetricsView/%s", opts.MetricsViewName)}
		res.Watermark = "inherit"
		res.Query = &alertQueryYAML{Name: opts.QueryName, ArgsJSON: opts.QueryArgsJson}
	}
	err := setAlertExportYAML(&res, opts)
	if err != nil {
		return nil, err
	}
	// Notification options
	// An AI alert's check fails when the analysis can't determine whether its condition holds, so its owner hears about errors.
	res.OnError = opts.Resolver == "ai"
	res.Renotify = opts.Renotify
	res.RenotifyAfter = opts.RenotifyAfterSeconds
	res.Notify.Template = opts.NotificationTemplate
	res.Notify.Message = opts.NotificationMessage
	res.Notify.RowsLimit = opts.NotifyRowsLimit
	res.Notify.Email.Recipients = opts.EmailRecipients
	res.Notify.Slack.Channels = opts.SlackChannels
	res.Notify.Slack.Users = opts.SlackUsers
	res.Notify.Slack.Webhooks = opts.SlackWebhooks

	// Rill users are identified by the owner's user ID, which the alert runs for (to avoid exposing data through alert creation).
	// Embed users are identified by the embed owner annotation; the admin service resolves it to the identity of the embed user's latest iframe when the alert runs.
	if embedOwnerID != "" {
		// Alerts created from an embed are only delivered by email.
		if len(opts.SlackChannels) > 0 || len(opts.SlackUsers) > 0 || len(opts.SlackWebhooks) > 0 {
			return nil, fmt.Errorf("alerts created from an embed can't be sent to Slack")
		}
		// Embed users can only run metrics queries, which are subject to the same security policies as the embedded dashboard.
		// Other resolvers, such as "sql", could access data that the embed doesn't expose.
		if opts.Resolver != "" || opts.QueryName == "" {
			return nil, fmt.Errorf("alerts created from an embed must use a query, not a data resolver")
		}
		res.Annotations.AdminEmbedOwnerID = embedOwnerID
		// The creator's email gets the open link to the embedder's app, so it's always one of the recipients.
		if embedOwnerEmail != "" {
			res.Annotations.AdminEmbedOwnerEmail = embedOwnerEmail
			if !slices.ContainsFunc(res.Notify.Email.Recipients, func(r string) bool { return strings.EqualFold(r, embedOwnerEmail) }) {
				res.Notify.Email.Recipients = append(slices.Clone(res.Notify.Email.Recipients), embedOwnerEmail)
			}
		}
		if len(res.Notify.Email.Recipients) == 0 {
			return nil, fmt.Errorf("alerts created from an embed must have at least one email recipient")
		}
		if len(embedResources) > 0 {
			resourcesJSON, err := json.Marshal(embedResources)
			if err != nil {
				return nil, err
			}
			res.Annotations.AdminEmbedResources = string(resourcesJSON)
		}
	} else if opts.Resolver != resolverResourceStatus {
		res.For = &alertForYAML{UserID: ownerUserID}
		res.Query.For.UserID = ownerUserID
		res.Annotations.AdminOwnerUserID = ownerUserID
	}
	res.Annotations.AdminManaged = true
	res.Annotations.AdminNonce = time.Now().Format(time.RFC3339Nano)
	res.Annotations.WebOpenPath = opts.WebOpenPath
	res.Annotations.WebOpenState = opts.WebOpenState
	return yaml.Marshal(res)
}

func (s *Server) yamlForCommittedAlert(opts *adminv1.AlertOptions) ([]byte, error) {
	// Format args as pretty YAML
	var args map[string]interface{}
	if opts.QueryArgsJson != "" {
		err := json.Unmarshal([]byte(opts.QueryArgsJson), &args)
		if err != nil {
			return nil, fmt.Errorf("failed to parse queryArgsJSON: %w", err)
		}
	}

	res := alertYAML{}
	res.Type = "alert"
	res.DisplayName = opts.DisplayName
	if opts.RefreshCron != "" {
		res.Refresh.Cron = opts.RefreshCron
		res.Refresh.TimeZone = opts.RefreshTimeZone
	}
	res.Intervals.Duration = opts.IntervalDuration
	if opts.Resolver != "" {
		res.Data = map[string]any{
			opts.Resolver: opts.ResolverProperties.AsMap(),
		}
	}
	if opts.Resolver == resolverResourceStatus {
		if res.Refresh.Cron == "" {
			res.Refresh.Cron = resourceStatusDefaultCron
		}
		res.OnRecover = true
	} else {
		// Trigger the alert when the metrics view refreshes.
		res.Refs = []string{fmt.Sprintf("MetricsView/%s", opts.MetricsViewName)}
		res.Watermark = "inherit"
		res.Query = &alertQueryYAML{Name: opts.QueryName, Args: args}
	}
	err := setAlertExportYAML(&res, opts)
	if err != nil {
		return nil, err
	}
	// Notification options
	res.Renotify = opts.Renotify
	res.RenotifyAfter = opts.RenotifyAfterSeconds
	res.Notify.Template = opts.NotificationTemplate
	res.Notify.Message = opts.NotificationMessage
	res.Notify.RowsLimit = opts.NotifyRowsLimit
	res.Notify.Email.Recipients = opts.EmailRecipients
	res.Notify.Slack.Channels = opts.SlackChannels
	res.Notify.Slack.Users = opts.SlackUsers
	res.Notify.Slack.Webhooks = opts.SlackWebhooks
	res.Annotations.WebOpenPath = opts.WebOpenPath
	res.Annotations.WebOpenState = opts.WebOpenState
	return yaml.Marshal(res)
}

// setAlertExportYAML sets the options for attaching the rows that triggered the alert to emails.
// It only sets them when attaching, since they only apply to attachments.
func setAlertExportYAML(res *alertYAML, opts *adminv1.AlertOptions) error {
	if !opts.ExportAttach {
		return nil
	}
	if opts.QueryName == "" || opts.Resolver != "" {
		return fmt.Errorf("export attachments are only supported for query-based alerts")
	}
	switch opts.ExportFormat {
	case runtimev1.ExportFormat_EXPORT_FORMAT_CSV, runtimev1.ExportFormat_EXPORT_FORMAT_XLSX, runtimev1.ExportFormat_EXPORT_FORMAT_PARQUET:
	default:
		return fmt.Errorf("invalid export format %q for alert attachments", opts.ExportFormat.String())
	}
	res.Export.Attach = true
	res.Export.Format = exportFormatYAML(opts.ExportFormat)
	res.Export.IncludeHeader = opts.ExportIncludeHeader
	res.Export.Limit = opts.ExportLimit
	return nil
}

// managedAIPromptMaxLength is the maximum length in characters of the prompt of an alert or report created with the "ai" resolver.
// Keep in sync with AIConditionMaxLength in web-common/src/features/alerts/form-utils.ts.
const managedAIPromptMaxLength = 10000

// managedResolverProperties checks the data resolver of an alert or report created through the admin service (by the dialogs, the API or the AI),
// and returns its properties to write to the alert's or report's file.
// Besides a metrics query (QueryName and QueryArgsJson), they can only use the "ai" resolver.
// Both read data through metrics views, which apply the project's security policies.
// Other resolvers, such as "sql" or "glob", query the project's data without applying its security policies,
// so they would let anyone who can create alerts or reports read all of its data.
// Alerts and reports declared in the project's code can use any resolver (see yamlForCommittedAlert and yamlForCommittedReport).
func managedResolverProperties(resolver string, props *structpb.Struct) (map[string]any, error) {
	if resolver != "ai" {
		return nil, fmt.Errorf(`resolver %q is not supported: use a query or the "ai" resolver`, resolver)
	}

	// Only the properties that the dialogs and the AI tools set are accepted.
	// The runtime sets the others, such as "is_alert", when it runs the resolver.
	// The checks look at the protobuf values rather than at props.AsMap(), which turns non-finite numbers into strings.
	for _, k := range slices.Sorted(maps.Keys(props.GetFields())) {
		v := props.GetFields()[k]
		var ok bool
		switch k {
		case "prompt":
			ok = isStringValue(v)
			if ok && utf8.RuneCountInString(v.GetStringValue()) > managedAIPromptMaxLength {
				return nil, fmt.Errorf(`property "prompt" of the "ai" resolver can't be longer than %d characters`, managedAIPromptMaxLength)
			}
		case "explore", "time_zone":
			ok = isStringValue(v)
		case "measures", "dimensions":
			ok = isListValueOf(v, isStringValue)
		case "time_range", "comparison_time_range":
			// A time range (see metricsview.TimeRange): a Rill time expression or a fixed start and end.
			// Its deprecated iso_duration and iso_offset fields aren't accepted; the "ai" resolver rejects them too.
			ok = v.GetStructValue() != nil
			for tk, tv := range v.GetStructValue().GetFields() {
				switch tk {
				case "expression", "time_dimension":
					ok = ok && isStringValue(tv)
				case "round_to_grain":
					ok = ok && isStringValue(tv) && metricsview.TimeGrain(tv.GetStringValue()).Valid()
				case "start", "end":
					_, err := time.Parse(time.RFC3339Nano, tv.GetStringValue())
					ok = ok && isStringValue(tv) && err == nil
				default:
					ok = false
				}
			}
		case "where":
			ok = isManagedExpressionValue(v)
		default:
			return nil, fmt.Errorf(`property %q is not supported for the "ai" resolver`, k)
		}
		if !ok {
			return nil, fmt.Errorf(`invalid value for property %q of the "ai" resolver`, k)
		}
	}
	return props.AsMap(), nil
}

// isManagedExpressionValue returns true if v is a metrics view expression (see metricsview.Expression)
// in the shape that the dialogs and the AI tools write for the "where" property of the "ai" resolver.
func isManagedExpressionValue(v *structpb.Value) bool {
	expr := v.GetStructValue()
	if expr == nil {
		return false
	}
	for k, v := range expr.GetFields() {
		var ok bool
		switch k {
		case "name":
			ok = isStringValue(v)
		case "val":
			ok = isScalarValue(v) || isListValueOf(v, isScalarValue)
		case "cond":
			cond := v.GetStructValue().GetFields()
			ok = isStringValue(cond["op"]) && metricsview.Operator(cond["op"].GetStringValue()).Valid()
			for ck, cv := range cond {
				ok = ok && (ck == "op" || ck == "exprs" && isListValueOf(cv, isManagedExpressionValue))
			}
		case "subquery":
			// The subquery of a measure filter, which names its dimension and measures
			isNamed := func(v *structpb.Value) bool {
				fields := v.GetStructValue().GetFields()
				return len(fields) == 1 && isStringValue(fields["name"])
			}
			subquery := v.GetStructValue()
			ok = subquery != nil
			for sk, sv := range subquery.GetFields() {
				switch sk {
				case "dimension":
					ok = ok && isNamed(sv)
				case "measures":
					ok = ok && isListValueOf(sv, isNamed)
				case "where", "having":
					ok = ok && isManagedExpressionValue(sv)
				default:
					ok = false
				}
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func isStringValue(v *structpb.Value) bool {
	_, ok := v.GetKind().(*structpb.Value_StringValue)
	return ok
}

// isScalarValue returns true if v is null, a boolean, a finite number or a string.
func isScalarValue(v *structpb.Value) bool {
	switch k := v.GetKind().(type) {
	case *structpb.Value_NullValue, *structpb.Value_BoolValue, *structpb.Value_StringValue:
		return true
	case *structpb.Value_NumberValue:
		return !math.IsNaN(k.NumberValue) && !math.IsInf(k.NumberValue, 0)
	default:
		return false
	}
}

// isListValueOf returns true if v is a list whose items all satisfy fn.
func isListValueOf(v *structpb.Value, fn func(*structpb.Value) bool) bool {
	list := v.GetListValue()
	return list != nil && !slices.ContainsFunc(list.GetValues(), func(v *structpb.Value) bool { return !fn(v) })
}

// alertYAML is derived from runtime/parser.AlertYAML, but adapted for generating (as opposed to parsing) the alert YAML.
type alertYAML struct {
	Type        string   `yaml:"type"`
	Refs        []string `yaml:"refs,omitempty"`
	DisplayName string   `yaml:"display_name"`
	Title       string   `yaml:"title,omitempty"` // Deprecated: replaced by display_name, but preserved for backwards compatibility
	Refresh     struct {
		Cron     string `yaml:"cron"`
		TimeZone string `yaml:"time_zone"`
	} `yaml:"refresh"`
	Watermark string `yaml:"watermark,omitempty"`
	Intervals struct {
		Duration string `yaml:"duration"`
	} `yaml:"intervals"`
	Data   map[string]any  `yaml:"data,omitempty"`
	For    *alertForYAML   `yaml:"for,omitempty"`
	Query  *alertQueryYAML `yaml:"query,omitempty"`
	Export struct {
		Attach        bool   `yaml:"attach"`
		Format        string `yaml:"format"`
		IncludeHeader bool   `yaml:"include_header"`
		Limit         uint64 `yaml:"limit,omitempty"`
	} `yaml:"export,omitempty"` // Omitted unless attaching, so runtimes that predate it can parse the YAML
	OnRecover     bool   `yaml:"on_recover,omitempty"`
	OnError       bool   `yaml:"on_error,omitempty"`
	Renotify      bool   `yaml:"renotify"`
	RenotifyAfter uint32 `yaml:"renotify_after"`
	Notify        struct {
		// Template, message and rows limit are omitted unless set, so runtimes that predate them can parse the YAML
		Template  string `yaml:"template,omitempty"`
		Message   string `yaml:"message,omitempty"`
		RowsLimit uint32 `yaml:"rows_limit,omitempty"`
		Email     struct {
			Recipients []string `yaml:"recipients"`
		}
		Slack struct {
			Users    []string `yaml:"users"`
			Channels []string `yaml:"channels"`
			Webhooks []string `yaml:"webhooks"`
		}
	}
	Annotations alertAnnotations `yaml:"annotations,omitempty"`
}

type alertForYAML struct {
	UserID string `yaml:"user_id"`
}

type alertQueryYAML struct {
	Name     string         `yaml:"name"`
	Args     map[string]any `yaml:"args,omitempty"`
	ArgsJSON string         `yaml:"args_json,omitempty"`
	For      alertForYAML   `yaml:"for"`
}

type alertAnnotations struct {
	AdminOwnerUserID     string `yaml:"admin_owner_user_id,omitempty"`
	AdminEmbedOwnerID    string `yaml:"admin_embed_owner_id,omitempty"`    // ID of the embed user who created the alert; the admin service resolves it to the user's identity
	AdminEmbedOwnerEmail string `yaml:"admin_embed_owner_email,omitempty"` // Saved email of the embed user who created the alert; only this recipient gets an open link
	AdminEmbedResources  string `yaml:"admin_embed_resources,omitempty"`   // JSON list of resources that limit the data of an alert created from an embed
	AdminManaged         bool   `yaml:"admin_managed"`
	AdminSystem          bool   `yaml:"admin_system,omitempty"` // Set for project-owned resource status alerts managed by project admins
	AdminNonce           string `yaml:"admin_nonce"`            // To ensure spec version gets updated on writes, to enable polling in TriggerReconcileAndAwaitAlert
	WebOpenPath          string `yaml:"web_open_path"`
	WebOpenState         string `yaml:"web_open_state"`
}

func parseAlertAnnotations(annotations map[string]string) alertAnnotations {
	if annotations == nil {
		return alertAnnotations{}
	}

	res := alertAnnotations{}
	res.AdminOwnerUserID = annotations["admin_owner_user_id"]
	res.AdminEmbedOwnerID = annotations["admin_embed_owner_id"]
	res.AdminEmbedOwnerEmail = annotations["admin_embed_owner_email"]
	res.AdminEmbedResources = annotations["admin_embed_resources"]
	res.AdminManaged, _ = strconv.ParseBool(annotations["admin_managed"])
	res.AdminSystem, _ = strconv.ParseBool(annotations["admin_system"])
	res.AdminNonce = annotations["admin_nonce"]

	return res
}

func virtualFilePathForManagedAlert(name string) string {
	return path.Join("alerts", name+".yaml")
}

func (s *Server) createMagicTokensAlert(ctx context.Context, projectID, alertName, ownerID string, emails []string, userAttributes map[string]any) (map[string]string, error) {
	var createdByUserID *string
	if ownerID != "" {
		createdByUserID = &ownerID
	}
	ttl := 3 * 30 * 24 * time.Hour // approx 3 months
	mgcOpts := &admin.IssueMagicAuthTokenOptions{
		ProjectID:       projectID,
		CreatedByUserID: createdByUserID,
		Resources: []database.ResourceName{{
			Type: runtime.ResourceKindAlert,
			Name: alertName,
		}},
		Internal: true,
		TTL:      &ttl,
	}

	// Use the passed user attributes if available
	if userAttributes != nil {
		mgcOpts.Attributes = userAttributes
	}

	// issue magic tokens for new external emails
	cctx, tx, err := s.admin.DB.NewTx(ctx, false)
	if err != nil {
		return nil, fmt.Errorf("failed to start transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	emailTokens := make(map[string]string)
	for _, email := range emails {
		// If no user attributes were passed, create basic attributes for the email
		if userAttributes == nil {
			mgcOpts.Attributes = map[string]interface{}{
				"name":   "",
				"email":  email,
				"domain": email[strings.LastIndex(email, "@")+1:],
				"groups": []string{},
				"admin":  false,
			}
		}

		tkn, err := s.admin.IssueMagicAuthToken(cctx, mgcOpts)
		if err != nil {
			return nil, fmt.Errorf("failed to issue magic auth token for email %s: %w", email, err)
		}

		emailTokens[email] = tkn.Token().String()

		_, err = s.admin.DB.InsertNotificationToken(cctx, &database.InsertNotificationTokenOptions{
			ResourceKind:     runtime.ResourceKindAlert,
			ResourceName:     alertName,
			RecipientEmail:   email,
			MagicAuthTokenID: tkn.Token().ID.String(),
		})
		if err != nil {
			return nil, fmt.Errorf("failed to insert alert token for email %s: %w", email, err)
		}
	}

	err = tx.Commit()
	if err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return emailTokens, nil
}

// checkCanManageManagedAlert returns an error if the caller can't edit or delete the UI-managed alert.
// Resource status alerts are managed by project admins; other alerts by their owner or users with ManageAlerts.
func checkCanManageManagedAlert(claims auth.Claims, permissions *adminv1.ProjectPermissions, annotations alertAnnotations, embedInfo *embedOwnerInfo) error {
	if !annotations.AdminManaged {
		return status.Error(codes.FailedPrecondition, "can't manage alert because it was not created from the UI")
	}
	if annotations.AdminSystem {
		if !permissions.ManageProject {
			return status.Error(codes.PermissionDenied, "does not have permission to manage resource status alerts")
		}
		return nil
	}
	if !permissions.ManageAlerts && !isAdminManagedOwner(claims, annotations.AdminOwnerUserID, embedInfo) {
		return status.Error(codes.PermissionDenied, "does not have permission to manage alert")
	}
	return nil
}
