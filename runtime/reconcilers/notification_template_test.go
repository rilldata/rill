package reconcilers_test

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

func TestNotificationTemplate(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"themes/acme.yaml": `
type: theme
light:
  primary: "#0F766E"
`,
			"public/logo.png": string(testPNG(t, 320, 96)),
			"public/logo.svg": `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"></svg>`,
			"notification_templates/acme.yaml": `
type: notification_template
brand:
  logo: public/logo.png
  logo_alt: Acme
  theme: acme
  footer: Acme Media · 500 Market St
report:
  subject: "{{ .report.name }} · {{ .run_date }}"
`,
		},
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 3, 0, 0)

	// The valid spec has the theme's primary color, and the template follows the guidelines.
	res := testruntime.GetResource(t, rt, id, runtime.ResourceKindNotificationTemplate, "acme")
	valid := res.GetNotificationTemplate().State.ValidSpec
	require.NotNil(t, valid)
	require.Equal(t, "#0f766e", valid.Brand.PrimaryColor)
	require.Equal(t, "public/logo.png", valid.Brand.Logo)
	require.Empty(t, res.Meta.ReconcileWarnings)

	// An edit with errors keeps the last valid spec.
	testruntime.PutFiles(t, rt, id, map[string]string{
		"notification_templates/acme.yaml": `
type: notification_template
brand:
  logo: public/logo.svg
  theme: acme
report:
  subject: "{{ .reprot.name }}"
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	res = testruntime.GetResource(t, rt, id, runtime.ResourceKindNotificationTemplate, "acme")
	require.Contains(t, res.Meta.ReconcileError, "logos must be PNG, JPG or GIF")
	require.Contains(t, res.Meta.ReconcileError, `unknown variable ".reprot.name"`)
	valid = res.GetNotificationTemplate().State.ValidSpec
	require.NotNil(t, valid)
	require.Equal(t, "public/logo.png", valid.Brand.Logo)
	require.Equal(t, "{{ .report.name }} · {{ .run_date }}", valid.Report.Subject)

	// Missing and oversized logos are errors.
	testruntime.PutFiles(t, rt, id, map[string]string{
		"public/big.png": string(testPNG(t, 8, 8)) + strings.Repeat("x", 210*1024),
		"notification_templates/missing.yaml": `
type: notification_template
brand:
  logo: public/missing.png
`,
		"notification_templates/big.yaml": `
type: notification_template
brand:
  logo: public/big.png
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileErrorContains(t, rt, id, runtime.ResourceKindNotificationTemplate, "missing", "logo file not found")
	testruntime.RequireReconcileErrorContains(t, rt, id, runtime.ResourceKindNotificationTemplate, "big", "logos can be at most 200 KB")
	require.Nil(t, testruntime.GetResource(t, rt, id, runtime.ResourceKindNotificationTemplate, "missing").GetNotificationTemplate().State.ValidSpec)

	// Guideline problems are warnings, not errors.
	testruntime.PutFiles(t, rt, id, map[string]string{
		"notification_templates/warnings.yaml": `
type: notification_template
brand:
  logo: https://acme.com/logo.png
  colors:
    primary: "#FFFF00"
report:
  subject: "{{ .report.name }} for {{ .dashboard.name }} in {{ .project.name }} on {{ .run_date }}"
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	res = testruntime.GetResource(t, rt, id, runtime.ResourceKindNotificationTemplate, "warnings")
	require.Empty(t, res.Meta.ReconcileError)
	require.NotNil(t, res.GetNotificationTemplate().State.ValidSpec)
	warnings := strings.Join(res.Meta.ReconcileWarnings, "\n")
	require.Contains(t, warnings, "The report subject is")
	require.Contains(t, warnings, `Set "brand.logo_alt"`)
	require.Contains(t, warnings, `set "brand.footer"`)
	require.Contains(t, warnings, "The primary color has a contrast of")
}

func TestNotifyTemplateKind(t *testing.T) {
	report := func(template, annotations string) string {
		return `
type: report
refresh:
  cron: "0 9 * * 1"
query:
  name: MetricsViewToplist
  args:
    metrics_view: mv1
export:
  format: csv
notify:
  template: ` + template + `
  email:
    recipients:
      - jane@example.com
` + annotations
	}
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"notification_templates/alerts_only.yaml": `
type: notification_template
applies_to: [alerts]
`,
			"notification_templates/reports_only.yaml": `
type: notification_template
applies_to: [reports]
`,
			// A project file that uses a template for the wrong kind is an error
			"reports/r1.yaml": report("alerts_only", ""),
			// Reports created in Rill Cloud aren't checked
			"reports/r2.yaml": report("alerts_only", "annotations:\n  admin_managed: \"true\"\n"),
			// A template that applies, or doesn't exist, is fine
			"reports/r3.yaml": report("reports_only", ""),
			"reports/r4.yaml": report("deleted", ""),
			"alerts/a1.yaml": `
type: alert
refresh:
  cron: "0 9 * * 1"
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
notify:
  template: reports_only
  email:
    recipients:
      - jane@example.com
`,
		},
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileErrorContains(t, rt, id, runtime.ResourceKindReport, "r1", `notification template "alerts_only" doesn't apply to reports`)
	testruntime.RequireReconcileErrorContains(t, rt, id, runtime.ResourceKindAlert, "a1", `notification template "reports_only" doesn't apply to alerts`)
	for _, name := range []string{"r2", "r3", "r4"} {
		require.Empty(t, testruntime.GetResource(t, rt, id, runtime.ResourceKindReport, name).Meta.ReconcileError, name)
	}
}

// testPNG returns a PNG image of the given size.
func testPNG(t *testing.T, width, height int) []byte {
	buf := &bytes.Buffer{}
	require.NoError(t, png.Encode(buf, image.NewRGBA(image.Rect(0, 0, width, height))))
	return buf.Bytes()
}
