package ai

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
)

const PreviewNotificationTemplateName = "preview_notification_template"

// PreviewNotificationTemplate renders the emails of a notification template with sample values,
// so the developer can check the copy and brand it wrote the way the template's previews in the UI show them.
type PreviewNotificationTemplate struct {
	Runtime *runtime.Runtime
}

var _ Tool[*PreviewNotificationTemplateArgs, *PreviewNotificationTemplateResult] = (*PreviewNotificationTemplate)(nil)

type PreviewNotificationTemplateArgs struct {
	Name string `json:"name" jsonschema:"Name of the notification template: its file name without the extension, for example 'acme' for notification_templates/acme.yaml."`
}

type PreviewNotificationTemplateResult struct {
	Emails   []*NotificationEmailPreview `json:"emails" jsonschema:"The emails the template renders with sample values, for each kind of notification it applies to."`
	Warnings []string                    `json:"warnings,omitempty" jsonschema:"Guidelines the template doesn't follow and problems rendering it. Fix them unless the user asked for what they warn about."`
}

// NotificationEmailPreview is an email of a notification template rendered with sample values.
type NotificationEmailPreview struct {
	Notification string `json:"notification" jsonschema:"The notification: 'report' (a data export), 'ai_report' (an analysis by the AI), 'alert' (triggered), 'ai_alert' (triggered, with the AI's reason), 'alert_recovered' or 'alert_error'."`
	FromName     string `json:"from_name,omitempty" jsonschema:"Display name of the sender, if the template sets one."`
	ReplyTo      string `json:"reply_to,omitempty" jsonschema:"Address replies go to, if the template sets one."`
	Subject      string `json:"subject"`
	Text         string `json:"text" jsonschema:"Plain-text version of the email, which has the same copy as the HTML version."`
}

// notificationPreviews are the emails that the preview renders, for the templates that apply to their kind.
var notificationPreviews = []struct {
	name string
	kind runtimev1.NotificationKind
	ai   bool
}{
	{"report", runtimev1.NotificationKind_NOTIFICATION_KIND_REPORT, false},
	{"ai_report", runtimev1.NotificationKind_NOTIFICATION_KIND_REPORT, true},
	{"alert", runtimev1.NotificationKind_NOTIFICATION_KIND_ALERT_TRIGGERED, false},
	{"ai_alert", runtimev1.NotificationKind_NOTIFICATION_KIND_ALERT_TRIGGERED, true},
	{"alert_recovered", runtimev1.NotificationKind_NOTIFICATION_KIND_ALERT_RECOVERED, false},
	{"alert_error", runtimev1.NotificationKind_NOTIFICATION_KIND_ALERT_ERROR, false},
}

func (t *PreviewNotificationTemplate) Spec() *mcp.Tool {
	return &mcp.Tool{
		Name:  PreviewNotificationTemplateName,
		Title: "Preview notification template",
		Description: "Renders the emails of a notification template with sample values: a report, an AI report, and an alert that triggered, recovered or failed, for the kinds the template applies to. " +
			"It returns each email's subject and text, and the template's warnings. " +
			"Use it after writing a notification template to check the copy, and fix every warning before finishing.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
			ReadOnlyHint:    true,
		},
		Meta: map[string]any{
			"openai/toolInvocation/invoking": "Previewing notification template...",
			"openai/toolInvocation/invoked":  "Previewed notification template",
		},
	}
}

func (t *PreviewNotificationTemplate) CheckAccess(ctx context.Context) (bool, error) {
	return checkDeveloperAccess(ctx, false)
}

func (t *PreviewNotificationTemplate) Handler(ctx context.Context, args *PreviewNotificationTemplateArgs) (*PreviewNotificationTemplateResult, error) {
	if args.Name == "" {
		return nil, errors.New("invalid input: name is required")
	}
	s := GetSession(ctx)
	ctrl, err := t.Runtime.Controller(ctx, s.InstanceID())
	if err != nil {
		return nil, err
	}

	res, err := ctrl.Get(ctx, &runtimev1.ResourceName{Kind: runtime.ResourceKindNotificationTemplate, Name: args.Name}, false)
	if err != nil {
		if !errors.Is(err, drivers.ErrResourceNotFound) {
			return nil, err
		}
		all, err := ctrl.List(ctx, runtime.ResourceKindNotificationTemplate, "", false)
		if err != nil {
			return nil, err
		}
		if len(all) == 0 {
			return nil, fmt.Errorf("notification template %q not found: the project has no notification templates", args.Name)
		}
		names := make([]string, len(all))
		for i, r := range all {
			names[i] = r.Meta.Name.Name
		}
		slices.Sort(names)
		return nil, fmt.Errorf("notification template %q not found: the project's templates are %s", args.Name, strings.Join(names, ", "))
	}
	// A template with errors keeps sending its last valid version, which isn't what the file says, so it isn't previewed.
	if res.Meta.ReconcileStatus != runtimev1.ReconcileStatus_RECONCILE_STATUS_IDLE {
		return nil, fmt.Errorf("notification template %q is still reconciling: call %s with wait_until_idle and try again", args.Name, ProjectStatusName)
	}
	if res.Meta.ReconcileError != "" {
		return nil, fmt.Errorf("notification template %q has errors; fix them and preview it again: %s", args.Name, res.Meta.ReconcileError)
	}
	spec := res.GetNotificationTemplate().State.ValidSpec
	if spec == nil {
		return nil, fmt.Errorf("notification template %q has no valid version", args.Name)
	}

	result := &PreviewNotificationTemplateResult{Warnings: slices.Clone(res.Meta.ReconcileWarnings)}
	for _, p := range notificationPreviews {
		isReport := p.kind == runtimev1.NotificationKind_NOTIFICATION_KIND_REPORT
		if (isReport && !spec.AppliesToReports) || (!isReport && !spec.AppliesToAlerts) {
			continue
		}
		msg, warnings, err := t.Runtime.RenderNotification(ctx, s.InstanceID(), &runtime.RenderNotificationOptions{
			Spec:   spec,
			Sample: &runtimev1.NotificationSample{Kind: p.kind, Ai: p.ai},
		})
		if err != nil {
			return nil, fmt.Errorf("failed to render the %s email: %w", p.name, err)
		}
		// Rendering warnings, like a logo that fails to load, repeat for every email.
		for _, w := range warnings {
			if !slices.Contains(result.Warnings, w) {
				result.Warnings = append(result.Warnings, w)
			}
		}
		result.Emails = append(result.Emails, &NotificationEmailPreview{
			Notification: p.name,
			FromName:     msg.FromName,
			ReplyTo:      msg.ReplyTo,
			Subject:      msg.Subject,
			Text:         msg.Text,
		})
	}
	return result, nil
}
