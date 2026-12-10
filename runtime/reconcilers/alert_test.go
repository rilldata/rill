package reconcilers_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/ai"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	_ "github.com/rilldata/rill/runtime/resolvers"
)

func TestLegacyAlert(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{AdminService: &alertAdmin{}})
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
SELECT '2024-01-01T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
`,
		"/metrics/mv1.yaml": `
version: 1
type: metrics_view
model: bar
timeseries: __time
dimensions:
- column: country
measures:
- expression: count(*)
`,
		"/alerts/a1.yaml": `
type: alert
display_name: Test Alert
refs:
- type: MetricsView
  name: mv1
watermark: inherit
intervals:
  duration: P1D
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
    dimensions:
    - name: country
    measures:
    - name: measure_0
    time_range:
      iso_duration: P1W
    having:
      cond:
        op: OPERATION_GTE
        exprs:
        - ident: measure_0
        - val: 4
email:
  recipients:
  - somebody@example.com
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 4, 0, 0)

	_, metricsRes := newMetricsView("mv1", "bar", "__time", []any{"count(*)", runtimev1.Type_CODE_INT64}, []any{"country", runtimev1.Type_CODE_STRING})
	testruntime.RequireResource(t, rt, id, metricsRes)

	a1 := &runtimev1.Resource{
		Meta: &runtimev1.ResourceMeta{
			Name:      &runtimev1.ResourceName{Kind: runtime.ResourceKindAlert, Name: "a1"},
			Refs:      []*runtimev1.ResourceName{{Kind: runtime.ResourceKindMetricsView, Name: "mv1"}},
			Owner:     runtime.GlobalProjectParserName,
			FilePaths: []string{"/alerts/a1.yaml"},
		},
		Resource: &runtimev1.Resource_Alert{
			Alert: &runtimev1.Alert{
				Spec: &runtimev1.AlertSpec{
					DisplayName:          "Test Alert",
					RefreshSchedule:      &runtimev1.Schedule{RefUpdate: true},
					WatermarkInherit:     true,
					IntervalsIsoDuration: "P1D",
					Resolver:             "legacy_metrics",
					ResolverProperties: must(structpb.NewStruct(map[string]any{
						"query_name":      "MetricsViewAggregation",
						"query_args_json": "{\"dimensions\":[{\"name\":\"country\"}],\"having\":{\"cond\":{\"exprs\":[{\"ident\":\"measure_0\"},{\"val\":4}],\"op\":\"OPERATION_GTE\"}},\"measures\":[{\"name\":\"measure_0\"}],\"metrics_view\":\"mv1\",\"time_range\":{\"iso_duration\":\"P1W\"}}",
					})),
					NotifyOnRecover:      false,
					NotifyOnFail:         true,
					NotifyRowsLimit:      5,
					NotifyOnError:        false,
					Renotify:             false,
					RenotifyAfterSeconds: 0,
					Notifiers: []*runtimev1.Notifier{{
						Connector:  "email",
						Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"somebody@example.com"}})),
					}},
				},
				State: &runtimev1.AlertState{
					ExecutionCount: 1,
					ExecutionHistory: []*runtimev1.AlertExecution{
						{
							Result:        &runtimev1.AssertionResult{Status: runtimev1.AssertionStatus_ASSERTION_STATUS_PASS},
							ExecutionTime: timestamppb.New(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)),
						},
					},
				},
			},
		},
	}
	testruntime.RequireResource(t, rt, id, a1)

	// Extract alert state
	as1 := a1.GetAlert().State

	// Add data for two more days, check it executes for each day (all passing)
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
SELECT '2024-01-01T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-02T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-03T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
	`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	as1.ExecutionCount = 3
	as1.ExecutionHistory = slices.Insert(as1.ExecutionHistory, 0,
		&runtimev1.AlertExecution{
			Result:        &runtimev1.AssertionResult{Status: runtimev1.AssertionStatus_ASSERTION_STATUS_PASS},
			ExecutionTime: timestamppb.New(time.Date(2024, 1, 3, 0, 0, 0, 0, time.UTC)),
		},
		&runtimev1.AlertExecution{
			Result:        &runtimev1.AssertionResult{Status: runtimev1.AssertionStatus_ASSERTION_STATUS_PASS},
			ExecutionTime: timestamppb.New(time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)),
		},
	)
	testruntime.RequireResource(t, rt, id, a1)

	// Add data for another day such that the assertion fails
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
SELECT '2024-01-01T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-02T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-03T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-03T12:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-04T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
	`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	as1.ExecutionCount = 4
	as1.ExecutionHistory = slices.Insert(as1.ExecutionHistory, 0,
		&runtimev1.AlertExecution{
			Result: &runtimev1.AssertionResult{
				Status: runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL,
				FailRow: must(structpb.NewStruct(map[string]any{
					"Country":   "Denmark",
					"Measure 0": "4",
				})),
			},
			SentNotifications: true,
			Deliveries:        []*runtimev1.NotificationDelivery{{Channel: "email", RecipientCount: 1, SentCount: 1}},
			ExecutionTime:     timestamppb.New(time.Date(2024, 1, 4, 0, 0, 0, 0, time.UTC)),
		},
	)
	testruntime.RequireResource(t, rt, id, a1)

	// Check that the alert was sent
	emails := rt.Email.Sender.(*email.TestSender).Emails
	require.Len(t, emails, 1)
	require.Equal(t, emails[0].ToEmail, "somebody@example.com")
	require.Contains(t, emails[0].Body, "Denmark")
}

func TestAlert(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{AdminService: &alertAdmin{}})
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
SELECT '2024-01-01T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
`,
		"/metrics/mv1.yaml": `
version: 1
type: metrics_view
model: bar
timeseries: __time
dimensions:
- column: country
measures:
- expression: count(*)
`,
		"/alerts/a1.yaml": `
type: alert
display_name: Test Alert
refs:
- type: MetricsView
  name: mv1
watermark: inherit
intervals:
  duration: P1D
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
    dimensions:
    - name: country
    measures:
    - name: measure_0
    time_range:
      iso_duration: P1W
    having:
      cond:
        op: OPERATION_GTE
        exprs:
        - ident: measure_0
        - val: 4
notify:
  email:
    recipients:
      - somebody@example.com
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 4, 0, 0)

	_, metricsRes := newMetricsView("mv1", "bar", "__time", []any{"count(*)", runtimev1.Type_CODE_INT64}, []any{"country", runtimev1.Type_CODE_STRING})
	testruntime.RequireResource(t, rt, id, metricsRes)

	a1 := &runtimev1.Resource{
		Meta: &runtimev1.ResourceMeta{
			Name:      &runtimev1.ResourceName{Kind: runtime.ResourceKindAlert, Name: "a1"},
			Refs:      []*runtimev1.ResourceName{{Kind: runtime.ResourceKindMetricsView, Name: "mv1"}},
			Owner:     runtime.GlobalProjectParserName,
			FilePaths: []string{"/alerts/a1.yaml"},
		},
		Resource: &runtimev1.Resource_Alert{
			Alert: &runtimev1.Alert{
				Spec: &runtimev1.AlertSpec{
					DisplayName:          "Test Alert",
					RefreshSchedule:      &runtimev1.Schedule{RefUpdate: true},
					WatermarkInherit:     true,
					IntervalsIsoDuration: "P1D",
					Resolver:             "legacy_metrics",
					ResolverProperties: must(structpb.NewStruct(map[string]any{
						"query_name":      "MetricsViewAggregation",
						"query_args_json": "{\"dimensions\":[{\"name\":\"country\"}],\"having\":{\"cond\":{\"exprs\":[{\"ident\":\"measure_0\"},{\"val\":4}],\"op\":\"OPERATION_GTE\"}},\"measures\":[{\"name\":\"measure_0\"}],\"metrics_view\":\"mv1\",\"time_range\":{\"iso_duration\":\"P1W\"}}",
					})),
					NotifyOnRecover:      false,
					NotifyOnFail:         true,
					NotifyRowsLimit:      5,
					NotifyOnError:        false,
					Renotify:             false,
					RenotifyAfterSeconds: 0,
					Notifiers:            []*runtimev1.Notifier{{Connector: "email", Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"somebody@example.com"}}))}},
				},
				State: &runtimev1.AlertState{
					ExecutionCount: 1,
					ExecutionHistory: []*runtimev1.AlertExecution{
						{
							Result:        &runtimev1.AssertionResult{Status: runtimev1.AssertionStatus_ASSERTION_STATUS_PASS},
							ExecutionTime: timestamppb.New(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)),
						},
					},
				},
			},
		},
	}
	testruntime.RequireResource(t, rt, id, a1)

	// Extract alert state
	as1 := a1.GetAlert().State

	// Add data for two more days, check it executes for each day (all passing)
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
SELECT '2024-01-01T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-02T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-03T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
	`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	as1.ExecutionCount = 3
	as1.ExecutionHistory = slices.Insert(as1.ExecutionHistory, 0,
		&runtimev1.AlertExecution{
			Result:        &runtimev1.AssertionResult{Status: runtimev1.AssertionStatus_ASSERTION_STATUS_PASS},
			ExecutionTime: timestamppb.New(time.Date(2024, 1, 3, 0, 0, 0, 0, time.UTC)),
		},
		&runtimev1.AlertExecution{
			Result:        &runtimev1.AssertionResult{Status: runtimev1.AssertionStatus_ASSERTION_STATUS_PASS},
			ExecutionTime: timestamppb.New(time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)),
		},
	)
	testruntime.RequireResource(t, rt, id, a1)

	// Add data for another day such that the assertion fails
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
SELECT '2024-01-01T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-02T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-03T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-03T12:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-04T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
	`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	as1.ExecutionCount = 4
	as1.ExecutionHistory = slices.Insert(as1.ExecutionHistory, 0,
		&runtimev1.AlertExecution{
			Result: &runtimev1.AssertionResult{
				Status: runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL,
				FailRow: must(structpb.NewStruct(map[string]any{
					"Country":   "Denmark",
					"Measure 0": "4",
				})),
			},
			SentNotifications: true,
			Deliveries:        []*runtimev1.NotificationDelivery{{Channel: "email", RecipientCount: 1, SentCount: 1}},
			ExecutionTime:     timestamppb.New(time.Date(2024, 1, 4, 0, 0, 0, 0, time.UTC)),
		},
	)
	testruntime.RequireResource(t, rt, id, a1)

	// Check that the alert was sent
	emails := rt.Email.Sender.(*email.TestSender).Emails
	require.Len(t, emails, 1)
	require.Equal(t, emails[0].ToEmail, "somebody@example.com")
	require.Contains(t, emails[0].Body, "Denmark")
}

func TestAlertNotifyRows(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		AdminService: &alertAdmin{},
		Files: map[string]string{
			"rill.yaml": "",
			"models/bar.sql": `
SELECT * FROM (VALUES
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'Denmark'),
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'Denmark'),
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'Denmark'),
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'Norway'),
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'Norway'),
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'Sweden'),
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'Finland')
) AS t(__time, country)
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
			// Every country matches, but the notification lists only the two largest
			"alerts/a1.yaml": `
type: alert
display_name: Limited alert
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
    sort:
    - name: total
      desc: true
notify:
  rows_limit: 2
  email:
    recipients:
    - user_1@example.com
`,
			// Two countries match, which is within the default limit
			"alerts/a2.yaml": `
type: alert
display_name: Default alert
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
    sort:
    - name: total
      desc: true
    having:
      cond:
        op: OPERATION_GTE
        exprs:
        - ident: total
        - val: 2
notify:
  email:
    recipients:
    - user_1@example.com
`,
			// Not split by a dimension, so there is a single row
			"alerts/a3.yaml": `
type: alert
display_name: Total alert
refs:
- type: MetricsView
  name: mv1
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
    measures:
    - name: total
notify:
  email:
    recipients:
    - user_1@example.com
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, id, 6, 0, 0)

	a1 := testruntime.GetResource(t, rt, id, runtime.ResourceKindAlert, "a1").GetAlert()
	require.Equal(t, uint32(2), a1.Spec.NotifyRowsLimit)
	require.Len(t, a1.State.ExecutionHistory, 1)
	// The execution history stores the first row only
	require.Equal(t, map[string]any{"Country": "Denmark", "Total": "3"}, a1.State.ExecutionHistory[0].Result.FailRow.AsMap())

	emails := rt.Email.Sender.(*email.TestSender).Emails
	require.Len(t, emails, 3)
	for _, e := range emails {
		switch {
		case strings.HasPrefix(e.Subject, "Limited alert"):
			require.Contains(t, e.Body, "The first 2 rows that matched your alert criteria are:")
			// The columns are in the query's order, with the dimension first, and use display names like the alert preview
			require.Less(t, strings.Index(e.Body, ">Country</th>"), strings.Index(e.Body, ">Total</th>"))
			require.Contains(t, e.Body, ">Denmark</td>")
			require.Contains(t, e.Body, ">Norway</td>")
			require.NotContains(t, e.Body, "Sweden")
			require.NotContains(t, e.Body, "Finland")
			require.Contains(t, e.Body, "More rows matched your alert criteria.")
		case strings.HasPrefix(e.Subject, "Default alert"):
			require.Contains(t, e.Body, "The rows that matched your alert criteria are:")
			require.Contains(t, e.Body, ">Denmark</td>")
			require.Contains(t, e.Body, ">Norway</td>")
			require.NotContains(t, e.Body, "More rows matched")
		case strings.HasPrefix(e.Subject, "Total alert"):
			require.Contains(t, e.Body, "The first row that matched your alert criteria is:")
			require.Contains(t, e.Body, "<b>Total</b>: 7")
			require.NotContains(t, e.Body, "More rows matched")
		default:
			require.Fail(t, "unexpected email", e.Subject)
		}
	}
}

func TestAlertEmailConnector(t *testing.T) {
	smtpCfg := testruntime.AcquireConnector(t, "mailpit")
	smtpConnector := func(password string) string {
		return fmt.Sprintf(`
type: connector
driver: smtp
host: %s
port: %s
username: %s
password: %s
tls_mode: none
from: alerts@acme.com
from_name: Acme Alerts
`, smtpCfg["host"], smtpCfg["port"], smtpCfg["username"], password)
	}

	// Slack posts go to a webhook on a local server, so the test can check that they still go out when emails fail
	var slackPosts atomic.Int32
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slackPosts.Add(1)
	}))
	t.Cleanup(webhook.Close)

	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		AdminService: &alertAdmin{},
		Files: map[string]string{
			"rill.yaml":                   "email_connector: acme_smtp\n",
			"connectors/acme_smtp.yaml":   smtpConnector(smtpCfg["password"].(string)),
			"connectors/broken_smtp.yaml": smtpConnector("wrong"),
			"models/bar.sql":              "SELECT '2024-01-01T00:00:00Z'::TIMESTAMP AS __time, 'Denmark' AS country",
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
			"alerts/a1.yaml": fmt.Sprintf(`
type: alert
display_name: Spend alert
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
renotify: true
on_error: true
notify:
  email:
    recipients:
    - user_1@example.com
  slack:
    webhooks:
    - %s
`, webhook.URL),
		},
	})
	// The broken connector fails its connection check
	testruntime.RequireReconcileState(t, rt, id, 6, 1, 0)

	rillSender := rt.Email.Sender.(*email.TestSender)
	lastExecution := func() *runtimev1.AlertExecution {
		a := testruntime.GetResource(t, rt, id, runtime.ResourceKindAlert, "a1")
		return a.GetAlert().State.ExecutionHistory[0]
	}

	// Emails go through the connector set as email_connector, without Rill's BCC
	e := lastExecution()
	require.Equal(t, runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL, e.Result.Status)
	require.True(t, e.SentNotifications)
	require.Len(t, e.Deliveries, 2)
	require.Equal(t, "email", e.Deliveries[0].Channel)
	require.Equal(t, "acme_smtp", e.Deliveries[0].Connector)
	require.EqualValues(t, 1, e.Deliveries[0].SentCount)
	require.Empty(t, e.Deliveries[0].ErrorMessage)
	require.Equal(t, "slack", e.Deliveries[1].Channel)
	require.Empty(t, e.Deliveries[1].ErrorMessage)
	msgs := testruntime.MailpitMessages(t, smtpCfg)
	require.Len(t, msgs, 1)
	require.Equal(t, testruntime.MailpitAddress{Name: "Acme Alerts", Address: "alerts@acme.com"}, msgs[0].From)
	require.Equal(t, "user_1@example.com", msgs[0].To[0].Address)
	require.Empty(t, msgs[0].Bcc)
	require.Empty(t, rillSender.Emails)
	require.EqualValues(t, 1, slackPosts.Load())

	// When the connector fails, the check errors without falling back to Rill's sender, and Slack still gets the alert
	testruntime.PutFiles(t, rt, id, map[string]string{"rill.yaml": "email_connector: broken_smtp\n"})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RefreshAndWait(t, rt, id, &runtimev1.ResourceName{Kind: runtime.ResourceKindAlert, Name: "a1"})
	e = lastExecution()
	require.Equal(t, runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR, e.Result.Status)
	require.Contains(t, e.Result.ErrorMessage, `failed to send email to "user_1@example.com" through "broken_smtp": the SMTP server rejected the login`)
	require.Len(t, e.Deliveries, 2)
	require.Equal(t, "broken_smtp", e.Deliveries[0].Connector)
	require.EqualValues(t, 0, e.Deliveries[0].SentCount)
	require.Contains(t, e.Deliveries[0].ErrorMessage, "the SMTP server rejected the login")
	require.Empty(t, e.Deliveries[1].ErrorMessage)
	require.Len(t, testruntime.MailpitMessages(t, smtpCfg), 1)
	require.Empty(t, rillSender.Emails)
	require.EqualValues(t, 2, slackPosts.Load())

	// When the Slack channel can't be set up (here, its connector isn't a notifier), its delivery shows the error instead of being reported as sent,
	// and the check is saved once, so the error notifications don't send the emails again
	testruntime.PutFiles(t, rt, id, map[string]string{
		"rill.yaml":             "email_connector: acme_smtp\n",
		"connectors/slack.yaml": smtpConnector(smtpCfg["password"].(string)),
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RefreshAndWait(t, rt, id, &runtimev1.ResourceName{Kind: runtime.ResourceKindAlert, Name: "a1"})
	e = lastExecution()
	require.Equal(t, runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR, e.Result.Status)
	require.Len(t, e.Deliveries, 2)
	require.Equal(t, "email", e.Deliveries[0].Channel)
	require.EqualValues(t, 1, e.Deliveries[0].SentCount)
	require.Equal(t, "slack", e.Deliveries[1].Channel)
	require.Contains(t, e.Deliveries[1].ErrorMessage, "not a notifier")
	require.EqualValues(t, 2, slackPosts.Load())
	require.Len(t, testruntime.MailpitMessages(t, smtpCfg), 2)
}

func TestAlertNotifyRowsColumns(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		AdminService: &alertAdmin{},
		Files: map[string]string{
			"rill.yaml": "",
			"models/bar.sql": `
SELECT * FROM (VALUES
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'US', 'north'),
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'EU', 'south'),
	('2024-01-02T00:00:00Z'::TIMESTAMP, 'US', 'north'),
	('2024-01-02T00:00:00Z'::TIMESTAMP, 'US', 'north'),
	('2024-01-02T00:00:00Z'::TIMESTAMP, 'EU', 'south')
) AS t(__time, region, zone)
`,
			// The region dimension and the measure share a display name
			"metrics/mv1.yaml": `
version: 1
type: metrics_view
model: bar
timeseries: __time
dimensions:
- name: region
  display_name: Orders
  column: region
- column: zone
measures:
- name: order_count
  display_name: Orders
  expression: count(*)
`,
			"alerts/a1.yaml": `
type: alert
display_name: Duplicate labels alert
refs:
- type: MetricsView
  name: mv1
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
    dimensions:
    - name: region
    measures:
    - name: order_count
    sort:
    - name: order_count
      desc: true
notify:
  email:
    recipients:
    - user_1@example.com
`,
			// Legacy comparison queries have no schema of their own
			"alerts/a2.yaml": `
type: alert
display_name: Comparison alert
refs:
- type: MetricsView
  name: mv1
query:
  name: MetricsViewComparison
  args:
    metrics_view_name: mv1
    dimension:
      name: zone
    measures:
    - name: order_count
    sort:
    - name: order_count
      sort_type: METRICS_VIEW_COMPARISON_MEASURE_TYPE_BASE_VALUE
      desc: true
    time_range:
      start: "2024-01-02T00:00:00Z"
      end: "2024-01-03T00:00:00Z"
    comparison_time_range:
      start: "2024-01-01T00:00:00Z"
      end: "2024-01-02T00:00:00Z"
notify:
  email:
    recipients:
    - user_1@example.com
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, id, 5, 0, 0)

	// Both fields keep their values, with the later one disambiguated by its name
	a1 := testruntime.GetResource(t, rt, id, runtime.ResourceKindAlert, "a1").GetAlert()
	require.Len(t, a1.State.ExecutionHistory, 1)
	require.Equal(t, map[string]any{"Orders": "US", "Orders (order_count)": "3"}, a1.State.ExecutionHistory[0].Result.FailRow.AsMap())

	emails := rt.Email.Sender.(*email.TestSender).Emails
	require.Len(t, emails, 2)
	for _, e := range emails {
		switch {
		case strings.HasPrefix(e.Subject, "Duplicate labels alert"):
			require.Contains(t, e.Body, "The rows that matched your alert criteria are:")
			require.Contains(t, e.Body, ">Orders</th>")
			require.Contains(t, e.Body, ">Orders (order_count)</th>")
			require.Less(t, strings.Index(e.Body, ">Orders</th>"), strings.Index(e.Body, ">Orders (order_count)</th>"))
			require.Contains(t, e.Body, ">US</td>")
			require.Contains(t, e.Body, ">EU</td>")
		case strings.HasPrefix(e.Subject, "Comparison alert"):
			// The dimension leads, followed by the measure and its comparison fields
			require.Contains(t, e.Body, "The rows that matched your alert criteria are:")
			headers := []string{">zone</th>", ">Orders</th>", ">Orders (prev)</th>", ">Orders (Δ)</th>", ">Orders (Δ%)</th>"}
			for i, h := range headers {
				require.Contains(t, e.Body, h)
				if i > 0 {
					require.Less(t, strings.Index(e.Body, headers[i-1]), strings.Index(e.Body, h), h)
				}
			}
			require.Contains(t, e.Body, ">north</td>")
			require.Contains(t, e.Body, ">south</td>")
		default:
			require.Fail(t, "unexpected email", e.Subject)
		}
	}
}

func TestAlertDataYAMLSQL(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{AdminService: &alertAdmin{}})
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
-- @materialize: true
SELECT '2024-01-01T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
`,
		"/alerts/a1.yaml": `
type: alert
display_name: Test Alert
refs:
- type: Model
  name: bar
watermark: inherit
intervals:
  duration: P1D
  check_unclosed: true
data:
  sql: |-
    select * from bar where country <> 'Denmark'
notify:
  email:
    recipients:
      - somebody@example.com
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 3, 0, 0)

	a1 := &runtimev1.Resource{
		Meta: &runtimev1.ResourceMeta{
			Name:      &runtimev1.ResourceName{Kind: runtime.ResourceKindAlert, Name: "a1"},
			Refs:      []*runtimev1.ResourceName{{Kind: runtime.ResourceKindModel, Name: "bar"}},
			Owner:     runtime.GlobalProjectParserName,
			FilePaths: []string{"/alerts/a1.yaml"},
		},
		Resource: &runtimev1.Resource_Alert{
			Alert: &runtimev1.Alert{
				Spec: &runtimev1.AlertSpec{
					DisplayName:            "Test Alert",
					RefreshSchedule:        &runtimev1.Schedule{RefUpdate: true},
					WatermarkInherit:       true,
					IntervalsIsoDuration:   "P1D",
					IntervalsCheckUnclosed: true,
					Resolver:               "sql",
					ResolverProperties:     must(structpb.NewStruct(map[string]any{"connector": "duckdb", "sql": "select * from bar where country <> 'Denmark'"})),
					NotifyOnRecover:        false,
					NotifyOnFail:           true,
					NotifyRowsLimit:        5,
					NotifyOnError:          false,
					Renotify:               false,
					RenotifyAfterSeconds:   0,
					Notifiers:              []*runtimev1.Notifier{{Connector: "email", Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"somebody@example.com"}}))}},
				},
				State: &runtimev1.AlertState{
					ExecutionCount: 1,
					ExecutionHistory: []*runtimev1.AlertExecution{
						{
							Result:        &runtimev1.AssertionResult{Status: runtimev1.AssertionStatus_ASSERTION_STATUS_PASS},
							ExecutionTime: nil,
						},
					},
				},
			},
		},
	}
	testruntime.RequireResource(t, rt, id, a1)

	// Extract alert state
	as1 := a1.GetAlert().State

	// Add data for two more days, check it executes for each day (all passing)
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
SELECT '2024-01-01T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-02T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-03T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
	`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	as1.ExecutionCount = 2
	as1.ExecutionHistory = slices.Insert(as1.ExecutionHistory, 0,
		&runtimev1.AlertExecution{
			Result:        &runtimev1.AssertionResult{Status: runtimev1.AssertionStatus_ASSERTION_STATUS_PASS},
			ExecutionTime: nil,
		},
	)
	testruntime.RequireResource(t, rt, id, a1)

	// Add data for another day such that the assertion fails
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
SELECT '2024-01-01T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-02T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-03T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-04T00:00:00Z'::TIMESTAMP as __time, 'Sweden' as country
	`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	as1.ExecutionCount = 3
	as1.ExecutionHistory = slices.Insert(as1.ExecutionHistory, 0,
		&runtimev1.AlertExecution{
			Result: &runtimev1.AssertionResult{
				Status: runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL,
				FailRow: must(structpb.NewStruct(map[string]any{
					"country": "Sweden",
					"__time":  "2024-01-04T00:00:00Z",
				})),
			},
			SentNotifications: true,
			Deliveries:        []*runtimev1.NotificationDelivery{{Channel: "email", RecipientCount: 1, SentCount: 1}},
			ExecutionTime:     nil,
		},
	)
	testruntime.RequireResource(t, rt, id, a1)

	// Check that the alert was sent
	emails := rt.Email.Sender.(*email.TestSender).Emails
	require.Len(t, emails, 1)
	require.Equal(t, emails[0].ToEmail, "somebody@example.com")
	require.Contains(t, emails[0].Body, "Sweden")
}

func TestAlertDataYAMLMetricsSQL(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{AdminService: &alertAdmin{}})
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
SELECT '2024-01-01T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
`,
		"/metrics/mv1.yaml": `
version: 1
type: metrics_view
model: bar
timeseries: __time
dimensions:
- column: country
measures:
- expression: count(*)
`,
		"/alerts/a1.yaml": `
type: alert
display_name: Test Alert
refs:
- type: MetricsView
  name: mv1
watermark: inherit
intervals:
  duration: P1D
data:
  metrics_sql: |-
    select measure_0 from mv1 where country <> 'Denmark' having measure_0 > 0
notify:
  email:
    recipients:
      - somebody@example.com
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 4, 0, 0)

	_, metricsRes := newMetricsView("mv1", "bar", "__time", []any{"count(*)", runtimev1.Type_CODE_INT64}, []any{"country", runtimev1.Type_CODE_STRING})
	testruntime.RequireResource(t, rt, id, metricsRes)

	a1 := &runtimev1.Resource{
		Meta: &runtimev1.ResourceMeta{
			Name:      &runtimev1.ResourceName{Kind: runtime.ResourceKindAlert, Name: "a1"},
			Refs:      []*runtimev1.ResourceName{{Kind: runtime.ResourceKindMetricsView, Name: "mv1"}},
			Owner:     runtime.GlobalProjectParserName,
			FilePaths: []string{"/alerts/a1.yaml"},
		},
		Resource: &runtimev1.Resource_Alert{
			Alert: &runtimev1.Alert{
				Spec: &runtimev1.AlertSpec{
					DisplayName:          "Test Alert",
					RefreshSchedule:      &runtimev1.Schedule{RefUpdate: true},
					WatermarkInherit:     true,
					IntervalsIsoDuration: "P1D",
					Resolver:             "metrics_sql",
					ResolverProperties:   must(structpb.NewStruct(map[string]any{"sql": "select measure_0 from mv1 where country <> 'Denmark' having measure_0 > 0"})),
					NotifyOnRecover:      false,
					NotifyOnFail:         true,
					NotifyRowsLimit:      5,
					NotifyOnError:        false,
					Renotify:             false,
					RenotifyAfterSeconds: 0,
					Notifiers:            []*runtimev1.Notifier{{Connector: "email", Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"somebody@example.com"}}))}},
				},
				State: &runtimev1.AlertState{
					ExecutionCount: 1,
					ExecutionHistory: []*runtimev1.AlertExecution{
						{
							Result:        &runtimev1.AssertionResult{Status: runtimev1.AssertionStatus_ASSERTION_STATUS_PASS},
							ExecutionTime: timestamppb.New(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)),
						},
					},
				},
			},
		},
	}
	testruntime.RequireResource(t, rt, id, a1)

	// Extract alert state
	as1 := a1.GetAlert().State

	// Add data for another day such that the assertion fails
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
SELECT '2024-01-01T00:00:00Z'::TIMESTAMP as __time, 'Denmark' as country
UNION ALL
SELECT '2024-01-02T00:00:00Z'::TIMESTAMP as __time, 'Sweden' as country
	`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	as1.ExecutionCount = 2
	as1.ExecutionHistory = slices.Insert(as1.ExecutionHistory, 0,
		&runtimev1.AlertExecution{
			Result: &runtimev1.AssertionResult{
				Status: runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL,
				FailRow: must(structpb.NewStruct(map[string]any{
					"measure_0": 1,
				})),
			},
			SentNotifications: true,
			Deliveries:        []*runtimev1.NotificationDelivery{{Channel: "email", RecipientCount: 1, SentCount: 1}},
			ExecutionTime:     timestamppb.New(time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)),
		},
	)
	testruntime.RequireResource(t, rt, id, a1)

	// Check that the alert was sent
	emails := rt.Email.Sender.(*email.TestSender).Emails
	require.Len(t, emails, 1)
	require.Equal(t, emails[0].ToEmail, "somebody@example.com")
	require.Contains(t, emails[0].Body, "measure_0")
}

func newMetricsView(name, model, timeDim string, measures, dimensions []any) (*runtimev1.MetricsView, *runtimev1.Resource) {
	metrics := &runtimev1.MetricsView{
		Spec: &runtimev1.MetricsViewSpec{
			Connector:     "duckdb",
			Model:         model,
			DisplayName:   parser.ToDisplayName(name),
			TimeDimension: timeDim,
			Measures:      make([]*runtimev1.MetricsViewSpec_Measure, len(measures)/2),
			Dimensions:    make([]*runtimev1.MetricsViewSpec_Dimension, len(dimensions)/2),
		},
		State: &runtimev1.MetricsViewState{
			ValidSpec: &runtimev1.MetricsViewSpec{
				Connector:         "duckdb",
				Table:             model,
				Model:             model,
				DisplayName:       parser.ToDisplayName(name),
				TimeDimension:     timeDim,
				SmallestTimeGrain: runtimev1.TimeGrain_TIME_GRAIN_SECOND,
				Measures:          make([]*runtimev1.MetricsViewSpec_Measure, len(measures)/2),
				Dimensions:        make([]*runtimev1.MetricsViewSpec_Dimension, len(dimensions)/2),
			},
		},
	}
	for i := range len(measures) / 2 {
		name := fmt.Sprintf("measure_%d", i)
		idx := i * 2
		expr := measures[idx].(string)
		metrics.Spec.Measures[i] = &runtimev1.MetricsViewSpec_Measure{
			Name:        name,
			DisplayName: parser.ToDisplayName(name),
			Expression:  expr,
			Type:        runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE,
		}
		metrics.State.ValidSpec.Measures[i] = &runtimev1.MetricsViewSpec_Measure{
			Name:        name,
			DisplayName: parser.ToDisplayName(name),
			Expression:  expr,
			Type:        runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE,
			DataType:    &runtimev1.Type{Code: measures[idx+1].(runtimev1.Type_Code), Nullable: true},
		}
	}
	for i := range len(dimensions) / 2 {
		idx := i * 2
		name := dimensions[idx].(string)
		metrics.Spec.Dimensions[i] = &runtimev1.MetricsViewSpec_Dimension{
			Name:        name,
			DisplayName: parser.ToDisplayName(name),
			Column:      name,
		}
		metrics.State.ValidSpec.Dimensions[i] = &runtimev1.MetricsViewSpec_Dimension{
			Name:        name,
			DisplayName: parser.ToDisplayName(name),
			Column:      name,
			DataType:    &runtimev1.Type{Code: dimensions[idx+1].(runtimev1.Type_Code), Nullable: true},
			Type:        runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL,
		}
	}
	// prepend the time dimension to metrics.Spec.Dimensions and metrics.State.ValidSpec.Dimensions
	metrics.Spec.Dimensions = slices.Insert(metrics.Spec.Dimensions, 0, &runtimev1.MetricsViewSpec_Dimension{
		Name:        timeDim,
		Column:      timeDim,
		DisplayName: parser.ToDisplayName(timeDim),
	})
	metrics.State.ValidSpec.Dimensions = slices.Insert(metrics.State.ValidSpec.Dimensions, 0, &runtimev1.MetricsViewSpec_Dimension{
		Name:              timeDim,
		Column:            timeDim,
		DisplayName:       parser.ToDisplayName(timeDim),
		DataType:          &runtimev1.Type{Code: runtimev1.Type_CODE_TIMESTAMP, Nullable: true},
		Type:              runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME,
		SmallestTimeGrain: runtimev1.TimeGrain_TIME_GRAIN_SECOND,
	})

	metricsRes := &runtimev1.Resource{
		Meta: &runtimev1.ResourceMeta{
			Name:      &runtimev1.ResourceName{Kind: runtime.ResourceKindMetricsView, Name: name},
			Refs:      []*runtimev1.ResourceName{{Kind: runtime.ResourceKindModel, Name: model}},
			Owner:     runtime.GlobalProjectParserName,
			FilePaths: []string{fmt.Sprintf("/metrics/%s.yaml", name)},
		},
		Resource: &runtimev1.Resource_MetricsView{
			MetricsView: metrics,
		},
	}
	return metrics, metricsRes
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestAlertExportAttach(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		AdminService: &alertAdmin{},
		Files: map[string]string{
			"rill.yaml": "",
			"models/bar.sql": `
SELECT * FROM (VALUES
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'Denmark'),
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'Denmark'),
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'Norway'),
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'Norway'),
	('2024-01-01T00:00:00Z'::TIMESTAMP, 'Sweden')
) AS t(__time, country)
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
metrics_view: mv1
`,
			// Fails for every country with at least two rows
			"alerts/a1.yaml": `
type: alert
display_name: CSV alert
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
    sort:
    - name: country
    having:
      cond:
        op: OPERATION_GTE
        exprs:
        - ident: total
        - val: 2
export:
  attach: true
  format: csv
  include_header: true
notify:
  email:
    recipients:
    - user_1@example.com
    - user_2@example.com
annotations:
  web_open_path: /explore/e1
`,
			"alerts/a2.yaml": `
type: alert
display_name: Excel alert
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
export:
  attach: true
  format: xlsx
notify:
  email:
    recipients:
    - user_1@example.com
`,
			// Passes, so there is nothing to attach
			"alerts/a3.yaml": `
type: alert
display_name: Passing alert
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
        - val: 100
export:
  attach: true
  format: csv
notify:
  email:
    recipients:
    - user_1@example.com
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, id, 7, 0, 0)

	for _, name := range []string{"a1", "a2", "a3"} {
		a := testruntime.GetResource(t, rt, id, runtime.ResourceKindAlert, name).GetAlert()
		require.Len(t, a.State.ExecutionHistory, 1, name)
		require.Empty(t, a.State.ExecutionHistory[0].Result.ErrorMessage, name)
		require.Empty(t, a.State.ExecutionHistory[0].Result.Warnings, name)
	}

	emails := rt.Email.Sender.(*email.TestSender).Emails
	require.Len(t, emails, 3)
	var recipients []string
	for _, e := range emails {
		switch {
		case strings.HasPrefix(e.Subject, "CSV alert"):
			recipients = append(recipients, e.ToEmail)
			require.Contains(t, e.Body, "The rows that matched your alert criteria are attached.")
			require.Len(t, e.Attachments, 1)
			require.Regexp(t, `^mv1_filtered_\d{14}\.csv$`, e.Attachments[0].Filename)
			require.Equal(t, "text/csv", e.Attachments[0].ContentType)
			// The attachment has all failing rows, not just the first one shown in the email
			require.Contains(t, string(e.Attachments[0].Data), "Country,Total\nDenmark,2\nNorway,2\n")
		case strings.HasPrefix(e.Subject, "Excel alert"):
			require.Equal(t, "user_1@example.com", e.ToEmail)
			require.Len(t, e.Attachments, 1)
			require.Regexp(t, `\.xlsx$`, e.Attachments[0].Filename)
			require.Equal(t, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", e.Attachments[0].ContentType)
			require.NotEmpty(t, e.Attachments[0].Data)
		default:
			require.Fail(t, "unexpected email", e.Subject)
		}
	}
	require.ElementsMatch(t, []string{"user_1@example.com", "user_2@example.com"}, recipients)
}

func TestAlertExportAttachTooLarge(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		AdminService: &alertAdmin{},
		Files: map[string]string{
			"rill.yaml": "",
			// Exports to a CSV file of more than 10 MB (with fewer rows than the alert check's row cap)
			"models/bar.sql": `
SELECT '2024-01-01T00:00:00Z'::TIMESTAMP AS __time, range AS id, repeat('x', 1200) AS padding FROM range(9000)
`,
			"metrics/mv1.yaml": `
version: 1
type: metrics_view
model: bar
timeseries: __time
dimensions:
- column: id
- column: padding
measures:
- name: total
  expression: count(*)
`,
			"alerts/a1.yaml": `
type: alert
display_name: Large alert
refs:
- type: MetricsView
  name: mv1
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
    dimensions:
    - name: id
    - name: padding
    measures:
    - name: total
export:
  attach: true
  format: csv
notify:
  email:
    recipients:
    - user_1@example.com
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, id, 4, 0, 0)

	// The alert is still sent, but without the attachment
	a1 := testruntime.GetResource(t, rt, id, runtime.ResourceKindAlert, "a1").GetAlert()
	require.Len(t, a1.State.ExecutionHistory, 1)
	require.Equal(t, runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL, a1.State.ExecutionHistory[0].Result.Status, a1.State.ExecutionHistory[0].Result.ErrorMessage)
	require.Equal(t, []string{"The rows that triggered the alert were not attached to emails because they are larger than 10 MB"}, a1.State.ExecutionHistory[0].Result.Warnings)

	emails := rt.Email.Sender.(*email.TestSender).Emails
	require.Len(t, emails, 1)
	require.Contains(t, emails[0].Body, "too large to attach to this email")
	require.Empty(t, emails[0].Attachments)
}

func TestAlertResourceStatusResolveTransitiveAccess(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 1 AS x`,
			"a1.yaml": `
type: alert
refresh:
  cron: "0 * * * *"
data:
  resource_status:
    where_error: true
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, id, 3, 0, 0)

	// Opening an alert from a notification link resolves transitive access through the alert.
	claims := &runtime.SecurityClaims{
		AdditionalRules: []*runtimev1.SecurityRule{
			{
				Rule: &runtimev1.SecurityRule_TransitiveAccess{
					TransitiveAccess: &runtimev1.SecurityRuleTransitiveAccess{
						Resource: &runtimev1.ResourceName{Kind: runtime.ResourceKindAlert, Name: "a1"},
					},
				},
			},
		},
	}

	a1 := testruntime.GetResource(t, rt, id, runtime.ResourceKindAlert, "a1")
	sec, err := rt.ResolveSecurity(t.Context(), id, claims, a1)
	require.NoError(t, err)
	require.True(t, sec.CanAccess())

	// Other resources should not be accessible
	m1 := testruntime.GetResource(t, rt, id, runtime.ResourceKindModel, "m1")
	sec, err = rt.ResolveSecurity(t.Context(), id, claims, m1)
	require.NoError(t, err)
	require.False(t, sec.CanAccess())
}

// TestAlertWithoutAdminSupport checks that alerts don't run if the admin service doesn't support them, like in Rill Developer.
func TestAlertWithoutAdminSupport(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"alerts/a1.yaml": `
type: alert
data:
  sql: SELECT 'Denmark' AS country
notify:
  email:
    recipients:
    - somebody@example.com
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, id, 2, 0, 0)

	a1 := testruntime.GetResource(t, rt, id, runtime.ResourceKindAlert, "a1").GetAlert()
	require.Empty(t, a1.State.ExecutionHistory)
	require.Empty(t, rt.Email.Sender.(*email.TestSender).Emails)
}

func TestAIAlert(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": `ai_connector: mock`,
			// The mock AI echoes the prompt, which is never a valid verdict.
			"connectors/mock.yaml": `
type: connector
driver: mock_ai
`,
			"models/orders.sql": `
SELECT '2026-10-01T00:00:00Z'::TIMESTAMP AS __time, 'VisibleLand' AS country, 100 AS revenue
UNION ALL
SELECT '2026-10-02T00:00:00Z'::TIMESTAMP AS __time, 'HiddenLand' AS country, 900 AS revenue
`,
			"metrics/orders_mv.yaml": `
version: 1
type: metrics_view
model: orders
timeseries: __time
dimensions:
- column: country
measures:
- name: revenue
  expression: SUM(revenue)
security:
  access: true
  row_filter: country = '{{ .user.country }}'
`,
			"explores/orders.yaml": `
type: explore
metrics_view: orders_mv
`,
			"alerts/a1.yaml": `
type: alert
display_name: Orders from HiddenLand
refresh:
  cron: 0 * * * *
watermark: inherit
data:
  ai:
    prompt: There are orders from HiddenLand
    explore: orders
for:
  user_id: owner-1
on_error: true
notify:
  email:
    recipients:
      - somebody@example.com
`,
		},
		AdminService: &alertAdmin{queryForAttributes: map[string]any{"country": "VisibleLand"}},
	})
	testruntime.ReconcileParserAndWait(t, rt, id)

	// The check runs at the watermark of the explore's metrics view.
	// Without a valid verdict, it ends in an error instead of a pass or fail, and the error is notified.
	a1 := testruntime.GetResource(t, rt, id, runtime.ResourceKindAlert, "a1").GetAlert()
	require.Len(t, a1.State.ExecutionHistory, 1)
	require.Equal(t, time.Date(2026, 10, 2, 0, 0, 1, 0, time.UTC), a1.State.ExecutionHistory[0].ExecutionTime.AsTime())
	res := a1.State.ExecutionHistory[0].Result
	require.Equal(t, runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR, res.Status)
	require.Contains(t, res.ErrorMessage, "verdict")
	emails := rt.Email.Sender.(*email.TestSender).Emails
	require.Len(t, emails, 1)
	require.Contains(t, emails[0].Body, "verdict")

	// The analysis ran in a session owned by the alert's "for" user, and only saw that user's rows
	catalog, release, err := rt.Catalog(t.Context(), id)
	require.NoError(t, err)
	defer release()
	sessions, err := catalog.FindAISessions(t.Context(), "owner-1", "")
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	messages, err := catalog.FindAIMessages(t.Context(), sessions[0].ID)
	require.NoError(t, err)
	var summary string
	for _, m := range messages {
		if m.Tool == ai.QueryMetricsViewSummaryName && m.Type == string(ai.MessageTypeResult) {
			summary = m.Content
		}
	}
	require.Contains(t, summary, "VisibleLand")
	require.NotContains(t, summary, "HiddenLand")
}

// alertAdmin is an admin service that returns alert metadata the way the admin service does for alerts that aren't created from an embed:
// email recipients get an open and an unsubscribe link, and anonymous recipients (e.g. Slack) get an open and an edit link.
// The alert's "for" user resolves to queryForAttributes.
type alertAdmin struct {
	drivers.AdminService // Not implemented; calls to methods that are not overridden panic
	queryForAttributes   map[string]any
}

func (a *alertAdmin) GetConfig(ctx context.Context) (*drivers.Config, error) {
	return &drivers.Config{}, nil
}

func (a *alertAdmin) GetAlertMetadata(ctx context.Context, alertName, ownerID string, emailRecipients []string, anonRecipients bool, annotations map[string]string, queryForUserID, queryForUserEmail string) (*drivers.AlertMetadata, error) {
	urls := make(map[string]drivers.AlertURLs)
	for _, recipient := range emailRecipients {
		urls[recipient] = drivers.AlertURLs{OpenURL: "https://example.com/open", UnsubscribeURL: "https://example.com/unsubscribe"}
	}
	if anonRecipients {
		urls[""] = drivers.AlertURLs{OpenURL: "https://example.com/open", EditURL: "https://example.com/edit"}
	}
	return &drivers.AlertMetadata{RecipientURLs: urls, QueryForAttributes: a.queryForAttributes}, nil
}
