package bigquery

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cloud.google.com/go/bigquery"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"golang.org/x/sync/semaphore"
	"google.golang.org/api/option"
)

func TestToBigQueryLabels(t *testing.T) {
	manyAttrs := make(map[string]string)
	for i := range 70 {
		manyAttrs[fmt.Sprintf("key_%02d", i)] = "v"
	}

	tests := []struct {
		name  string
		attrs map[string]string
		want  map[string]string
	}{
		{
			name:  "sanitizes keys and values",
			attrs: map[string]string{"Rill.User": "Jane.Doe@Example.com", "team-id": "a_b-9", "dept": "<no value>", "empty": ""},
			want:  map[string]string{"rill_user": "jane_doe_example_com", "team-id": "a_b-9", "dept": "_no_value_", "empty": ""},
		},
		{
			name:  "truncates to 63 characters",
			attrs: map[string]string{strings.Repeat("k", 70): strings.Repeat("v", 70)},
			want:  map[string]string{strings.Repeat("k", 63): strings.Repeat("v", 63)},
		},
		{
			name:  "skips keys not starting with a letter",
			attrs: map[string]string{"1st": "a", "_x": "b", "ok": "c"},
			want:  map[string]string{"ok": "c"},
		},
		{
			name:  "first key in sorted order wins a collision",
			attrs: map[string]string{"User": "a", "user": "b"},
			want:  map[string]string{"user": "a"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, toBigQueryLabels(tt.attrs))
		})
	}

	labels := toBigQueryLabels(manyAttrs)
	require.Len(t, labels, 64)
	require.Contains(t, labels, "key_63")
	require.NotContains(t, labels, "key_64")
}

func TestQuerySendsLabels(t *testing.T) {
	// The live test service account can't list jobs to read labels back,
	// so this captures the jobs.query request instead.
	var labels map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/queries") {
			http.Error(w, "unexpected request "+r.Method+" "+r.URL.Path, http.StatusBadRequest)
			return
		}
		var req struct {
			Labels map[string]string `json:"labels"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		labels = req.Labels
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"jobComplete": true,
			"jobReference": {"projectId": "test-project", "jobId": "test-job"},
			"schema": {"fields": [{"name": "x", "type": "INTEGER"}]},
			"rows": [{"f": [{"v": "1"}]}],
			"totalRows": "1"
		}`))
	}))
	t.Cleanup(srv.Close)

	client, err := bigquery.NewClient(t.Context(), "test-project", option.WithEndpoint(srv.URL), option.WithoutAuthentication())
	require.NoError(t, err)
	t.Cleanup(func() { client.Close() })
	c := &Connection{
		config:   &configProperties{},
		logger:   zap.NewNop(),
		client:   client,
		clientMu: semaphore.NewWeighted(1),
	}

	res, err := c.Query(t.Context(), &drivers.Statement{
		Query:           "SELECT 1 AS x",
		QueryAttributes: map[string]string{"Rill.User": "Jane.Doe@Example.com"},
	})
	require.NoError(t, err)
	require.NoError(t, res.Close())
	require.Equal(t, map[string]string{"rill_user": "jane_doe_example_com"}, labels)
}
