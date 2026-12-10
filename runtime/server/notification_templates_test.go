package server_test

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestNotificationTemplateRenderAndTest(t *testing.T) {
	var logo bytes.Buffer
	require.NoError(t, png.Encode(&logo, image.NewRGBA(image.Rect(0, 0, 320, 96))))

	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml":       "display_name: Acme project\n",
			"public/logo.png": logo.String(),
			"notification_templates/acme.yaml": `
type: notification_template
sender:
  from_name: Acme Analytics
  reply_to: support@acme.com
brand:
  logo: public/logo.png
  colors:
    primary: "#0F766E"
report:
  subject: "{{ .report.name }} for {{ .recipient.email }} · {{ .project.name }}"
  body: Your **{{ .report.name }}** report is ready.{{ if .report.attached }} The {{ .report.format }} file is attached.{{ end }}
alert:
  subject: "{{ if .alert.recovered }}Fixed: {{ end }}{{ .alert.name }}"
`,
			"notification_templates/alerts_only.yaml": `
type: notification_template
applies_to: [alerts]
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 3, 0, 0)

	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	viewer := auth.WithClaims(t.Context(), &runtime.SecurityClaims{
		UserID:         "viewer",
		UserAttributes: map[string]any{"email": "viewer@example.com", "name": "Vera Viewer"},
		Permissions:    []runtime.Permission{runtime.ReadObjects},
	})
	noEmail := auth.WithClaims(t.Context(), &runtime.SecurityClaims{UserID: "anon", Permissions: []runtime.Permission{runtime.ReadObjects}})
	noAccess := auth.WithClaims(t.Context(), &runtime.SecurityClaims{UserID: "other", UserAttributes: map[string]any{"email": "other@example.com"}})
	report := &runtimev1.NotificationSample{Kind: runtimev1.NotificationKind_NOTIFICATION_KIND_REPORT, DisplayName: "Weekly spend"}

	// The preview is addressed to the caller and embeds the logo as a data URL
	res, err := srv.RenderNotificationTemplate(viewer, &runtimev1.RenderNotificationTemplateRequest{InstanceId: instanceID, Template: "acme", Sample: report})
	require.NoError(t, err)
	require.Equal(t, "Weekly spend for viewer@example.com · Acme project", res.Subject)
	require.Equal(t, "Acme Analytics", res.FromName)
	require.Equal(t, "support@acme.com", res.ReplyTo)
	require.Contains(t, res.Html, "Your <strong>Weekly spend</strong> report is ready.")
	require.Contains(t, res.Html, `src="data:image/png;base64,`)
	require.NotContains(t, res.Html, "cid:")
	require.Contains(t, res.Text, "Download CSV file: ")
	require.Len(t, res.Warnings, 2) // Guideline warnings of the template
	require.Contains(t, res.Warnings[0], `Set "brand.logo_alt"`)
	require.NotContains(t, res.Html, "file is attached")

	// A report whose file is attached says so, without a sample file
	attached := &runtimev1.NotificationSample{Kind: runtimev1.NotificationKind_NOTIFICATION_KIND_REPORT, DisplayName: "Weekly spend", ExportFormat: runtimev1.ExportFormat_EXPORT_FORMAT_XLSX, Attached: true}
	res, err = srv.RenderNotificationTemplate(viewer, &runtimev1.RenderNotificationTemplateRequest{InstanceId: instanceID, Template: "acme", Sample: attached})
	require.NoError(t, err)
	require.Contains(t, res.Html, "report is ready. The Excel file is attached.")
	res, err = srv.RenderNotificationTemplate(viewer, &runtimev1.RenderNotificationTemplateRequest{InstanceId: instanceID, Sample: attached})
	require.NoError(t, err)
	require.Contains(t, res.Html, "The Excel file is attached.")

	// Alerts use the alert copy for each state
	res, err = srv.RenderNotificationTemplate(viewer, &runtimev1.RenderNotificationTemplateRequest{
		InstanceId: instanceID,
		Template:   "acme",
		Sample:     &runtimev1.NotificationSample{Kind: runtimev1.NotificationKind_NOTIFICATION_KIND_ALERT_RECOVERED, DisplayName: "Spend spike"},
	})
	require.NoError(t, err)
	require.Equal(t, "Fixed: Spend spike", res.Subject)

	// Without a template, the preview is Rill's standard email
	res, err = srv.RenderNotificationTemplate(noEmail, &runtimev1.RenderNotificationTemplateRequest{InstanceId: instanceID, Sample: report})
	require.NoError(t, err)
	require.Contains(t, res.Subject, "Weekly spend")
	require.Empty(t, res.FromName)
	require.Empty(t, res.Text)

	// Templates that don't exist or don't apply are errors, and so are bad sample values
	_, err = srv.RenderNotificationTemplate(viewer, &runtimev1.RenderNotificationTemplateRequest{InstanceId: instanceID, Template: "missing", Sample: report})
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = srv.RenderNotificationTemplate(viewer, &runtimev1.RenderNotificationTemplateRequest{InstanceId: instanceID, Template: "alerts_only", Sample: report})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	_, err = srv.RenderNotificationTemplate(viewer, &runtimev1.RenderNotificationTemplateRequest{
		InstanceId: instanceID,
		Sample:     &runtimev1.NotificationSample{Kind: runtimev1.NotificationKind_NOTIFICATION_KIND_REPORT, TimeZone: "Mars/Olympus"},
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	// A template with errors keeps rendering its last valid version, with a warning
	testruntime.PutFiles(t, rt, instanceID, map[string]string{
		"notification_templates/acme.yaml": `
type: notification_template
report:
  subject: "{{ .reprot.name }}"
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, instanceID)
	res, err = srv.RenderNotificationTemplate(viewer, &runtimev1.RenderNotificationTemplateRequest{InstanceId: instanceID, Template: "acme", Sample: report})
	require.NoError(t, err)
	require.Equal(t, "Weekly spend for viewer@example.com · Acme project", res.Subject)
	require.Contains(t, res.Warnings[0], "The template has errors, so notifications use its last valid version")
	require.Contains(t, res.Warnings[0], `unknown variable ".reprot.name"`)

	// Test emails go to the caller, who must have an email address
	sent, err := srv.SendTestNotification(viewer, &runtimev1.SendTestNotificationRequest{InstanceId: instanceID, Template: "acme", Sample: attached})
	require.NoError(t, err)
	require.Equal(t, "viewer@example.com", sent.ToEmail)
	emails := rt.Email.Sender.(*email.TestSender).Emails
	require.Len(t, emails, 1)
	require.Equal(t, "viewer@example.com", emails[0].ToEmail)
	// Like the emails of reports and alerts, test emails don't have the recipient's name
	require.Empty(t, emails[0].ToName)
	require.Equal(t, "Weekly spend for viewer@example.com · Acme project", emails[0].Subject)
	require.Equal(t, "Acme Analytics", emails[0].FromName)
	require.Len(t, emails[0].InlineImages, 1)
	require.Contains(t, emails[0].Body, "The Excel file is attached.")
	require.Empty(t, emails[0].Attachments)
	_, err = srv.SendTestNotification(noEmail, &runtimev1.SendTestNotificationRequest{InstanceId: instanceID, Template: "acme", Sample: report})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))

	// Both need access to the project's resources
	_, err = srv.RenderNotificationTemplate(noAccess, &runtimev1.RenderNotificationTemplateRequest{InstanceId: instanceID, Template: "acme", Sample: report})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = srv.SendTestNotification(noAccess, &runtimev1.SendTestNotificationRequest{InstanceId: instanceID, Template: "acme", Sample: report})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.Len(t, rt.Email.Sender.(*email.TestSender).Emails, 1)
}
