package server

import (
	"testing"

	"github.com/rilldata/rill/admin/database"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"gopkg.in/yaml.v3"
)

// TestYAMLForManagedReportOwner tests that managed reports reference their owner through an annotation, without a "for" block.
func TestYAMLForManagedReportOwner(t *testing.T) {
	tt := []struct {
		name         string
		ownerUserID  string
		embedOwnerID string
		webOpenMode  WebOpenMode
		wantErr      bool
	}{
		{name: "user creator mode", ownerUserID: "u1", webOpenMode: WebOpenModeCreator},
		{name: "user recipient mode", ownerUserID: "u1", webOpenMode: WebOpenModeRecipient},
		{name: "user none mode", ownerUserID: "u1", webOpenMode: WebOpenModeNone},
		{name: "user default mode", ownerUserID: "u1"},
		{name: "embed creator mode", embedOwnerID: "ext_abc", webOpenMode: WebOpenModeCreator},
		{name: "embed recipient mode", embedOwnerID: "ext_abc", webOpenMode: WebOpenModeRecipient, wantErr: true},
		{name: "embed none mode", embedOwnerID: "ext_abc", webOpenMode: WebOpenModeNone, wantErr: true},
		{name: "embed default mode", embedOwnerID: "ext_abc", wantErr: true},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			opts := &adminv1.ReportOptions{
				DisplayName:     "Test",
				RefreshCron:     "0 * * * *",
				QueryName:       "MetricsViewAggregation",
				QueryArgsJson:   "{}",
				EmailRecipients: []string{"embed@example.com"},
				Explore:         "e1",
				WebOpenMode:     string(tc.webOpenMode),
			}
			data, err := (&Server{}).yamlForManagedReport(opts, tc.ownerUserID, tc.embedOwnerID, "", nil)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			var res reportYAML
			require.NoError(t, yaml.Unmarshal(data, &res))
			require.Equal(t, tc.ownerUserID, res.Annotations.AdminOwnerUserID)
			require.Equal(t, tc.embedOwnerID, res.Annotations.AdminEmbedOwnerID)
			require.NotContains(t, string(data), "for:")
		})
	}
}

func TestYAMLForManagedReportExportAttach(t *testing.T) {
	s := &Server{}
	opts := &adminv1.ReportOptions{
		DisplayName:     "Weekly report",
		RefreshCron:     "0 9 * * 1",
		QueryName:       "MetricsViewAggregation", // nolint:staticcheck // backwards compatibility
		QueryArgsJson:   `{"metrics_view":"mv1"}`, // nolint:staticcheck // backwards compatibility
		ExportFormat:    runtimev1.ExportFormat_EXPORT_FORMAT_CSV,
		ExportAttach:    true,
		EmailRecipients: []string{"user_1@example.com"},
		Explore:         "e1",
		WebOpenMode:     string(WebOpenModeCreator),
	}

	// The export is attached for reports run as the creator
	data, err := s.yamlForManagedReport(opts, "owner", "", "", nil)
	require.NoError(t, err)
	var res reportYAML
	require.NoError(t, yaml.Unmarshal(data, &res))
	require.True(t, res.Export.Attach)

	// The property is omitted when the export is not attached, so runtimes that predate it can still parse the YAML
	opts.ExportAttach = false
	data, err = s.yamlForManagedReport(opts, "owner", "", "", nil)
	require.NoError(t, err)
	require.NotContains(t, string(data), "attach")
	opts.ExportAttach = true

	// Attachments are not supported for reports run as the recipient
	opts.WebOpenMode = string(WebOpenModeRecipient)
	_, err = s.yamlForManagedReport(opts, "owner", "", "", nil)
	require.ErrorContains(t, err, "only supported for reports run as the creator")
	opts.WebOpenMode = string(WebOpenModeCreator)

	// The export is always attached for reports created from an embed, since the email has no download link
	opts.ExportAttach = false
	opts.EmailRecipients = []string{"embed@example.com"}
	data, err = s.yamlForManagedReport(opts, "", "ext_abc", "", nil)
	require.NoError(t, err)
	res = reportYAML{}
	require.NoError(t, yaml.Unmarshal(data, &res))
	require.True(t, res.Export.Attach)
	opts.ExportAttach = true
	opts.EmailRecipients = []string{"user_1@example.com"}

	// Attachments are not supported for canvas PDF reports
	_, err = s.yamlForManagedReport(&adminv1.ReportOptions{
		DisplayName:     "Canvas report",
		RefreshCron:     "0 9 * * 1",
		ExportFormat:    runtimev1.ExportFormat_EXPORT_FORMAT_PDF,
		ExportAttach:    true,
		EmailRecipients: []string{"user_1@example.com"},
		Canvas:          "c1",
		WebOpenMode:     string(WebOpenModeCreator),
	}, "owner", "", "", nil)
	require.ErrorContains(t, err, "only supported for query-based reports")
}

// TestYAMLForNotificationTemplate checks that reports and alerts created in Rill Cloud store their notification template and message,
// and that rewriting the file (as unsubscribing does) keeps them.
func TestYAMLForNotificationTemplate(t *testing.T) {
	s := &Server{}
	reportOpts := &adminv1.ReportOptions{
		DisplayName:     "Weekly report",
		RefreshCron:     "0 9 * * 1",
		QueryName:       "MetricsViewAggregation", // nolint:staticcheck // backwards compatibility
		QueryArgsJson:   `{"metrics_view":"mv1"}`, // nolint:staticcheck // backwards compatibility
		EmailRecipients: []string{"user_1@example.com"},
		Explore:         "e1",
	}
	alertOpts := &adminv1.AlertOptions{
		DisplayName:      "Alert",
		IntervalDuration: "P1D",
		QueryName:        "MetricsViewAggregation",
		QueryArgsJson:    `{"metrics_view":"mv1"}`,
		MetricsViewName:  "mv1",
		EmailRecipients:  []string{"user_1@example.com"},
	}

	// rewriteReport and rewriteAlert decode and encode a file the way unsubscribing does.
	rewriteReport := func(data []byte) ([]byte, error) {
		var res reportYAML
		if err := yaml.Unmarshal(data, &res); err != nil {
			return nil, err
		}
		return yaml.Marshal(res)
	}
	rewriteAlert := func(data []byte) ([]byte, error) {
		var res alertYAML
		if err := yaml.Unmarshal(data, &res); err != nil {
			return nil, err
		}
		return yaml.Marshal(res)
	}

	tt := []struct {
		name    string
		write   func(template, message string) ([]byte, error)
		rewrite func(data []byte) ([]byte, error)
	}{
		{name: "managed report", rewrite: rewriteReport, write: func(template, message string) ([]byte, error) {
			reportOpts.NotificationTemplate, reportOpts.NotificationMessage = template, message
			return s.yamlForManagedReport(reportOpts, "owner", "", "", nil)
		}},
		{name: "committed report", rewrite: rewriteReport, write: func(template, message string) ([]byte, error) {
			reportOpts.NotificationTemplate, reportOpts.NotificationMessage = template, message
			return s.yamlForCommittedReport(reportOpts)
		}},
		{name: "managed alert", rewrite: rewriteAlert, write: func(template, message string) ([]byte, error) {
			alertOpts.NotificationTemplate, alertOpts.NotificationMessage = template, message
			return s.yamlForManagedAlert(alertOpts, "owner", "", "", nil)
		}},
		{name: "committed alert", rewrite: rewriteAlert, write: func(template, message string) ([]byte, error) {
			alertOpts.NotificationTemplate, alertOpts.NotificationMessage = template, message
			return s.yamlForCommittedAlert(alertOpts)
		}},
	}
	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			data, err := tc.write("acme", "Pause the campaign first.")
			require.NoError(t, err)

			var res struct {
				Notify struct {
					Template string `yaml:"template"`
					Message  string `yaml:"message"`
				} `yaml:"notify"`
			}
			require.NoError(t, yaml.Unmarshal(data, &res))
			require.Equal(t, "acme", res.Notify.Template)
			require.Equal(t, "Pause the campaign first.", res.Notify.Message)

			// Unsubscribing rewrites the file, which keeps the template and message
			rewritten, err := tc.rewrite(data)
			require.NoError(t, err)
			require.Contains(t, string(rewritten), "template: acme")
			require.Contains(t, string(rewritten), "message: Pause the campaign first.")

			// Both are omitted when unset, so runtimes that predate them can still parse the YAML
			data, err = tc.write("", "")
			require.NoError(t, err)
			require.NotContains(t, string(data), "template:")
			require.NotContains(t, string(data), "message:")
		})
	}
}

func TestYAMLForManagedReportEmbed(t *testing.T) {
	s := &Server{}
	newOpts := func() *adminv1.ReportOptions {
		return &adminv1.ReportOptions{
			DisplayName:     "Embed report",
			RefreshCron:     "0 9 * * 1",
			QueryName:       "MetricsViewAggregation", // nolint:staticcheck // backwards compatibility
			QueryArgsJson:   `{"metrics_view":"mv1"}`, // nolint:staticcheck // backwards compatibility
			ExportFormat:    runtimev1.ExportFormat_EXPORT_FORMAT_CSV,
			EmailRecipients: []string{"Embed@Example.com"},
			Explore:         "e1",
			WebOpenMode:     string(WebOpenModeCreator),
		}
	}

	// No recipients is allowed
	opts := newOpts()
	opts.EmailRecipients = nil
	_, err := s.yamlForManagedReport(opts, "", "ext_abc", "", nil)
	require.NoError(t, err)

	// Any recipients are allowed
	opts = newOpts()
	opts.EmailRecipients = []string{"embed@example.com", "other@example.com"}
	data, err := s.yamlForManagedReport(opts, "", "ext_abc", "", nil)
	require.NoError(t, err)
	var res reportYAML
	require.NoError(t, yaml.Unmarshal(data, &res))
	require.Equal(t, opts.EmailRecipients, res.Notify.Email.Recipients)
	require.Equal(t, "ext_abc", res.Annotations.AdminEmbedOwnerID)
	require.Empty(t, res.Annotations.AdminEmbedOwnerEmail)

	// The creator's email is saved, and isn't added again if it's already a recipient (compared case-insensitively)
	opts = newOpts()
	data, err = s.yamlForManagedReport(opts, "", "ext_abc", "embed@example.com", nil)
	require.NoError(t, err)
	res = reportYAML{}
	require.NoError(t, yaml.Unmarshal(data, &res))
	require.Equal(t, []string{"Embed@Example.com"}, res.Notify.Email.Recipients)
	require.Equal(t, "embed@example.com", res.Annotations.AdminEmbedOwnerEmail)

	// The creator's email is added to the recipients if missing
	opts = newOpts()
	opts.EmailRecipients = []string{"other@example.com"}
	data, err = s.yamlForManagedReport(opts, "", "ext_abc", "embed@example.com", nil)
	require.NoError(t, err)
	res = reportYAML{}
	require.NoError(t, yaml.Unmarshal(data, &res))
	require.Equal(t, []string{"other@example.com", "embed@example.com"}, res.Notify.Email.Recipients)
	require.Equal(t, []string{"other@example.com"}, opts.EmailRecipients)

	// Slack is not supported
	opts = newOpts()
	opts.SlackChannels = []string{"#general"}
	_, err = s.yamlForManagedReport(opts, "", "ext_abc", "", nil)
	require.ErrorContains(t, err, "can't be sent to Slack")
	opts = newOpts()
	opts.SlackUsers = []string{"embed@example.com"}
	_, err = s.yamlForManagedReport(opts, "", "ext_abc", "", nil)
	require.ErrorContains(t, err, "can't be sent to Slack")
	opts = newOpts()
	opts.SlackWebhooks = []string{"https://hooks.slack.com/x"}
	_, err = s.yamlForManagedReport(opts, "", "ext_abc", "", nil)
	require.ErrorContains(t, err, "can't be sent to Slack")

	// Data resolvers are not supported, since they could access data the embed doesn't expose
	opts = newOpts()
	opts.Resolver = "sql"
	opts.ResolverProperties, _ = structpb.NewStruct(map[string]any{"sql": "SELECT * FROM secrets"})
	_, err = s.yamlForManagedReport(opts, "", "ext_abc", "", nil)
	require.ErrorContains(t, err, "must use a query")

	// Canvas dashboards are not supported, since their emails would have no content
	opts = newOpts()
	opts.Explore = ""
	opts.Canvas = "c1"
	_, err = s.yamlForManagedReport(opts, "", "ext_abc", "", nil)
	require.ErrorContains(t, err, "only support explore dashboards")
	opts = newOpts()
	opts.Explore = ""
	_, err = s.yamlForManagedReport(opts, "", "ext_abc", "", nil)
	require.ErrorContains(t, err, "only support explore dashboards")

	// The restrictions don't apply to reports created by Rill users
	opts = newOpts()
	opts.EmailRecipients = []string{"other@example.com", "another@example.com"}
	opts.SlackChannels = []string{"#general"}
	_, err = s.yamlForManagedReport(opts, "owner", "", "", nil)
	require.NoError(t, err)
}

// TestEmbedReportResources tests that reports created from an embed limited to specific resources must target one of its dashboards,
// and that the dashboards are saved in the report's annotations.
func TestEmbedReportResources(t *testing.T) {
	e1 := database.ResourceName{Type: runtime.ResourceKindExplore, Name: "e1"}
	c1 := database.ResourceName{Type: runtime.ResourceKindCanvas, Name: "c1"}
	r1 := database.ResourceName{Type: runtime.ResourceKindReport, Name: "r1"}

	// An embed that isn't limited can target any dashboard
	res, err := embedReportResources(nil, &adminv1.ReportOptions{Explore: "e2"})
	require.NoError(t, err)
	require.Empty(t, res)

	// The target must be one of the embed's dashboards
	res, err = embedReportResources([]database.ResourceName{e1}, &adminv1.ReportOptions{Explore: "e1"})
	require.NoError(t, err)
	require.Equal(t, []database.ResourceName{e1}, res)
	_, err = embedReportResources([]database.ResourceName{e1}, &adminv1.ReportOptions{Explore: "e2"})
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	// Canvas dashboards are not supported, even if the embed is limited to them
	_, err = embedReportResources([]database.ResourceName{c1}, &adminv1.ReportOptions{Canvas: "c1"})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = embedReportResources([]database.ResourceName{e1}, &adminv1.ReportOptions{})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	// Reports are dropped, since the embed user controls their queries
	res, err = embedReportResources([]database.ResourceName{r1, e1}, &adminv1.ReportOptions{Explore: "e1"})
	require.NoError(t, err)
	require.Equal(t, []database.ResourceName{e1}, res)
	_, err = embedReportResources([]database.ResourceName{r1, e1}, &adminv1.ReportOptions{Explore: "r1"})
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	// The resources are saved in the annotations of reports created from an embed
	opts := &adminv1.ReportOptions{
		DisplayName:     "Embed report",
		RefreshCron:     "0 9 * * 1",
		QueryName:       "MetricsViewAggregation", // nolint:staticcheck // backwards compatibility
		QueryArgsJson:   `{"metrics_view":"mv1"}`, // nolint:staticcheck // backwards compatibility
		ExportFormat:    runtimev1.ExportFormat_EXPORT_FORMAT_CSV,
		EmailRecipients: []string{"embed@example.com"},
		Explore:         "e1",
		WebOpenMode:     string(WebOpenModeCreator),
	}
	s := &Server{}
	data, err := s.yamlForManagedReport(opts, "", "ext_abc", "", []database.ResourceName{e1})
	require.NoError(t, err)
	var rep reportYAML
	require.NoError(t, yaml.Unmarshal(data, &rep))
	parsed, err := parseEmbedResources(rep.Annotations.AdminEmbedResources)
	require.NoError(t, err)
	require.Equal(t, []database.ResourceName{e1}, parsed)

	// The annotation is omitted when the embed isn't limited
	data, err = s.yamlForManagedReport(opts, "", "ext_abc", "", nil)
	require.NoError(t, err)
	require.NotContains(t, string(data), "admin_embed_resources")
}

// TestEmbedAlertResources tests that an alert created from an embed can't become unlimited
// when the embed is limited but has no dashboards among its resources.
func TestEmbedAlertResources(t *testing.T) {
	e1 := database.ResourceName{Type: runtime.ResourceKindExplore, Name: "e1"}
	c1 := database.ResourceName{Type: runtime.ResourceKindCanvas, Name: "c1"}
	comp1 := database.ResourceName{Type: runtime.ResourceKindComponent, Name: "comp1"}

	// The alert isn't limited if the embed isn't
	res, err := embedAlertResources(nil)
	require.NoError(t, err)
	require.Empty(t, res)

	// Only dashboards are kept
	res, err = embedAlertResources([]database.ResourceName{comp1, e1, c1})
	require.NoError(t, err)
	require.Equal(t, []database.ResourceName{e1, c1}, res)

	// An embed limited to resources other than dashboards is rejected
	_, err = embedAlertResources([]database.ResourceName{comp1})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
}
