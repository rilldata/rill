package slack

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/safehttp"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestSendAlertFail(t *testing.T) {
	var texts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Text string `json:"text"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		texts = append(texts, payload.Text)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	n, err := newNotifier("", safehttp.NewHTTPClient(true, time.Second), EncodeProps(nil, nil, []string{srv.URL}))
	require.NoError(t, err)

	status := &drivers.AlertStatus{
		DisplayName:   "Orders by country",
		ExecutionTime: time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC),
		Status:        runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL,
		FailColumns:   []string{"country", "Orders", "Orders (Δ%)"},
		OpenLink:      "https://example.com/open",
		EditLink:      "https://example.com/edit",
	}

	// A single row lists its fields
	status.FailRows = [][]string{{"US", "12.3k", "-8%"}}
	require.NoError(t, n.SendAlertStatus(status))
	require.Len(t, texts, 1)
	require.Contains(t, texts[0], "The first row that matched your alert criteria is:\n\n• *country*: US\n• *Orders*: 12.3k\n• *Orders (Δ%)*: -8%\n")
	require.NotContains(t, texts[0], "More rows matched")

	// Several rows are listed one per line, with values Slack would interpret as mentions escaped
	status.FailRows = [][]string{{"US", "12.3k", "-8%"}, {"<!channel>", "4.5k", "-12%"}}
	require.NoError(t, n.SendAlertStatus(status))
	require.Len(t, texts, 2)
	require.Contains(t, texts[1], "The rows that matched your alert criteria are listed by *country*:\n\n• *US*: Orders 12.3k, Orders (Δ%) -8%\n• *&lt;!channel&gt;*: Orders 4.5k, Orders (Δ%) -12%\n")
	require.NotContains(t, texts[1], "<!channel>")
	require.NotContains(t, texts[1], "More rows matched")

	// More rows matched than are listed
	status.FailRowsTruncated = true
	require.NoError(t, n.SendAlertStatus(status))
	require.Len(t, texts, 3)
	require.Contains(t, texts[2], "The first 2 rows that matched your alert criteria are listed by *country*:")
	require.Contains(t, texts[2], "More rows matched your alert criteria.")

	// An AI alert shows the analysis's reason instead of rows, and links to the analysis
	reason := strings.Repeat("Revenue fell 40% against the previous four weeks. ", 5)
	require.NoError(t, n.SendAlertStatus(&drivers.AlertStatus{
		DisplayName:   "Revenue drop",
		ExecutionTime: time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC),
		Status:        runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL,
		Reason:        reason,
		OpenLink:      "https://example.com/open?session_id=s1",
		EditLink:      "https://example.com/edit",
	}))
	require.Len(t, texts, 4)
	require.Contains(t, texts[3], "The AI analysis found that the condition holds:\n\n"+reason+"\n")
	require.Contains(t, texts[3], "<https://example.com/open?session_id=s1|View full analysis>")
	require.NotContains(t, texts[3], "matched your alert criteria")

	// An error's message is escaped too, since an AI alert's error carries the analysis's text, and so is the name the AI may have chosen
	require.NoError(t, n.SendAlertStatus(&drivers.AlertStatus{
		DisplayName:    "Revenue <!here> drop",
		ExecutionTime:  time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC),
		Status:         runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR,
		ExecutionError: "the AI analysis could not determine whether the condition holds: <!channel> has no revenue & cost data",
		EditLink:       "https://example.com/edit",
	}))
	require.Len(t, texts, 5)
	require.Contains(t, texts[4], "_the AI analysis could not determine whether the condition holds: &lt;!channel&gt; has no revenue &amp; cost data_")
	require.NotContains(t, texts[4], "<!channel>")
	require.Contains(t, texts[4], "*Revenue &lt;!here&gt; drop*")
}

func TestSendScheduledReport(t *testing.T) {
	var texts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Text string `json:"text"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		texts = append(texts, payload.Text)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	n, err := newNotifier("", safehttp.NewHTTPClient(true, time.Second), EncodeProps(nil, nil, []string{srv.URL}))
	require.NoError(t, err)

	// An AI report's summary and the name the AI may have chosen are escaped, so they can't mention people or add links
	require.NoError(t, n.SendScheduledReport(&drivers.ScheduledReport{
		DisplayName: "Weekly <!channel> report",
		ReportTime:  time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC),
		OpenLink:    "https://example.com/open",
		Summary:     "Revenue fell 40% <https://example.com|see why> & costs rose.",
	}))
	require.Len(t, texts, 1)
	require.Contains(t, texts[0], "*Weekly &lt;!channel&gt; report*")
	require.Contains(t, texts[0], "*Summary* Revenue fell 40% &lt;https://example.com|see why&gt; &amp; costs rose.")
	require.Contains(t, texts[0], "<https://example.com/open|Open in browser>")
	require.NotContains(t, texts[0], "<!channel>")
}

func TestWebhookHostAccess(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	report := &drivers.ScheduledReport{
		DisplayName: "Weekly orders",
		ReportTime:  time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC),
		OpenLink:    "https://example.com/open",
	}

	// Hosted runtimes must not post to the test server, which listens on a loopback address like internal services do
	n := openNotifier(t, "false", srv.URL)
	require.ErrorContains(t, n.SendScheduledReport(report), "private address")
	require.Equal(t, 0, requests)

	// Rill Developer may post to local servers
	n = openNotifier(t, "true", srv.URL)
	require.NoError(t, n.SendScheduledReport(report))
	require.Equal(t, 1, requests)
}

// openNotifier opens the slack driver with allow_host_access set like the runtime does for every connector,
// and returns a notifier that posts to the given webhook.
func openNotifier(t *testing.T, allowHostAccess, webhook string) drivers.Notifier {
	h, err := drivers.Open(t.Context(), "slack", "slack", "default", map[string]any{"allow_host_access": allowHostAccess}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, h.Close()) })
	n, err := h.AsNotifier(EncodeProps(nil, nil, []string{webhook}))
	require.NoError(t, err)
	return n
}

func TestSlackText(t *testing.T) {
	require.Equal(t, "a &amp; b &lt;c&gt;", slackText("a & b <c>"))

	long := strings.Repeat("x", slackTextMaxLen+10)
	truncated := slackText(long)
	require.Equal(t, slackTextMaxLen, len([]rune(truncated)))
	require.True(t, strings.HasSuffix(truncated, "…"))
}
