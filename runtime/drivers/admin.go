package drivers

import (
	"context"
	"errors"
	"time"

	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
)

var ErrNotAuthenticated = errors.New("not authenticated")

type AdminService interface {
	GetReportMetadata(ctx context.Context, reportName, ownerID, webOpenMode string, emailRecipients []string, anonRecipients bool, executionTime time.Time) (*ReportMetadata, error)
	GetAlertMetadata(ctx context.Context, alertName, ownerID string, emailRecipients []string, anonRecipients bool, annotations map[string]string, queryForUserID, queryForUserEmail string) (*AlertMetadata, error)
	ProvisionConnector(ctx context.Context, name, driver string, args map[string]any) (map[string]any, error)
	GetConfig(ctx context.Context) (*Config, error)
	ListDeployments(ctx context.Context) ([]*Deployment, error)
	UpdateProjectVariables(ctx context.Context, environment string, variables map[string]string) error
	// SavePersonalCanvas creates a personal canvas owned by a user, or edits one of theirs if opts.Name is not empty.
	// Annotations in the YAML are ignored: the admin sets the owner and keeps the canvas' sharing state.
	SavePersonalCanvas(ctx context.Context, opts *SavePersonalCanvasOptions) (*PersonalCanvas, error)
	// GetConnectorOAuthToken returns a user's OAuth access token for a connector, refreshing it first if it is about to expire.
	// configHash identifies the connector's current OAuth configuration; a token granted for another configuration is reported as not found.
	// It returns ErrNotFound if the user has not authorized the connector.
	GetConnectorOAuthToken(ctx context.Context, connector, configHash, userID string, forceRefresh bool) (*MCPOAuthToken, error)
	// DeleteConnectorOAuthToken removes a user's OAuth authorizations for a connector, including those granted for its earlier OAuth configurations.
	// configHash identifies the current configuration.
	DeleteConnectorOAuthToken(ctx context.Context, connector, configHash, userID string) error
	// CreateAlertForUser creates an alert owned by a user, as the alert dialog creates it for them, and returns its name.
	// Its email and Slack user recipients must be members of the project, it can post to Slack channels but not to direct messages or webhooks,
	// and it notifies the user if opts has no recipients.
	CreateAlertForUser(ctx context.Context, userID string, opts *adminv1.AlertOptions) (string, error)
	// DeleteAlertForUser deletes an alert the user owns.
	DeleteAlertForUser(ctx context.Context, userID, name string) error
	// CreateReportForUser creates a report owned by a user, as the report dialog creates it for them, and returns its name.
	// Its email and Slack user recipients must be members of the project, it can post to Slack channels but not to direct messages or webhooks,
	// and it is sent to the user if opts has no recipients.
	CreateReportForUser(ctx context.Context, userID string, opts *adminv1.ReportOptions) (string, error)
	// DeleteReportForUser deletes a report the user owns.
	DeleteReportForUser(ctx context.Context, userID, name string) error
}

// SavePersonalCanvasOptions are the options for AdminService.SavePersonalCanvas.
type SavePersonalCanvasOptions struct {
	// UserID is the user who owns the canvas.
	UserID string
	// Name is the name of the canvas to edit. If empty, a new canvas is created.
	Name string
	// DisplayName is the display name of a new canvas. Required when Name is empty.
	DisplayName string
	// YAML is the canvas' YAML.
	YAML string
	// Revision is the revision of the canvas that the YAML was derived from, as returned by a previous save or read from its admin_nonce annotation.
	// Required when editing: the save fails with codes.Aborted if the canvas changed since.
	Revision string
	// RequestID optionally identifies a create, so retrying it saves to the canvas the first attempt created instead of creating another one.
	RequestID string
}

// PersonalCanvas identifies a saved personal canvas.
type PersonalCanvas struct {
	Name string
	URL  string
	// Revision is the revision of the saved canvas, to pass when editing it again.
	Revision string
}

// MCPOAuthToken is a user's OAuth access token for an external MCP connector.
type MCPOAuthToken struct {
	AccessToken string
	// ExpiresOn is zero if the token does not expire.
	ExpiresOn time.Time
}

type ReportMetadata struct {
	ReportDelivery map[string]ReportDelivery
}

type ReportDelivery struct {
	OpenURL        string
	ExportURL      string
	EditURL        string
	UnsubscribeURL string
	UserID         string         // user ID of the intended recipient, will be empty for non-Rill users and users not having project access. In creator mode this will be the user ID of the creator.
	UserAttrs      map[string]any // user attrs of the intended recipient, will be empty for non-Rill users and users not having project access. In creator mode this will be the user attrs of the creator.
	// EmbedOwner is true if the recipient is the embed user who created the report.
	// Only that recipient gets an open link to the embedder's app.
	EmbedOwner bool
	// RestrictResources is true if the report's data must only be accessed through Resources.
	// It is set for reports created from an embed that was limited to specific resources.
	RestrictResources bool
	Resources         []*runtimev1.ResourceName
}

type AlertURLs struct {
	OpenURL        string
	EditURL        string
	UnsubscribeURL string
	// EmbedOwner is true if the recipient is the embed user who created the alert.
	// Only that recipient gets an open link to the embedder's app.
	EmbedOwner bool
}

type AlertMetadata struct {
	RecipientURLs      map[string]AlertURLs
	QueryForAttributes map[string]any
	// QueryForUserID is the user ID to run the alert's queries as.
	// It is only set for alerts created from an embed, whose identity is resolved by the admin service.
	QueryForUserID string
	// RestrictResources is true if the alert's data must only be accessed through Resources.
	// It is set for alerts created from an embed that was limited to specific resources.
	RestrictResources bool
	Resources         []*runtimev1.ResourceName
}

// Config holds configuration returned by the admin service for the runtime instance.
// For local runtimes only applicable fields like Variables will be populated.
type Config struct {
	Variables             map[string]map[string]string
	SystemVariables       map[string]string
	Annotations           map[string]string
	FrontendURL           string
	UpdatedOn             time.Time
	UsesArchive           bool
	DuckdbConnectorConfig map[string]any
	Editable              bool
}

type Deployment struct {
	Branch   string
	Editable bool
}
