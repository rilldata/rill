package admin

import (
	"context"
	"time"

	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handle) GetReportMetadata(ctx context.Context, reportName, ownerID, webOpenMode string, emailRecipients []string, anonRecipients bool, executionTime time.Time) (*drivers.ReportMetadata, error) {
	res, err := h.admin.GetReportMeta(ctx, &adminv1.GetReportMetaRequest{
		ProjectId:       h.config.ProjectID,
		Report:          reportName,
		OwnerId:         ownerID,
		EmailRecipients: emailRecipients,
		AnonRecipients:  anonRecipients,
		ExecutionTime:   timestamppb.New(executionTime),
		Resources: []*adminv1.ResourceName{
			{
				Type: runtime.ResourceKindReport,
				Name: reportName,
			},
		},
		WebOpenMode: webOpenMode,
	})
	if err != nil {
		return nil, err
	}

	delivery := make(map[string]drivers.ReportDelivery, len(res.DeliveryMeta))
	for k, v := range res.DeliveryMeta {
		resources := make([]*runtimev1.ResourceName, len(v.Resources))
		for i, r := range v.Resources {
			resources[i] = &runtimev1.ResourceName{Kind: r.Type, Name: r.Name}
		}
		delivery[k] = drivers.ReportDelivery{
			OpenURL:           v.OpenUrl,
			ExportURL:         v.ExportUrl,
			EditURL:           v.EditUrl,
			UnsubscribeURL:    v.UnsubscribeUrl,
			UserID:            v.UserId,
			UserAttrs:         v.UserAttrs.AsMap(),
			RestrictResources: v.RestrictResources,
			Resources:         resources,
			EmbedOwner:        v.EmbedOwner,
		}
	}

	return &drivers.ReportMetadata{
		ReportDelivery: delivery,
	}, nil
}

func (h *Handle) GetAlertMetadata(ctx context.Context, alertName, ownerID string, emailRecipients []string, anonRecipients bool, annotations map[string]string, queryForUserID, queryForUserEmail string) (*drivers.AlertMetadata, error) {
	req := &adminv1.GetAlertMetaRequest{
		ProjectId:       h.config.ProjectID,
		Alert:           alertName,
		Annotations:     annotations,
		OwnerId:         ownerID,
		EmailRecipients: emailRecipients,
		AnonRecipients:  anonRecipients,
	}

	if queryForUserID != "" {
		req.QueryFor = &adminv1.GetAlertMetaRequest_QueryForUserId{QueryForUserId: queryForUserID}
	} else if queryForUserEmail != "" {
		req.QueryFor = &adminv1.GetAlertMetaRequest_QueryForUserEmail{QueryForUserEmail: queryForUserEmail}
	}

	res, err := h.admin.GetAlertMeta(ctx, req)
	if err != nil {
		return nil, err
	}

	recipientURLs := make(map[string]drivers.AlertURLs)
	for email, urls := range res.RecipientUrls {
		recipientURLs[email] = drivers.AlertURLs{
			OpenURL:        urls.OpenUrl,
			EditURL:        urls.EditUrl,
			UnsubscribeURL: urls.UnsubscribeUrl,
			EmbedOwner:     urls.EmbedOwner,
		}
	}

	resources := make([]*runtimev1.ResourceName, len(res.Resources))
	for i, r := range res.Resources {
		resources[i] = &runtimev1.ResourceName{Kind: r.Type, Name: r.Name}
	}

	meta := &drivers.AlertMetadata{
		RecipientURLs:     recipientURLs,
		QueryForUserID:    res.QueryForUserId,
		RestrictResources: res.RestrictResources,
		Resources:         resources,
	}

	if res.QueryForAttributes != nil {
		meta.QueryForAttributes = res.QueryForAttributes.AsMap()
	}

	return meta, nil
}

func (h *Handle) ProvisionConnector(ctx context.Context, name, driver string, args map[string]any) (map[string]any, error) {
	argsPB, err := structpb.NewStruct(args)
	if err != nil {
		return nil, err
	}

	res, err := h.admin.Provision(ctx, &adminv1.ProvisionRequest{
		DeploymentId: "", // Will default to the deployment ID of the current access token.
		Type:         driver,
		Name:         name,
		Args:         argsPB,
	})
	if err != nil {
		return nil, err
	}

	return res.Resource.Config.AsMap(), nil
}

func (h *Handle) GetConfig(ctx context.Context) (*drivers.Config, error) {
	res, err := h.admin.GetDeploymentConfig(ctx, &adminv1.GetDeploymentConfigRequest{
		DeploymentId: "", // Will default to the deployment ID of the current access token.
	})
	if err != nil {
		return nil, err
	}

	return &drivers.Config{
		Variables:             groupVariablesByEnv(res.Variables),
		SystemVariables:       res.SystemVariables,
		Annotations:           res.Annotations,
		FrontendURL:           res.FrontendUrl,
		UpdatedOn:             res.UpdatedOn.AsTime(),
		UsesArchive:           res.UsesArchive,
		DuckdbConnectorConfig: res.DuckdbConnectorConfig.AsMap(),
		Editable:              res.Editable,
	}, nil
}

func (h *Handle) ListDeployments(ctx context.Context) ([]*drivers.Deployment, error) {
	projectResp, err := h.admin.GetProjectByID(ctx, &adminv1.GetProjectByIDRequest{
		Id: h.config.ProjectID,
	})
	if err != nil {
		return nil, err
	}

	resp, err := h.admin.ListDeployments(ctx, &adminv1.ListDeploymentsRequest{
		Org:     projectResp.Project.OrgName,
		Project: projectResp.Project.Name,
	})
	if err != nil {
		return nil, err
	}

	res := make([]*drivers.Deployment, 0, len(resp.Deployments))
	for _, d := range resp.Deployments {
		res = append(res, &drivers.Deployment{
			Branch:   d.Branch,
			Editable: d.Editable,
		})
	}

	return res, nil
}

func (h *Handle) SavePersonalCanvas(ctx context.Context, opts *drivers.SavePersonalCanvasOptions) (*drivers.PersonalCanvas, error) {
	res, err := h.admin.SavePersonalFileForUser(ctx, &adminv1.SavePersonalFileForUserRequest{
		ProjectId:   h.config.ProjectID,
		UserId:      opts.UserID,
		Kind:        runtime.ResourceKindCanvas,
		Name:        opts.Name,
		DisplayName: opts.DisplayName,
		Yaml:        opts.YAML,
		Revision:    opts.Revision,
		RequestId:   opts.RequestID,
	})
	if err != nil {
		return nil, err
	}
	return &drivers.PersonalCanvas{
		Name:     res.Name,
		URL:      res.Url,
		Revision: res.Revision,
	}, nil
}

func (h *Handle) UpdateProjectVariables(ctx context.Context, environment string, variables map[string]string) error {
	projectResp, err := h.admin.GetProjectByID(ctx, &adminv1.GetProjectByIDRequest{
		Id: h.config.ProjectID,
	})
	if err != nil {
		return err
	}

	_, err = h.admin.UpdateProjectVariables(ctx, &adminv1.UpdateProjectVariablesRequest{
		Org:         projectResp.Project.OrgName,
		Project:     projectResp.Project.Name,
		Environment: environment,
		Variables:   variables,
	})
	return err
}

func groupVariablesByEnv(variables []*adminv1.ProjectVariable) map[string]map[string]string {
	perEnv := make(map[string]map[string]string, len(variables))
	for _, v := range variables {
		vars, ok := perEnv[v.Environment]
		if !ok {
			vars = make(map[string]string)
			perEnv[v.Environment] = vars
		}
		vars[v.Name] = v.Value
	}
	return perEnv
}

// GetConnectorOAuthToken implements drivers.AdminService.
func (h *Handle) GetConnectorOAuthToken(ctx context.Context, connector, configHash, userID string, forceRefresh bool) (*drivers.MCPOAuthToken, error) {
	res, err := h.admin.GetConnectorOAuthToken(ctx, &adminv1.GetConnectorOAuthTokenRequest{
		Connector:    connector,
		ConfigHash:   configHash,
		UserId:       userID,
		ForceRefresh: forceRefresh,
	})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, drivers.ErrNotFound
		}
		return nil, err
	}
	tok := &drivers.MCPOAuthToken{AccessToken: res.AccessToken}
	if res.ExpiresOn != nil {
		tok.ExpiresOn = res.ExpiresOn.AsTime()
	}
	return tok, nil
}

// DeleteConnectorOAuthToken implements drivers.AdminService.
func (h *Handle) DeleteConnectorOAuthToken(ctx context.Context, connector, configHash, userID string) error {
	_, err := h.admin.DeleteConnectorOAuthToken(ctx, &adminv1.DeleteConnectorOAuthTokenRequest{
		Connector:  connector,
		ConfigHash: configHash,
		UserId:     userID,
	})
	if err != nil && status.Code(err) != codes.NotFound {
		return err
	}
	return nil
}

// CreateAlertForUser implements drivers.AdminService.
func (h *Handle) CreateAlertForUser(ctx context.Context, userID string, opts *adminv1.AlertOptions) (string, error) {
	res, err := h.admin.CreateAlertForUser(ctx, &adminv1.CreateAlertForUserRequest{
		ProjectId: h.config.ProjectID,
		UserId:    userID,
		Options:   opts,
	})
	if err != nil {
		return "", err
	}
	return res.Name, nil
}

// DeleteAlertForUser implements drivers.AdminService.
func (h *Handle) DeleteAlertForUser(ctx context.Context, userID, name string) error {
	_, err := h.admin.DeleteAlertForUser(ctx, &adminv1.DeleteAlertForUserRequest{
		ProjectId: h.config.ProjectID,
		UserId:    userID,
		Name:      name,
	})
	return err
}

// CreateReportForUser implements drivers.AdminService.
func (h *Handle) CreateReportForUser(ctx context.Context, userID string, opts *adminv1.ReportOptions) (string, error) {
	res, err := h.admin.CreateReportForUser(ctx, &adminv1.CreateReportForUserRequest{
		ProjectId: h.config.ProjectID,
		UserId:    userID,
		Options:   opts,
	})
	if err != nil {
		return "", err
	}
	return res.Name, nil
}

// DeleteReportForUser implements drivers.AdminService.
func (h *Handle) DeleteReportForUser(ctx context.Context, userID, name string) error {
	_, err := h.admin.DeleteReportForUser(ctx, &adminv1.DeleteReportForUserRequest{
		ProjectId: h.config.ProjectID,
		UserId:    userID,
		Name:      name,
	})
	return err
}
