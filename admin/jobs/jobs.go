package jobs

import (
	"context"
	"time"
)

type Client interface {
	Close(ctx context.Context) error
	Work(ctx context.Context) error
	CancelJob(ctx context.Context, jobID int64) error
	EnqueueByKind(ctx context.Context, kind string) (*InsertResult, error)

	// NOTE: Add new job trigger functions here
	ResetAllDeployments(ctx context.Context) (*InsertResult, error)
	ReconcileDeployment(ctx context.Context, deploymentID string) (*InsertResult, error)

	// payment provider related jobs
	PaymentMethodAdded(ctx context.Context, methodID, paymentCustomerID, typ string, eventTime time.Time) (*InsertResult, error)
	PaymentMethodRemoved(ctx context.Context, methodID, paymentCustomerID string, eventTime time.Time) (*InsertResult, error)
	CustomerAddressUpdated(ctx context.Context, paymentCustomerID string, eventTime time.Time) (*InsertResult, error)

	// biller related jobs
	PaymentFailed(ctx context.Context, billingCustomerID, invoiceID, invoiceNumber, invoiceURL, amount, currency string, dueDate time.Time) (*InsertResult, error)
	PaymentSuccess(ctx context.Context, billingCustomerID, invoiceID string) (*InsertResult, error)
	CreditBalanceDropped(ctx context.Context, billingCustomerID string) (*InsertResult, error)
	CreditBalanceDepleted(ctx context.Context, billingCustomerID string) (*InsertResult, error)

	// org related jobs
	InitOrgBilling(ctx context.Context, orgID string) (*InsertResult, error)
	RepairOrgBilling(ctx context.Context, orgID string) (*InsertResult, error) // biller is just used for deduplication
	StartOrgTrial(ctx context.Context, orgID string) (*InsertResult, error)
	StartOrgCreditTrial(ctx context.Context, orgID string) (*InsertResult, error)
	DeleteOrg(ctx context.Context, orgID string) (*InsertResult, error)
	HibernateInactiveOrgs(ctx context.Context) (*InsertResult, error)

	PlanChanged(ctx context.Context, billingCustomerID string) (*InsertResult, error)

	CheckProvisioners(ctx context.Context) (*InsertResult, error)
	BillingReporter(ctx context.Context) (*InsertResult, error)
	DeleteExpiredAuthCodes(ctx context.Context) (*InsertResult, error)
	DeleteExpiredDeviceAuthCodes(ctx context.Context) (*InsertResult, error)
	DeleteExpiredTokens(ctx context.Context) (*InsertResult, error)
	DeleteExpiredVirtualFiles(ctx context.Context) (*InsertResult, error)
	DeleteUnusedAssets(ctx context.Context) (*InsertResult, error)
	DeploymentsHealthCheck(ctx context.Context) (*InsertResult, error)
	HibernateExpiredDeployments(ctx context.Context) (*InsertResult, error)
	RunAutoscaler(ctx context.Context) (*InsertResult, error)

	// Slack app jobs
	AnswerSlackMessage(ctx context.Context, msg *SlackMessage) (*InsertResult, error)
}

// SlackMessage is a Slack message that the Rill app for Slack should answer (see admin/slackbot).
type SlackMessage struct {
	// EventID identifies the event the message was received with. A message is answered once per event ID.
	EventID        string `json:"event_id"`
	InstallationID string `json:"installation_id"`
	// ChannelID is the conversation the message was posted in; for direct messages, the app's conversation with the user.
	ChannelID string `json:"channel_id"`
	// ChannelType is the Slack type of the conversation: "im" for direct messages, "channel", "group" or "mpim" otherwise.
	ChannelType string `json:"channel_type"`
	// UserID is the Slack user who posted the message.
	UserID string `json:"user_id"`
	// Text of the message, without the mention of the app. If empty, it is read from Slack when the message is answered.
	Text string `json:"text"`
	// TS identifies the message in the channel.
	TS string `json:"ts"`
	// ThreadTS identifies the thread the message was posted in; empty for a message that isn't in a thread.
	ThreadTS string `json:"thread_ts"`
	// ProjectID is the project the user chose in a project menu to answer the message from, if any.
	ProjectID string `json:"project_id,omitempty"`
}

type InsertResult struct {
	ID        int64
	Duplicate bool
}
