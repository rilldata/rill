package reconcilers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

func TestAlertWebhookFailRows(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{AdminService: &alertAdmin{}})
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
-- @materialize: true
SELECT * FROM (VALUES ('Denmark'), ('Denmark'), ('Denmark'), ('Norway'), ('Norway'), ('Sweden')) AS t(country)
`,
		// The receiver is on a loopback address, so it must be listed
		"/connectors/webhook.yaml": `
type: connector
driver: webhook
allowed_url_prefixes:
  - ` + srv.URL + `
`,
		// The query doesn't reference a resource, so its result isn't cached and the alert gets the driver's values,
		// including a NaN, which has no JSON representation.
		"/alerts/a1.yaml": `
type: alert
display_name: Webhook alert
refs:
- type: Model
  name: bar
data:
  sql: |-
    SELECT * FROM (VALUES
      ('Denmark', 3, true, 'NaN'::DOUBLE),
      ('Norway', 2, true, 0.5::DOUBLE),
      ('Sweden', 1, true, 0.25::DOUBLE)
    ) AS t(country, total, flagged, ratio) ORDER BY total DESC
notify:
  rows_limit: 2
  webhook:
    urls:
      - ` + srv.URL + `/hook
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 4, 0, 0)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, bodies, 1)
	var payload struct {
		Data struct {
			Status            string           `json:"status"`
			FailRows          []map[string]any `json:"fail_rows"`
			FailRowsTruncated bool             `json:"fail_rows_truncated"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(bodies[0], &payload))
	require.Equal(t, "FAIL", payload.Data.Status)
	// Like the rows of a custom API, the values keep their JSON types, and a NaN becomes null
	require.Equal(t, []map[string]any{
		{"country": "Denmark", "total": 3.0, "flagged": true, "ratio": nil},
		{"country": "Norway", "total": 2.0, "flagged": true, "ratio": 0.5},
	}, payload.Data.FailRows)
	require.True(t, payload.Data.FailRowsTruncated)
}

func TestAlertWebhookFailRowsNotEncodable(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{AdminService: &alertAdmin{}})
	testruntime.PutFiles(t, rt, id, map[string]string{
		"/models/bar.sql": `
-- @materialize: true
SELECT 1 AS x
`,
		"/connectors/webhook.yaml": `
type: connector
driver: webhook
allowed_url_prefixes:
  - ` + srv.URL + `
`,
		// A timestamp after the year 9999 converts to a JSON value, but can't be encoded as JSON.
		"/alerts/a1.yaml": `
type: alert
display_name: Webhook alert
refs:
- type: Model
  name: bar
data:
  sql: |-
    SELECT * FROM (VALUES
      ('Denmark', NULL::TIMESTAMP),
      ('Norway', TIMESTAMP '10000-01-01 00:00:00')
    ) AS t(country, ts) ORDER BY country
notify:
  webhook:
    urls:
      - ` + srv.URL + `/hook
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 4, 0, 0)

	// The receiver still gets the FAIL event, without the rows.
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, bodies, 1)
	var payload struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(bodies[0], &payload))
	require.Equal(t, "FAIL", payload.Data["status"])
	require.NotContains(t, payload.Data, "fail_rows")

	// The execution records why the rows weren't sent.
	a1 := testruntime.GetResource(t, rt, id, runtime.ResourceKindAlert, "a1").GetAlert()
	require.Len(t, a1.State.ExecutionHistory, 1)
	require.Len(t, a1.State.ExecutionHistory[0].Result.Warnings, 1)
	require.Contains(t, a1.State.ExecutionHistory[0].Result.Warnings[0], "were not sent to webhooks")
}
