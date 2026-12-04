package email

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
)

var updateGolden = flag.Bool("update", false, "update the golden files of branded emails")

// TestBranded checks the HTML and plain-text versions of branded emails against golden files in testdata/branded.
// Run with -update to rewrite them after changing the layouts.
func TestBranded(t *testing.T) {
	newTemplate := func(subject, body string) *Template {
		return &Template{
			FromName: "Acme Analytics",
			ReplyTo:  "support@acme.com",
			Logo: &Logo{
				Image:  &InlineImage{ContentID: "logo", Filename: "logo.png", ContentType: "image/png", Data: []byte("png")},
				Alt:    "Acme Media",
				Link:   "https://acme.com",
				Width:  320,
				Height: 96,
			},
			PrimaryColor:   "#0F766E",
			HeaderColor:    "#0F766E",
			Subject:        subject,
			Body:           body,
			OpenButton:     "View in Acme Analytics",
			DownloadButton: "Download CSV",
			Footer:         "Acme Media · 500 Market St, San Francisco, CA\n[Privacy](https://acme.com/privacy) · [Support](mailto:support@acme.com)",
			ScheduledBy:    "Dana Lee",
		}
	}
	reportTemplate := func() *Template {
		return newTemplate("Weekly spend · December 1, 2026", "Your **Weekly spend** report for December 1, 2026 is ready.\n\n- Pacing is on track\n- See [the pacing guide](https://acme.com/pacing)")
	}
	alertTemplate := func() *Template {
		return newTemplate("[Alert] Spend spike", "**Spend spike** triggered on December 1, 2026.")
	}
	runTime := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	csv := &Attachment{Filename: "weekly_spend.csv", ContentType: "text/csv", Data: []byte("campaign,spend\n")}

	reports := map[string]*ScheduledReport{
		"report_attached": {
			Template:        reportTemplate(),
			DisplayName:     "Weekly spend",
			ReportTime:      runTime,
			DownloadFormat:  "CSV",
			OpenLink:        "https://ui.rilldata.com/acme/spend/-/reports/weekly_spend/open",
			DownloadLink:    "https://ui.rilldata.com/acme/spend/-/reports/weekly_spend/export",
			EditLink:        "https://ui.rilldata.com/acme/spend/-/reports/weekly_spend",
			UnsubscribeLink: "https://ui.rilldata.com/acme/spend/-/reports/weekly_spend/unsubscribe",
			Attachment:      csv,
		},
		"report_too_large": {
			Template:           reportTemplate(),
			DisplayName:        "Weekly spend",
			ReportTime:         runTime,
			DownloadFormat:     "CSV",
			DownloadLink:       "https://ui.rilldata.com/acme/spend/-/reports/weekly_spend/export",
			UnsubscribeLink:    "https://ui.rilldata.com/acme/spend/-/reports/weekly_spend/unsubscribe",
			AttachmentTooLarge: true,
		},
		"report_ai_standard_copy": {
			Template:        &Template{},
			DisplayName:     "Daily insights",
			ReportTime:      runTime,
			OpenLink:        "https://ui.rilldata.com/acme/spend/-/ai/abc",
			UnsubscribeLink: "https://ui.rilldata.com/acme/spend/-/reports/daily_insights/unsubscribe",
			Summary:         "Spend rose 12% week over week.\nThe holiday campaigns drove most of it.",
		},
	}
	alerts := map[string]*AlertStatus{
		"alert_triggered_rows": {
			Template:          alertTemplate(),
			DisplayName:       "Spend spike",
			ExecutionTime:     runTime,
			Status:            runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL,
			FailColumns:       []string{"campaign", "spend"},
			FailRows:          [][]string{{"Holiday <sale>", "$12,000"}, {"Winter", "$9,500"}},
			FailRowsTruncated: true,
			OpenLink:          "https://ui.rilldata.com/acme/spend/-/alerts/spend_spike/open",
			EditLink:          "https://ui.rilldata.com/acme/spend/-/alerts/spend_spike",
			UnsubscribeLink:   "https://ui.rilldata.com/acme/spend/-/alerts/spend_spike/unsubscribe",
			Attachment:        csv,
		},
		"alert_triggered_one_row": {
			Template:        alertTemplate(),
			DisplayName:     "Spend spike",
			ExecutionTime:   runTime,
			Status:          runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL,
			FailColumns:     []string{"campaign", "spend"},
			FailRows:        [][]string{{"Holiday", "$12,000"}},
			OpenLink:        "https://ui.rilldata.com/acme/spend/-/alerts/spend_spike/open",
			UnsubscribeLink: "https://ui.rilldata.com/acme/spend/-/alerts/spend_spike/unsubscribe",
		},
		"alert_triggered_ai": {
			Template:        alertTemplate(),
			DisplayName:     "Spend spike",
			ExecutionTime:   runTime,
			Status:          runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL,
			Reason:          "Spend rose 40% against the previous four weeks.",
			OpenLink:        "https://ui.rilldata.com/acme/spend/-/ai/abc",
			UnsubscribeLink: "https://ui.rilldata.com/acme/spend/-/alerts/spend_spike/unsubscribe",
		},
		"alert_recovered": {
			// A logo at a URL, without a link or a known size
			Template: func() *Template {
				t := alertTemplate()
				t.Logo = &Logo{URL: "https://acme.com/logo.png", Alt: "Acme Media"}
				return t
			}(),
			DisplayName:     "Spend spike",
			ExecutionTime:   runTime,
			Status:          runtimev1.AssertionStatus_ASSERTION_STATUS_PASS,
			IsRecover:       true,
			OpenLink:        "https://ui.rilldata.com/acme/spend/-/alerts/spend_spike/open",
			UnsubscribeLink: "https://ui.rilldata.com/acme/spend/-/alerts/spend_spike/unsubscribe",
		},
		"alert_error_standard_copy": {
			Template:        &Template{},
			DisplayName:     "Spend spike",
			ExecutionTime:   runTime,
			Status:          runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR,
			ExecutionError:  "metrics view \"spend\" not found",
			OpenLink:        "https://ui.rilldata.com/acme/spend/-/alerts/spend_spike/open",
			EditLink:        "https://ui.rilldata.com/acme/spend/-/alerts/spend_spike",
			UnsubscribeLink: "https://ui.rilldata.com/acme/spend/-/alerts/spend_spike/unsubscribe",
		},
	}

	for name, opts := range reports {
		t.Run(name, func(t *testing.T) {
			sender := &TestSender{}
			opts.ToEmail = "jane@example.com"
			require.NoError(t, New(sender).SendScheduledReport(opts))
			require.Len(t, sender.Emails, 1)
			requireBrandedEmail(t, name, opts.Template, sender.Emails[0], opts.Attachment)
		})
	}
	for name, opts := range alerts {
		t.Run(name, func(t *testing.T) {
			sender := &TestSender{}
			opts.ToEmail = "jane@example.com"
			require.NoError(t, New(sender).SendAlertStatus(opts))
			require.Len(t, sender.Emails, 1)
			requireBrandedEmail(t, name, opts.Template, sender.Emails[0], opts.Attachment)
		})
	}
}

// requireBrandedEmail checks a branded email's headers and parts, and compares its HTML and text with the golden files.
func requireBrandedEmail(t *testing.T, name string, tmpl *Template, got TestEmail, attachment *Attachment) {
	require.Equal(t, "jane@example.com", got.ToEmail)
	require.Equal(t, tmpl.FromName, got.FromName)
	require.Equal(t, tmpl.ReplyTo, got.ReplyTo)
	if tmpl.Subject != "" {
		require.Equal(t, tmpl.Subject, got.Subject)
	}
	if tmpl.Logo != nil && tmpl.Logo.Image != nil {
		require.Equal(t, []InlineImage{*tmpl.Logo.Image}, got.InlineImages)
	} else {
		require.Empty(t, got.InlineImages)
	}
	if attachment != nil {
		require.Equal(t, []Attachment{*attachment}, got.Attachments)
	} else {
		require.Empty(t, got.Attachments)
	}

	// Mail relays keep the HTML in UTF-8 only if it has a character outside iso-8859-1; otherwise Gmail clips the email.
	require.True(t, strings.ContainsFunc(got.Body, func(r rune) bool { return r > 0xFF }), "the HTML has no character outside iso-8859-1")

	for ext, data := range map[string]string{".html": got.Body, ".txt": "Subject: " + got.Subject + "\n\n" + got.Text} {
		path := filepath.Join("testdata", "branded", name+ext)
		if *updateGolden {
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
			require.NoError(t, os.WriteFile(path, []byte(data), 0o644))
			continue
		}
		want, err := os.ReadFile(path)
		require.NoError(t, err, "missing golden file; run the test with -update")
		require.Equal(t, string(want), data, "%s differs from the golden file; run the test with -update if the change is intended", path)
	}
}
