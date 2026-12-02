package parser

import (
	"context"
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
}
