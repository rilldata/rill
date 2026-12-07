package ai_test

import (
	"testing"

	"github.com/rilldata/rill/runtime/ai"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

func TestValidExploreListsValidExplores(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"models/orders.yaml":          "type: model\nsql: SELECT now() AS event_time, 'Spain' AS country, 1 AS revenue\n",
			"metrics/orders_metrics.yaml": "version: 1\ntype: metrics_view\nmodel: orders\ntimeseries: event_time\ndimensions:\n- column: country\nmeasures:\n- name: revenue\n  expression: SUM(revenue)\n",
			"explores/orders.yaml":        "type: explore\nmetrics_view: orders_metrics\n",
			"explores/broken.yaml":        "type: explore\nmetrics_view: missing\n",
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 5, 1, 0)
	ctx := ai.WithSession(t.Context(), newSession(t, rt, instanceID))

	// The analyst may only know the metrics view's name; the explore without a valid spec can't be used, so it isn't suggested
	_, err := ai.ValidExplore(ctx, rt, "orders_metrics")
	require.EqualError(t, err, `explore "orders_metrics" not found: pass the name of one of the explores the user can access: orders (metrics view orders_metrics)`)

	// An explore that exists keeps its own error
	_, err = ai.ValidExplore(ctx, rt, "broken")
	require.ErrorContains(t, err, `explore "broken" is not valid`)
}

func TestCheckNotificationTemplate(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"notification_templates/acme.yaml":   "type: notification_template\ndisplay_name: Acme Media\n",
			"notification_templates/ops.yaml":    "type: notification_template\napplies_to: [alerts]\n",
			"notification_templates/broken.yaml": "type: notification_template\nreport:\n  subject: \"{{ .report.title }}\"\n",
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 1, 0)
	ctx := ai.WithSession(t.Context(), newSession(t, rt, instanceID))

	require.NoError(t, ai.CheckNotificationTemplate(ctx, rt, "acme", parser.NotificationKindReport))
	require.NoError(t, ai.CheckNotificationTemplate(ctx, rt, "ops", parser.NotificationKindAlert))

	// The errors list the templates the kind can use, so the model can pick one
	err := ai.CheckNotificationTemplate(ctx, rt, "ops", parser.NotificationKindReport)
	require.EqualError(t, err, `notification template "ops" doesn't apply to reports`)
	err = ai.CheckNotificationTemplate(ctx, rt, "Acme Media", parser.NotificationKindReport)
	require.EqualError(t, err, `notification template "Acme Media" not found: pass the name of one of the project's templates for reports: acme (Acme Media)`)
	err = ai.CheckNotificationTemplate(ctx, rt, "acme_alerts", parser.NotificationKindAlert)
	require.EqualError(t, err, `notification template "acme_alerts" not found: pass the name of one of the project's templates for alerts: acme (Acme Media), ops (Ops)`)
	err = ai.CheckNotificationTemplate(ctx, rt, "broken", parser.NotificationKindReport)
	require.ErrorContains(t, err, `notification template "broken" has errors: `)
}

func TestCheckSlackConfigured(t *testing.T) {
	cases := []struct {
		name       string
		variables  map[string]string
		files      map[string]string
		configured bool
	}{
		{name: "no Slack connector"},
		{name: "an unrelated Slack variable", variables: map[string]string{"connector.slack.channel": "alerts"}},
		{name: "a bot token variable", variables: map[string]string{"connector.slack.bot_token": "xoxb-test"}, configured: true},
		{name: "a connector with an empty bot token", files: map[string]string{"connectors/slack.yaml": "type: connector\ndriver: slack\nbot_token: \"\"\n"}},
		{name: "a connector whose bot token variable isn't set", files: map[string]string{"connectors/slack.yaml": "type: connector\ndriver: slack\nbot_token: \"{{ .env.slack_bot_token }}\"\n"}},
		{
			name:       "a connector with a bot token",
			files:      map[string]string{"connectors/slack.yaml": "type: connector\ndriver: slack\nbot_token: \"{{ .env.slack_bot_token }}\"\n"},
			variables:  map[string]string{"slack_bot_token": "xoxb-test"},
			configured: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{Files: tc.files, Variables: tc.variables})
			ctx := ai.WithSession(t.Context(), newSession(t, rt, instanceID))

			// Without Slack recipients, there's nothing to check
			require.NoError(t, ai.CheckSlackConfigured(ctx, rt, &ai.Recipients{Emails: []string{"user@example.com"}}))

			err := ai.CheckSlackConfigured(ctx, rt, &ai.Recipients{SlackChannels: []string{"sales-ops"}})
			if tc.configured {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "doesn't have Slack configured")
			}
		})
	}
}
