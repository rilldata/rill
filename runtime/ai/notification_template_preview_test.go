package ai_test

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"regexp"
	"strings"
	"testing"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/ai"
	"github.com/rilldata/rill/runtime/ai/instructions"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

func TestPreviewNotificationTemplate(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"themes/acme.yaml": acmeThemeYAML,
			// Alerts only, with the state in brackets
			"notification_templates/internal.yaml": `
type: notification_template
applies_to: [alerts]
sender:
  from_name: Acme Data Team
brand:
  theme: acme
alert:
  subject: "[{{ if .alert.recovered }}Resolved{{ else if .alert.failed }}Error{{ else }}Alert{{ end }}] {{ .alert.name }}"
`,
			// Reports and alerts, with a long report subject and no footer
			"notification_templates/client.yaml": `
type: notification_template
brand:
  theme: acme
report:
  subject: "{{ .report.name }} for Acme Media's clients, sent every week on {{ .run_date }}"
  buttons:
    open: '{{ if eq .report.type "ai" }}Read the full analysis{{ else }}View in Acme Analytics{{ end }}'
`,
			"notification_templates/broken.yaml": `
type: notification_template
report:
  subject: "{{ .report.title }}"
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 5, 1, 0)
	s := newSession(t, rt, instanceID)

	preview := func(name string) (*ai.PreviewNotificationTemplateResult, error) {
		var res *ai.PreviewNotificationTemplateResult
		_, err := s.CallTool(t.Context(), ai.RoleUser, ai.PreviewNotificationTemplateName, &res, &ai.PreviewNotificationTemplateArgs{Name: name})
		return res, err
	}

	// An alerts-only template renders every alert state, and no reports
	res, err := preview("internal")
	require.NoError(t, err)
	subjects := make(map[string]string)
	for _, e := range res.Emails {
		subjects[e.Notification] = e.Subject
		require.Equal(t, "Acme Data Team", e.FromName)
	}
	require.Equal(t, map[string]string{
		"alert":           "[Alert] Spend above daily budget",
		"ai_alert":        "[Alert] Spend above daily budget",
		"alert_recovered": "[Resolved] Spend above daily budget",
		"alert_error":     "[Error] Spend above daily budget",
	}, subjects)
	require.Empty(t, res.Warnings)

	// The text shows the copy of each report type, and the warnings name the guidelines the template doesn't follow
	res, err = preview("client")
	require.NoError(t, err)
	texts := make(map[string]string)
	for _, e := range res.Emails {
		texts[e.Notification] = e.Text
	}
	require.Contains(t, texts["report"], "View in Acme Analytics")
	require.Contains(t, texts["ai_report"], "Read the full analysis")
	require.Contains(t, texts, "alert_recovered")
	require.Len(t, res.Warnings, 2)
	require.Contains(t, res.Warnings[0], "The report subject is")
	require.Contains(t, res.Warnings[1], `set "brand.footer"`)

	// Templates with errors aren't previewed, since they keep sending their last valid version
	_, err = preview("broken")
	require.ErrorContains(t, err, `notification template "broken" has errors`)
	require.ErrorContains(t, err, `unknown variable ".report.title"`)

	_, err = preview("acme")
	require.ErrorContains(t, err, `notification template "acme" not found: the project's templates are broken, client, internal`)
}

// TestNotificationTemplateInstructionExamples checks that the templates in the developer agent's instructions are valid and follow the guidelines.
func TestNotificationTemplateInstructionExamples(t *testing.T) {
	inst, err := instructions.Load("resources/notification_template.md", instructions.Options{})
	require.NoError(t, err)

	// The examples use the project's acme theme and logo.
	files := map[string]string{
		"themes/acme.yaml":     acmeThemeYAML,
		"public/acme-logo.png": acmeLogoPNG(t),
	}
	blocks := regexp.MustCompile("(?s)```yaml\n(.*?)```").FindAllStringSubmatch(inst.Body, -1)
	var n int
	for _, b := range blocks {
		if strings.Contains(b[1], "type: notification_template") {
			n++
			files[fmt.Sprintf("notification_templates/example_%d.yaml", n)] = b[1]
		}
	}
	require.Equal(t, 4, n, "the format reference and three examples")

	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{Files: files})
	testruntime.RequireReconcileState(t, rt, instanceID, n+2, 0, 0)

	ctrl, err := rt.Controller(t.Context(), instanceID)
	require.NoError(t, err)
	templates, err := ctrl.List(t.Context(), runtime.ResourceKindNotificationTemplate, "", false)
	require.NoError(t, err)
	for _, r := range templates {
		require.Empty(t, r.Meta.ReconcileWarnings, "warnings of %s", r.Meta.FilePaths)
	}
}

// acmeThemeYAML is a theme that the notification templates of tests use for their colors.
const acmeThemeYAML = "type: theme\nlight:\n  primary: \"#0F766E\"\n"

// acmeLogoPNG returns a PNG logo of the size that notification templates recommend, as the contents of a project file.
func acmeLogoPNG(t *testing.T) string {
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 320, 96))))
	return buf.String()
}
