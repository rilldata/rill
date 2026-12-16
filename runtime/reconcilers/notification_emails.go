package reconcilers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/pkg/pbutil"
)

// notificationEmails renders the emails of a report or alert with its notification template.
// Without a template, it renders nothing, and the emails use Rill's standard design.
type notificationEmails struct {
	renderer *runtime.NotificationRenderer
	name     string                      // Name of the template
	data     parser.NotificationCopyData // Values shared by all recipients
	warnings []string
}

// newNotificationEmails resolves the notification template that a report's or alert's emails use and prepares it for rendering.
// name is the template that the report or alert names, which includes the rill.yaml default.
// The data has the values that all recipients share.
func newNotificationEmails(ctx context.Context, c *runtime.Controller, name string, data parser.NotificationCopyData) (*notificationEmails, error) {
	n := &notificationEmails{data: data}
	spec, templateName, warnings, err := resolveNotificationTemplate(ctx, c, name, data.Kind)
	if err != nil {
		return nil, err
	}
	n.warnings = warnings
	if spec == nil {
		return n, nil
	}

	renderer, warnings, err := c.Runtime.NewNotificationRenderer(ctx, c.InstanceID, spec)
	if err != nil {
		return nil, err
	}
	n.renderer = renderer
	n.name = templateName
	n.warnings = append(n.warnings, warnings...)
	return n, nil
}

// template returns the email template for a recipient, or nil to send Rill's standard email.
// If the copy fails to render, the recipient gets Rill's standard email and a warning is added.
func (n *notificationEmails) template(recipient string) *email.Template {
	if n.renderer == nil {
		return nil
	}
	data := n.data
	data.Channel = "email"
	data.RecipientEmail = recipient
	t, err := n.renderer.EmailTemplate(&data)
	if err != nil {
		warning := fmt.Sprintf("The notification template %q failed to render, so the emails used Rill's standard design: %v", n.name, err)
		if len(n.warnings) == 0 || n.warnings[len(n.warnings)-1] != warning {
			n.warnings = append(n.warnings, warning)
		}
		return nil
	}
	return t
}

// resolveNotificationTemplate returns the valid spec and name of the notification template that a report's or alert's notifications use.
// name is the template that the report or alert names, which includes the rill.yaml default.
// A template that doesn't exist, has never been valid or doesn't apply to the kind falls back to the default template of the kind,
// and then to Rill's standard notifications (a nil spec), with a warning.
func resolveNotificationTemplate(ctx context.Context, c *runtime.Controller, name string, kind parser.NotificationKind) (*runtimev1.NotificationTemplateSpec, string, []string, error) {
	if name == "" {
		return nil, "", nil, nil
	}

	var problem string
	res, err := c.Get(ctx, &runtimev1.ResourceName{Kind: runtime.ResourceKindNotificationTemplate, Name: name}, false)
	switch {
	case errors.Is(err, drivers.ErrResourceNotFound):
		problem = fmt.Sprintf("The notification template %q doesn't exist", name)
	case err != nil:
		return nil, "", nil, err
	default:
		valid := res.GetNotificationTemplate().State.ValidSpec
		switch {
		case valid == nil:
			problem = fmt.Sprintf("The notification template %q has errors and no valid version", name)
		case !notificationTemplateAppliesTo(valid, kind):
			problem = fmt.Sprintf("The notification template %q doesn't apply to %ss", name, kind)
		default:
			return valid, res.Meta.Name.Name, nil, nil
		}
	}

	all, err := c.List(ctx, runtime.ResourceKindNotificationTemplate, "", false)
	if err != nil {
		return nil, "", nil, err
	}
	for _, res := range all {
		t := res.GetNotificationTemplate()
		isDefault := t.Spec.DefaultForReports
		if kind == parser.NotificationKindAlert {
			isDefault = t.Spec.DefaultForAlerts
		}
		if isDefault && t.State.ValidSpec != nil && notificationTemplateAppliesTo(t.State.ValidSpec, kind) && !strings.EqualFold(res.Meta.Name.Name, name) {
			return t.State.ValidSpec, res.Meta.Name.Name, []string{fmt.Sprintf("%s, so the emails used the default template %q.", problem, res.Meta.Name.Name)}, nil
		}
	}
	return nil, "", []string{problem + ", so the emails used Rill's standard design."}, nil
}

// notificationTemplateAppliesTo reports whether a notification template can be used for a kind of notification.
func notificationTemplateAppliesTo(spec *runtimev1.NotificationTemplateSpec, kind parser.NotificationKind) bool {
	if kind == parser.NotificationKindAlert {
		return spec.AppliesToAlerts
	}
	return spec.AppliesToReports
}

// notificationCopyData returns the values of notification copy that a report's or alert's recipients share,
// except the values of the report or alert itself.
// The run time is in the schedule's time zone.
func notificationCopyData(ctx context.Context, c *runtime.Controller, self *runtimev1.Resource, annotations map[string]string, schedule *runtimev1.Schedule, t time.Time) (parser.NotificationCopyData, error) {
	data := parser.NotificationCopyData{RunTime: t.UTC()}
	if tz := schedule.GetTimeZone(); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			data.RunTime = t.In(loc)
		}
	}

	inst, err := c.Runtime.Instance(ctx, c.InstanceID)
	if err != nil {
		return data, err
	}
	data.ProjectName = inst.ProjectDisplayName

	// The dashboard is the canvas or explore in the annotations, or else the one the report or alert refers to.
	var dashboard *runtimev1.ResourceName
	if canvas := annotations["canvas"]; canvas != "" {
		dashboard = &runtimev1.ResourceName{Kind: runtime.ResourceKindCanvas, Name: canvas}
	} else if explore := exploreNameFromAnnotations(annotations, ""); explore != "" {
		dashboard = &runtimev1.ResourceName{Kind: runtime.ResourceKindExplore, Name: explore}
	} else {
		for _, ref := range self.Meta.Refs {
			if ref.Kind == runtime.ResourceKindExplore || ref.Kind == runtime.ResourceKindCanvas {
				dashboard = ref
				break
			}
		}
	}
	if dashboard != nil {
		data.DashboardName = dashboard.Name
		res, err := c.Get(ctx, dashboard, false)
		if err != nil && !errors.Is(err, drivers.ErrResourceNotFound) {
			return data, err
		}
		if res.GetExplore().GetSpec().GetDisplayName() != "" {
			data.DashboardName = res.GetExplore().Spec.DisplayName
		} else if res.GetCanvas().GetSpec().GetDisplayName() != "" {
			data.DashboardName = res.GetCanvas().Spec.DisplayName
		}
	}
	return data, nil
}

// reportNotificationEmails prepares the notification template of a report's emails.
// It renders nothing if the report has no email recipients.
func reportNotificationEmails(ctx context.Context, c *runtime.Controller, self *runtimev1.Resource, rep *runtimev1.Report, t time.Time, contents map[string]*notificationData) (*notificationEmails, error) {
	if rep.Spec.NotifyTemplate == "" || !hasEmailRecipients(rep.Spec.Notifiers) {
		return &notificationEmails{}, nil
	}

	data, err := notificationCopyData(ctx, c, self, rep.Spec.Annotations, rep.Spec.RefreshSchedule, t)
	if err != nil {
		return nil, err
	}
	data.Kind = parser.NotificationKindReport
	data.Report.Name = rep.Spec.DisplayName
	switch {
	case rep.Spec.Resolver == "ai":
		data.Report.Type = "ai"
	case rep.Spec.ExportFormat == runtimev1.ExportFormat_EXPORT_FORMAT_PDF:
		data.Report.Type = "pdf"
		data.Report.Format = formatExportFormat(rep.Spec.ExportFormat)
	default:
		data.Report.Type = "export"
		data.Report.Format = formatExportFormat(rep.Spec.ExportFormat)
	}
	for _, content := range contents {
		if content.attachment != nil {
			data.Report.Attached = true
			break
		}
	}
	return newNotificationEmails(ctx, c, rep.Spec.NotifyTemplate, data)
}

// alertNotificationEmails prepares the notification template of an alert's emails.
// It renders nothing if the alert has no email recipients.
func alertNotificationEmails(ctx context.Context, c *runtime.Controller, self *runtimev1.Resource, a *runtimev1.Alert, msg *drivers.AlertStatus, executionTime time.Time) (*notificationEmails, error) {
	if a.Spec.NotifyTemplate == "" || !hasEmailRecipients(a.Spec.Notifiers) {
		return &notificationEmails{}, nil
	}

	if executionTime.IsZero() {
		executionTime = time.Now()
	}
	data, err := notificationCopyData(ctx, c, self, a.Spec.Annotations, a.Spec.RefreshSchedule, executionTime)
	if err != nil {
		return nil, err
	}
	data.Kind = parser.NotificationKindAlert
	data.Alert = parser.NotificationCopyAlert{
		Name:      a.Spec.DisplayName,
		Triggered: msg.Status == runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL,
		Recovered: msg.Status == runtimev1.AssertionStatus_ASSERTION_STATUS_PASS && msg.IsRecover,
		Failed:    msg.Status == runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR,
		AI:        a.Spec.Resolver == "ai",
	}
	return newNotificationEmails(ctx, c, a.Spec.NotifyTemplate, data)
}

// hasEmailRecipients reports whether a report's or alert's notifiers send emails to anyone.
func hasEmailRecipients(notifiers []*runtimev1.Notifier) bool {
	for _, n := range notifiers {
		if n.Connector == "email" && len(pbutil.ToSliceString(n.Properties.AsMap()["recipients"])) > 0 {
			return true
		}
	}
	return false
}
