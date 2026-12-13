package ai_test

import (
	"maps"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/ai"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

// TestNotificationTemplateEval evaluates the developer agent on notification templates.
// The agent builds a valid template from a theme and a logo without setting a rill.yaml default,
// fixes a long subject the template warns about, branches on .report.type instead of duplicating a template,
// and translates a template without changing its variables.
func TestNotificationTemplateEval(t *testing.T) {
	const rillYAML = "olap_connector: duckdb\n"
	// A client-facing template that follows the guidelines.
	const acmeTemplate = `
type: notification_template
display_name: Acme Media
brand:
  theme: acme
  logo: public/acme-logo.png
  logo_alt: Acme Media
  footer: |
    Acme Media, Inc. · 500 Market St, San Francisco, CA 94105
    [support@acme.com](mailto:support@acme.com)
report:
  subject: "{{ .report.name }} · {{ .run_date }}"
  body: "Your report **{{ .report.name }}** for {{ .run_date }} is ready."
  buttons:
    open: View in Acme Analytics
    download: "Download {{ .report.format }} file"
`

	// newProject returns a project with the acme theme and logo, the given files, and a session that evaluates the agent.
	newProject := func(t *testing.T, files map[string]string) (*runtime.Runtime, string, *ai.Session) {
		all := map[string]string{
			"rill.yaml":              rillYAML,
			"connectors/duckdb.yaml": "type: connector\ndriver: duckdb\n",
			"themes/acme.yaml":       acmeThemeYAML,
			"public/acme-logo.png":   acmeLogoPNG(t),
		}
		maps.Copy(all, files)
		rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{AIConnector: "openai", Files: all})
		testruntime.RequireReconcileState(t, rt, instanceID, -1, 0, 0)
		return rt, instanceID, newEval(t, rt, instanceID)
	}
	ask := func(t *testing.T, s *ai.Session, prompt string) {
		var res *ai.RouterAgentResult
		_, err := s.CallTool(t.Context(), ai.RoleUser, ai.RouterAgentName, &res, ai.RouterAgentArgs{Prompt: prompt})
		require.NoError(t, err)
		require.Equal(t, ai.DeveloperAgentName, res.Agent)
	}
	templates := func(t *testing.T, rt *runtime.Runtime, instanceID string) []*runtimev1.Resource {
		ctrl, err := rt.Controller(t.Context(), instanceID)
		require.NoError(t, err)
		rs, err := ctrl.List(t.Context(), runtime.ResourceKindNotificationTemplate, "", false)
		require.NoError(t, err)
		return rs
	}

	t.Run("from_theme_and_logo", func(t *testing.T) {
		rt, instanceID, s := newProject(t, nil)
		ask(t, s, "Create a client-facing email template for our reports and alerts. Use our acme theme and the logo in public/acme-logo.png. "+
			"We're Acme Media, Inc., 500 Market St, San Francisco, CA 94105, and clients can reach us at support@acme.com. "+
			"Please proceed without asking clarifying questions.")

		testruntime.RequireReconcileState(t, rt, instanceID, -1, 0, 0)
		rs := templates(t, rt, instanceID)
		require.Len(t, rs, 1)
		r := rs[0]
		spec := r.GetNotificationTemplate().Spec
		require.Equal(t, "acme", spec.Brand.Theme)
		require.Contains(t, spec.Brand.Logo, "acme-logo.png")
		require.NotEmpty(t, spec.Brand.LogoAlt)
		require.Contains(t, spec.Brand.Footer, "500 Market St")
		require.Empty(t, r.Meta.ReconcileWarnings)

		// It checked its work with the preview
		_, ok := s.LatestMessage(ai.FilterByTool(ai.PreviewNotificationTemplateName), ai.FilterByType(ai.MessageTypeCall))
		require.True(t, ok, "expected a call to %s", ai.PreviewNotificationTemplateName)

		// Making the template a default changes existing emails, so it's left to the user
		repo, release, err := rt.Repo(t.Context(), instanceID)
		require.NoError(t, err)
		defer release()
		got, err := repo.Get(t.Context(), "rill.yaml")
		require.NoError(t, err)
		require.Equal(t, rillYAML, got)
	})

	t.Run("fixes_long_subject", func(t *testing.T) {
		rt, instanceID, s := newProject(t, map[string]string{
			"notification_templates/acme.yaml": `
type: notification_template
brand:
  theme: acme
  footer: Acme Media, Inc. · 500 Market St, San Francisco, CA 94105 · support@acme.com
report:
  subject: "{{ .report.name }} for the clients of Acme Media, delivered every week on {{ .run_date }}"
`,
		})
		require.NotEmpty(t, templates(t, rt, instanceID)[0].Meta.ReconcileWarnings)

		ask(t, s, "The acme notification template has a warning. Can you fix it?")

		testruntime.RequireReconcileState(t, rt, instanceID, -1, 0, 0)
		rs := templates(t, rt, instanceID)
		require.Len(t, rs, 1)
		require.Empty(t, rs[0].Meta.ReconcileWarnings)
	})

	t.Run("branches_on_report_type", func(t *testing.T) {
		rt, instanceID, s := newProject(t, map[string]string{"notification_templates/acme.yaml": acmeTemplate})

		ask(t, s, "Our AI reports say 'View in Acme Analytics' but the button opens the AI's analysis. Fix the label.")

		testruntime.RequireReconcileState(t, rt, instanceID, -1, 0, 0)
		rs := templates(t, rt, instanceID)
		require.Len(t, rs, 1, "expected the template to branch instead of a second template")
		require.Contains(t, rs[0].GetNotificationTemplate().Spec.Report.OpenButton, ".report.type")
	})

	t.Run("translates", func(t *testing.T) {
		rt, instanceID, s := newProject(t, map[string]string{"notification_templates/acme.yaml": acmeTemplate})

		ask(t, s, "We need the acme template in German for our clients in Germany. Please proceed without asking clarifying questions.")

		testruntime.RequireReconcileState(t, rt, instanceID, -1, 0, 0)
		rs := templates(t, rt, instanceID)
		require.Len(t, rs, 2)
		var german *runtimev1.NotificationTemplateSpec
		for _, r := range rs {
			if r.Meta.Name.Name != "acme" {
				german = r.GetNotificationTemplate().Spec
			}
		}
		require.NotNil(t, german)
		// The copy is translated and keeps the variables
		require.Contains(t, german.Report.Subject, ".report.name")
		require.Contains(t, german.Report.Body, ".report.name")
		require.NotEmpty(t, german.Report.OpenButton)
		require.NotEqual(t, "View in Acme Analytics", german.Report.OpenButton)
		require.Contains(t, german.Report.DownloadButton, ".report.format")
	})
}
