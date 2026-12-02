package reconcilers_test

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/email"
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

func TestNotificationTemplateEmails(t *testing.T) {
	report := func(name, template string) string {
		tmpl := ""
		if template != "" {
			tmpl = "  template: " + template + "\n"
		}
		return `
type: report
display_name: ` + name + `
refresh:
  cron: "0 9 * * 1"
  time_zone: America/New_York
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
    dimensions:
    - name: country
    measures:
    - name: total
export:
  format: csv
notify:
` + tmpl + `  email:
    recipients:
    - jane@example.com
annotations:
  admin_owner_user_id: owner
  web_open_mode: creator
  explore: e1
`
	}
	alert := func(name, template, recipient string) string {
		return `
type: alert
display_name: ` + name + `
refs:
- type: MetricsView
  name: mv1
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
    dimensions:
    - name: country
    measures:
    - name: total
    having:
      cond:
        op: OPERATION_GTE
        exprs:
        - ident: total
        - val: 1
notify:
  template: ` + template + `
  email:
    recipients:
    - ` + recipient + `
annotations:
  web_open_path: /explore/e1
`
	}

	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		AdminService: &templateAdmin{
			creatorModeAdmin: creatorModeAdmin{userAttrs: map[string]map[string]any{"owner": {"domain": "example.com"}}},
		},
		Files: map[string]string{
			"rill.yaml": "reports:\n  notify:\n    template: acme\n",
			"models/bar.sql": `
SELECT * FROM (VALUES ('2024-01-01T00:00:00Z'::TIMESTAMP, 'Denmark')) AS t(__time, country)
`,
			"metrics/mv1.yaml": `
version: 1
type: metrics_view
model: bar
timeseries: __time
dimensions:
- column: country
measures:
- name: total
  expression: count(*)
`,
			"explores/e1.yaml": `
type: explore
display_name: Spend dashboard
metrics_view: mv1
`,
			"public/logo.png": string(testPNG(t, 320, 96)),
			"notification_templates/acme.yaml": `
type: notification_template
sender:
  from_name: Acme Analytics
  reply_to: support@acme.com
brand:
  logo: public/logo.png
  logo_alt: Acme
  colors:
    primary: "#0F766E"
  footer: Acme Media · 500 Market St
report:
  subject: "{{ .report.name }} for {{ .dashboard.name }} · {{ .run_date }}"
  body: Your **{{ .report.name }}** report is ready.
  buttons:
    download: Download {{ .report.format }}
alert:
  subject: "[Alert] {{ .alert.name }}"
`,
			// Never valid, since the subject uses an unknown variable
			"notification_templates/broken.yaml": `
type: notification_template
report:
  subject: "{{ .reprot.name }}"
`,
			// Uses the rill.yaml default
			"reports/r1.yaml": report("Weekly spend", ""),
			// Falls back to the default
			"reports/r2.yaml": report("Broken template", "broken"),
			"reports/r3.yaml": report("Missing template", "missing"),
			// Alerts have no default, so a missing template falls back to the standard email
			"alerts/a1.yaml": alert("Spend spike", "acme", "ops@example.com"),
			"alerts/a2.yaml": alert("Plain alert", "missing", "ops2@example.com"),
		},
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileErrorContains(t, rt, id, runtime.ResourceKindNotificationTemplate, "broken", `unknown variable ".reprot.name"`)

	for _, name := range []string{"r1", "r2", "r3"} {
		testruntime.RefreshAndWait(t, rt, id, &runtimev1.ResourceName{Kind: runtime.ResourceKindReport, Name: name})
	}
	reportWarnings := func(name string) []string {
		r := testruntime.GetResource(t, rt, id, runtime.ResourceKindReport, name)
		require.Len(t, r.GetReport().State.ExecutionHistory, 1)
		require.Empty(t, r.GetReport().State.ExecutionHistory[0].ErrorMessage)
		return r.GetReport().State.ExecutionHistory[0].Warnings
	}
	require.Empty(t, reportWarnings("r1"))
	require.Equal(t, []string{`The notification template "broken" has errors and no valid version, so the emails used the default template "acme".`}, reportWarnings("r2"))
	require.Equal(t, []string{`The notification template "missing" doesn't exist, so the emails used the default template "acme".`}, reportWarnings("r3"))
	alertWarnings := func(name string) []string {
		a := testruntime.GetResource(t, rt, id, runtime.ResourceKindAlert, name)
		require.NotEmpty(t, a.GetAlert().State.ExecutionHistory)
		require.Equal(t, runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL, a.GetAlert().State.ExecutionHistory[0].Result.Status)
		return a.GetAlert().State.ExecutionHistory[0].Result.Warnings
	}
	require.Empty(t, alertWarnings("a1"))
	require.Equal(t, []string{`The notification template "missing" doesn't exist, so the emails used Rill's standard design.`}, alertWarnings("a2"))

	emails := map[string]email.TestEmail{}
	for _, e := range rt.Email.Sender.(*email.TestSender).Emails {
		key := e.ToEmail
		if e.ToEmail == "jane@example.com" {
			key = strings.Fields(e.Subject)[0] // Weekly, Broken or Missing
		}
		emails[key] = e
	}
	require.Len(t, emails, 5)

	// Reports are sent with the template's sender name, logo, colors and copy, with the run date in the report's time zone
	ny, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	r1 := emails["Weekly"]
	require.Regexp(t, `^Weekly spend for Spend dashboard · [A-Z][a-z]+ \d{1,2}, \d{4}$`, r1.Subject)
	require.Contains(t, []string{time.Now().In(ny).Format("January 2, 2006"), time.Now().Add(-time.Minute).In(ny).Format("January 2, 2006")}, strings.SplitN(r1.Subject, " · ", 2)[1])
	require.Equal(t, "Acme Analytics", r1.FromName)
	require.Equal(t, "support@acme.com", r1.ReplyTo)
	require.Len(t, r1.InlineImages, 1)
	require.Equal(t, "image/png", r1.InlineImages[0].ContentType)
	require.Contains(t, r1.Body, `src="cid:logo"`)
	require.Contains(t, r1.Body, "Your <strong>Weekly spend</strong> report is ready.")
	require.Contains(t, r1.Body, "Download CSV")
	require.Contains(t, r1.Body, "#0f766e")
	require.Contains(t, r1.Body, "Acme Media · 500 Market St")
	require.Contains(t, r1.Text, "Your Weekly spend report is ready.")
	require.Contains(t, r1.Text, "Unsubscribe: https://example.com/unsubscribe")
	for _, key := range []string{"Broken", "Missing"} {
		require.Equal(t, "Acme Analytics", emails[key].FromName, key)
	}

	// Alerts use the template's alert copy, or the standard email
	a1 := emails["ops@example.com"]
	require.Equal(t, "[Alert] Spend spike", a1.Subject)
	require.Equal(t, "Acme Analytics", a1.FromName)
	require.Contains(t, a1.Body, "Your alert triggered on <strong>")
	require.Contains(t, a1.Text, "Country: Denmark")
	a2 := emails["ops2@example.com"]
	require.True(t, strings.HasPrefix(a2.Subject, "Plain alert ("), a2.Subject)
	require.Empty(t, a2.FromName)
	require.Empty(t, a2.Text)
}

// templateAdmin is an admin service for reports and alerts in creator mode.
type templateAdmin struct {
	creatorModeAdmin
	alertAdmin alertAdmin
}

func (a *templateAdmin) GetAlertMetadata(ctx context.Context, alertName, ownerID string, emailRecipients []string, anonRecipients bool, annotations map[string]string, queryForUserID, queryForUserEmail string) (*drivers.AlertMetadata, error) {
	return a.alertAdmin.GetAlertMetadata(ctx, alertName, ownerID, emailRecipients, anonRecipients, annotations, queryForUserID, queryForUserEmail)
}

// testPNG returns a PNG image of the given size.
func testPNG(t *testing.T, width, height int) []byte {
	buf := &bytes.Buffer{}
	require.NoError(t, png.Encode(buf, image.NewRGBA(image.Rect(0, 0, width, height))))
	return buf.Bytes()
}
