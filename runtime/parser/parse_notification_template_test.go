package parser

import (
	"context"
	"strings"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
)

func TestNotificationTemplate(t *testing.T) {
	cases := []struct {
		name      string
		yaml      string
		wantSpec  *runtimev1.NotificationTemplateSpec
		wantRefs  []ResourceName
		wantError string
	}{
		{
			name: "full",
			yaml: `
type: notification_template
display_name: Acme Media
description: Client-facing design
applies_to: [reports, alerts]
sender:
  connector: acme_smtp
  from_name: Acme Analytics
  reply_to: support@acme.com
brand:
  logo: public/acme.png
  logo_alt: Acme Media
  logo_link: https://acme.com
  theme: acme
  colors:
    primary: "#0F766E"
    header: "#FFF"
  footer: Acme Media · 500 Market St
report:
  subject: "{{ .report.name }} · {{ .run_date }}"
  title: Your report
  body: Your **{{ .report.name }}** report is ready.
  buttons:
    open: View in Acme Analytics
    download: Download {{ .report.format }}
alert:
  subject: "{{ if .alert.recovered }}Resolved: {{ end }}{{ .alert.name }}"
  buttons:
    open: Investigate
slack:
  username: Acme Analytics
  icon_url: https://acme.com/icon.png
allow_message: false
`,
			wantSpec: &runtimev1.NotificationTemplateSpec{
				DisplayName:      "Acme Media",
				Description:      "Client-facing design",
				AppliesToReports: true,
				AppliesToAlerts:  true,
				Sender:           &runtimev1.NotificationTemplateSender{Connector: "acme_smtp", FromName: "Acme Analytics", ReplyTo: "support@acme.com"},
				Brand: &runtimev1.NotificationTemplateBrand{
					Logo:         "public/acme.png",
					LogoAlt:      "Acme Media",
					LogoLink:     "https://acme.com",
					Theme:        "acme",
					PrimaryColor: "#0F766E",
					HeaderColor:  "#FFF",
					Footer:       "Acme Media · 500 Market St",
				},
				Report: &runtimev1.NotificationTemplateCopy{
					Subject:        "{{ .report.name }} · {{ .run_date }}",
					Title:          "Your report",
					Body:           "Your **{{ .report.name }}** report is ready.",
					OpenButton:     "View in Acme Analytics",
					DownloadButton: "Download {{ .report.format }}",
				},
				Alert: &runtimev1.NotificationTemplateCopy{
					Subject:    "{{ if .alert.recovered }}Resolved: {{ end }}{{ .alert.name }}",
					OpenButton: "Investigate",
				},
				Slack:        &runtimev1.NotificationTemplateSlack{Username: "Acme Analytics", IconUrl: "https://acme.com/icon.png"},
				AllowMessage: false,
			},
			wantRefs: []ResourceName{{Kind: ResourceKindTheme, Name: "acme"}},
		},
		{
			name: "minimal",
			yaml: `type: notification_template`,
			wantSpec: &runtimev1.NotificationTemplateSpec{
				DisplayName:      "T",
				AppliesToReports: true,
				AppliesToAlerts:  true,
				Sender:           &runtimev1.NotificationTemplateSender{},
				Brand:            &runtimev1.NotificationTemplateBrand{},
				Report:           &runtimev1.NotificationTemplateCopy{},
				Alert:            &runtimev1.NotificationTemplateCopy{},
				Slack:            &runtimev1.NotificationTemplateSlack{},
				AllowMessage:     true,
			},
		},
		{
			name: "alerts only",
			yaml: `
type: notification_template
applies_to: [alerts]
`,
			wantSpec: &runtimev1.NotificationTemplateSpec{
				DisplayName:     "T",
				AppliesToAlerts: true,
				Sender:          &runtimev1.NotificationTemplateSender{},
				Brand:           &runtimev1.NotificationTemplateBrand{},
				Report:          &runtimev1.NotificationTemplateCopy{},
				Alert:           &runtimev1.NotificationTemplateCopy{},
				Slack:           &runtimev1.NotificationTemplateSlack{},
				AllowMessage:    true,
			},
		},
		{
			name: "invalid applies_to",
			yaml: `
type: notification_template
applies_to: [dashboards]
`,
			wantError: `invalid value "dashboards" in "applies_to"`,
		},
		{
			name: "alert download button",
			yaml: `
type: notification_template
alert:
  buttons:
    download: Download
`,
			wantError: `alert notifications have no download button`,
		},
		{
			name: "unknown key",
			yaml: `
type: notification_template
brand:
  colour: "#fff"
`,
			wantError: `field colour not found`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			repo := makeRepo(t, map[string]string{
				`rill.yaml`:                     ``,
				`notification_templates/t.yaml`: tc.yaml,
			})
			p, err := Parse(ctx, repo, "", "", "duckdb", true)
			require.NoError(t, err)

			if tc.wantError != "" {
				requireResourcesAndErrors(t, p, nil, []*runtimev1.ParseError{{FilePath: "/notification_templates/t.yaml", Message: tc.wantError}})
				return
			}
			requireResourcesAndErrors(t, p, []*Resource{{
				Name:                     ResourceName{Kind: ResourceKindNotificationTemplate, Name: "t"},
				Paths:                    []string{"/notification_templates/t.yaml"},
				Refs:                     tc.wantRefs,
				NotificationTemplateSpec: tc.wantSpec,
			}}, nil)
		})
	}
}

func TestValidateNotificationCopy(t *testing.T) {
	report := []NotificationKind{NotificationKindReport}
	alert := []NotificationKind{NotificationKindAlert}
	both := []NotificationKind{NotificationKindReport, NotificationKindAlert}

	cases := []struct {
		tmpl    string
		kinds   []NotificationKind
		wantErr string
	}{
		{tmpl: `Weekly report`, kinds: report},
		{tmpl: `{{ .report.name }} · {{ date "Jan 2" .run_time }}`, kinds: report},
		{tmpl: `{{ if eq .report.type "ai" }}Read the analysis{{ else }}Open{{ end }}`, kinds: report},
		{tmpl: `{{ default "there" .recipient.name | title }}`, kinds: report},
		{tmpl: `{{ with .report }}{{ .name }}{{ end }}`, kinds: report},
		{tmpl: `{{ $.alert.name }}`, kinds: alert},
		{tmpl: `{{ .project.name }}`, kinds: both},
		{tmpl: `{{ .report.name }}`, kinds: both},
		{tmpl: `{{ .alert.name }}`, kinds: report, wantErr: `unknown variable ".alert.name" in report copy`},
		{tmpl: `{{ .report.nam }}`, kinds: report, wantErr: `unknown variable ".report.nam"`},
		{tmpl: `{{ .report.name.first }}`, kinds: report, wantErr: `unknown variable ".report.name.first"`},
		{tmpl: `{{ .env.password }}`, kinds: report, wantErr: `can't use project variables (".env.password")`},
		{tmpl: `{{ . }}`, kinds: report, wantErr: `can't use the full template data (".")`},
		{tmpl: `{{ $ }}`, kinds: report, wantErr: `can't use the full template data ("$")`},
		{tmpl: `{{ with .report }}{{ $.env.x }}{{ end }}`, kinds: report, wantErr: `can't use project variables`},
		{tmpl: `{{ env "HOME" }}`, kinds: report, wantErr: `function "env" not defined`},
		{tmpl: `{{ define "x" }}hi{{ end }}`, kinds: report, wantErr: `can't define templates`},
		{tmpl: `{{ .report.name`, kinds: report, wantErr: `unclosed action`},
	}
	for _, tc := range cases {
		t.Run(tc.tmpl, func(t *testing.T) {
			err := ValidateNotificationCopy(tc.tmpl, tc.kinds...)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestResolveNotificationCopy(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	data := &NotificationCopyData{
		Kind:           NotificationKindReport,
		Report:         NotificationCopyReport{Name: "Spend *weekly* [x](https://evil.com)", Type: "export", Format: "CSV"},
		RunTime:        time.Date(2026, 12, 1, 9, 0, 0, 0, ny),
		RecipientEmail: "jane_doe@example.com",
	}

	cases := []struct {
		tmpl     string
		markdown bool
		want     string
	}{
		{tmpl: `{{ .report.name }} · {{ .run_date }}`, want: "Spend *weekly* [x](https://evil.com) · December 1, 2026"},
		{tmpl: `Your **{{ .report.name }}** report`, markdown: true, want: `Your **Spend \*weekly\* \[x\](https://evil.com)** report`},
		{tmpl: `{{ date "Mon 15:04 MST" .run_time }}`, want: "Tue 09:00 EST"},
		{tmpl: `Download {{ .report.format }}{{ if .report.attached }} (attached){{ end }}`, want: "Download CSV"},
		{tmpl: `Hi {{ default "there" .recipient.name }}`, want: "Hi there"},
		{tmpl: `{{ .recipient.email }}`, markdown: true, want: `jane\_doe@example.com`},
		{tmpl: `{{ .message }}`, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.tmpl, func(t *testing.T) {
			got, err := ResolveNotificationCopy(tc.tmpl, data, tc.markdown)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}

	_, err = ResolveNotificationCopy(`{{ date "Jan 2" .run_date }}`, data, false)
	require.ErrorContains(t, err, "wrong type")

	// Values can't start list items or paragraphs
	require.Equal(t, `\- Q4 plan next`, EscapeNotificationMarkdown("- Q4 plan\nnext"))
}

func TestNotifyTemplate(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: `
reports:
  notify:
    template: acme
alerts:
  notify:
    template: acme_internal
`,
		`notification_templates/acme.yaml`: `
type: notification_template
`,
		`notification_templates/acme_internal.yaml`: `
type: notification_template
applies_to: [alerts]
`,
		// Inherits the default template and keeps its own recipients
		`reports/r1.yaml`: `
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
  email:
    recipients:
      - jane@example.com
`,
		// Overrides the default template and adds a message
		`reports/r2.yaml`: `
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
  template: other
  message: Numbers for the Monday sync.
  email:
    recipients:
      - jane@example.com
`,
		// The message is too long
		`reports/r3.yaml`: `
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
  message: ` + strings.Repeat("x", NotifyMessageMaxChars+1) + `
  email:
    recipients:
      - jane@example.com
`,
		`alerts/a1.yaml`: `
type: alert
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
notify:
  message: Ping the on-call channel.
  slack:
    channels:
      - alerts
`,
	})

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Len(t, p.Errors, 1)
	require.Equal(t, "/reports/r3.yaml", p.Errors[0].FilePath)
	require.Contains(t, p.Errors[0].Message, `"notify.message" is 1001 characters; it can be at most 1000`)

	get := func(kind ResourceKind, name string) *Resource {
		r, ok := p.Resources[ResourceName{Kind: kind, Name: name}.Normalized()]
		require.True(t, ok, "missing %s %q", kind, name)
		return r
	}

	r1 := get(ResourceKindReport, "r1").ReportSpec
	require.Equal(t, "acme", r1.NotifyTemplate)
	require.Empty(t, r1.NotifyMessage)
	require.Len(t, r1.Notifiers, 1)
	require.Equal(t, []any{"jane@example.com"}, r1.Notifiers[0].Properties.AsMap()["recipients"])

	r2 := get(ResourceKindReport, "r2").ReportSpec
	require.Equal(t, "other", r2.NotifyTemplate)
	require.Equal(t, "Numbers for the Monday sync.", r2.NotifyMessage)

	a1 := get(ResourceKindAlert, "a1").AlertSpec
	require.Equal(t, "acme_internal", a1.NotifyTemplate)
	require.Equal(t, "Ping the on-call channel.", a1.NotifyMessage)

	acme := get(ResourceKindNotificationTemplate, "acme").NotificationTemplateSpec
	require.True(t, acme.DefaultForReports)
	require.False(t, acme.DefaultForAlerts)
	internal := get(ResourceKindNotificationTemplate, "acme_internal").NotificationTemplateSpec
	require.False(t, internal.DefaultForReports)
	require.True(t, internal.DefaultForAlerts)
}

func TestDefaultNotificationTemplateWarnings(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: `
reports:
  notify:
    template: acme
alerts:
  notify:
    template: reports_only
`,
		`notification_templates/reports_only.yaml`: `
type: notification_template
applies_to: [reports]
`,
	})

	warnings := func(p *Parser) []string {
		var res []string
		for _, e := range p.Errors {
			require.True(t, e.Warning, e.Message)
			require.Equal(t, "/rill.yaml", e.FilePath)
			res = append(res, e.Message)
		}
		return res
	}
	missing := `"reports.notify.template": there's no notification template named "acme", so reports use Rill's standard design`
	wrongKind := `"alerts.notify.template": notification template "reports_only" doesn't apply to alerts, so alerts use Rill's standard design`

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{missing, wrongKind}, warnings(p))

	// Adding the missing template doesn't reparse rill.yaml, but clears its warning
	putRepo(t, repo, map[string]string{`notification_templates/acme.yaml`: `type: notification_template`})
	_, err = p.Reparse(ctx, []string{"/notification_templates/acme.yaml"})
	require.NoError(t, err)
	require.Equal(t, []string{wrongKind}, warnings(p))

	// Deleting it brings the warning back
	deleteRepo(t, repo, `notification_templates/acme.yaml`)
	_, err = p.Reparse(ctx, []string{"/notification_templates/acme.yaml"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{missing, wrongKind}, warnings(p))
}

func TestDefaultNotificationCopy(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	runTime := time.Date(2026, 12, 1, 9, 0, 0, 0, ny)

	report := DefaultNotificationCopy(NotificationKindReport)
	for _, c := range []string{report.Subject, report.Title, report.Body, report.OpenButton, report.DownloadButton} {
		require.NoError(t, ValidateNotificationCopy(c, NotificationKindReport), c)
	}
	data := &NotificationCopyData{Kind: NotificationKindReport, Report: NotificationCopyReport{Name: "Weekly spend", Type: "ai"}, RunTime: runTime}
	require.Equal(t, "Weekly spend · December 1, 2026", must(ResolveNotificationCopy(report.Subject, data, false)))
	require.Equal(t, "View full analysis", must(ResolveNotificationCopy(report.OpenButton, data, false)))

	alert := DefaultNotificationCopy(NotificationKindAlert)
	for _, c := range []string{alert.Subject, alert.Title, alert.Body, alert.OpenButton} {
		require.NoError(t, ValidateNotificationCopy(c, NotificationKindAlert), c)
	}
	data = &NotificationCopyData{Kind: NotificationKindAlert, Alert: NotificationCopyAlert{Name: "Spend spike", Recovered: true}, RunTime: runTime}
	require.Equal(t, "Recovered: Spend spike", must(ResolveNotificationCopy(alert.Subject, data, false)))
	require.Equal(t, "The alert recovered on **December 1, 2026 at 09:00 EST**.", must(ResolveNotificationCopy(alert.Body, data, true)))
}
