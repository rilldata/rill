package duckdb

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	activity "github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestSecretsIgnoreModelHostAccess checks that model properties cannot make a secret use the host's ambient credentials.
func TestSecretsIgnoreModelHostAccess(t *testing.T) {
	for _, driver := range []string{"s3", "azure"} {
		handle, err := drivers.Open(t.Context(), driver, driver, "instance", map[string]any{}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		opts := &drivers.ModelExecuteOptions{ModelExecutorOptions: &drivers.ModelExecutorOptions{
			ModelName: "model",
			Env: &drivers.ModelEnv{
				AllowHostAccess: false,
				AcquireConnector: func(ctx context.Context, name string) (drivers.Handle, func(), error) {
					return handle, func() {}, nil
				},
			},
		}}
		modelProps := map[string]any{"allow_host_access": true, "region": "us-east-1"}
		createSQL, _, _, err := generateSecretSQL(t.Context(), opts, driver, "", modelProps, false, zap.NewNop())
		require.NoError(t, err)
		require.NotContains(t, strings.ToUpper(createSQL), "CREDENTIAL_CHAIN", driver)

		// With host access, the ambient credentials are used as before.
		opts.Env.AllowHostAccess = true
		createSQL, _, _, err = generateSecretSQL(t.Context(), opts, driver, "", modelProps, false, zap.NewNop())
		require.NoError(t, err)
		require.Contains(t, strings.ToUpper(createSQL), "CREDENTIAL_CHAIN", driver)
		require.NoError(t, handle.Close())
	}
}

// TestAutoDetectedHTTPSecretScope checks that an https connector's headers are only sent to other URLs
// when the model selects the connector or the connector scopes its headers to the URL.
func TestAutoDetectedHTTPSecretScope(t *testing.T) {
	allowLocalServers(t)
	var mu sync.Mutex
	var authHeaders []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		mu.Unlock()
		http.ServeContent(w, r, "data.csv", time.Unix(0, 0), bytes.NewReader([]byte("x\n1\n")))
	}))
	defer server.Close()
	url := server.URL + "/public/data.csv"

	cases := []struct {
		name       string
		connector  map[string]any
		modelProps map[string]any
		wantHeader bool
	}{
		{
			name:       "auto-detected without path prefixes",
			connector:  map[string]any{"headers": map[string]any{"Authorization": "Bearer secret"}},
			wantHeader: false,
		},
		{
			name:       "auto-detected with matching path prefixes",
			connector:  map[string]any{"headers": map[string]any{"Authorization": "Bearer secret"}, "path_prefixes": []any{server.URL + "/public/"}},
			wantHeader: true,
		},
		{
			name:       "auto-detected with other path prefixes",
			connector:  map[string]any{"headers": map[string]any{"Authorization": "Bearer secret"}, "path_prefixes": []any{server.URL + "/private/"}},
			wantHeader: false,
		},
		{
			name:       "selected by the model",
			connector:  map[string]any{"headers": map[string]any{"Authorization": "Bearer secret"}},
			modelProps: map[string]any{"create_secrets_from_connectors": "my_https"},
			wantHeader: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			httpsHandle, err := drivers.Open(t.Context(), "https", "my_https", "instance", tc.connector, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
			require.NoError(t, err)
			defer httpsHandle.Close()

			mu.Lock()
			authHeaders = nil
			mu.Unlock()
			h := newHostedTestHandle(t, map[string]drivers.Handle{"my_https": httpsHandle})
			h.executeModel(t, fmt.Sprintf("SELECT * FROM read_csv(%s)", safeSQLString(url)), tc.modelProps)

			mu.Lock()
			defer mu.Unlock()
			require.NotEmpty(t, authHeaders)
			for _, header := range authHeaders {
				if tc.wantHeader {
					require.Equal(t, "Bearer secret", header)
				} else {
					require.Empty(t, header)
				}
			}
		})
	}
}

// TestAutoDetectedHTTPSecretScopeObjectStoreOutput checks the same for models that write DuckDB query results to object storage.
func TestAutoDetectedHTTPSecretScopeObjectStoreOutput(t *testing.T) {
	allowLocalServers(t)
	var mu sync.Mutex
	var authHeaders []string
	httpsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		mu.Unlock()
		http.ServeContent(w, r, "data.csv", time.Unix(0, 0), bytes.NewReader([]byte("x\n1\n")))
	}))
	defer httpsServer.Close()

	// A minimal S3 endpoint that accepts multipart uploads.
	s3Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Query().Has("uploads"):
			fmt.Fprint(w, `<InitiateMultipartUploadResult><Bucket>bucket</Bucket><Key>out.parquet</Key><UploadId>1</UploadId></InitiateMultipartUploadResult>`)
		case r.Method == http.MethodPut:
			w.Header().Set("ETag", `"etag"`)
		case r.Method == http.MethodPost:
			fmt.Fprint(w, `<CompleteMultipartUploadResult><Bucket>bucket</Bucket><Key>out.parquet</Key><ETag>"etag"</ETag></CompleteMultipartUploadResult>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer s3Server.Close()

	httpsHandle, err := drivers.Open(t.Context(), "https", "my_https", "instance", map[string]any{"headers": map[string]any{"Authorization": "Bearer secret"}}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer httpsHandle.Close()
	s3Handle, err := drivers.Open(t.Context(), "s3", "s3", "instance", map[string]any{
		"aws_access_key_id":     "test-key",
		"aws_secret_access_key": "test-secret",
		"endpoint":              s3Server.URL,
		"region":                "us-east-1",
	}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer s3Handle.Close()
	h := newHostedTestHandle(t, map[string]drivers.Handle{"my_https": httpsHandle, "s3": s3Handle})

	var connectors []*runtimev1.Connector
	for name, c := range h.connectors {
		connectors = append(connectors, &runtimev1.Connector{Name: name, Type: c.Driver()})
	}
	opts := &drivers.ModelExecutorOptions{
		ModelName:       "model",
		InputHandle:     h.handle,
		InputConnector:  "duckdb",
		OutputHandle:    s3Handle,
		OutputConnector: "s3",
		Env: &drivers.ModelEnv{
			AllowHostAccess: false,
			RepoRoot:        h.repoRoot,
			StageChanges:    true,
			Connectors:      connectors,
			AcquireConnector: func(ctx context.Context, name string) (drivers.Handle, func(), error) {
				return h.connectors[name], func() {}, nil
			},
		},
		PreliminaryInputProperties:  map[string]any{"sql": fmt.Sprintf("SELECT * FROM read_csv(%s)", safeSQLString(httpsServer.URL+"/public/data.csv"))},
		PreliminaryOutputProperties: map[string]any{"path": "s3://bucket/out.parquet"},
	}
	me, err := h.handle.AsModelExecutor("instance", opts)
	require.NoError(t, err)
	require.IsType(t, &selfToObjectStoreExecutor{}, me)
	_, err = me.Execute(t.Context(), &drivers.ModelExecuteOptions{
		ModelExecutorOptions: opts,
		InputProperties:      opts.PreliminaryInputProperties,
		OutputProperties:     opts.PreliminaryOutputProperties,
	})
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	require.NotEmpty(t, authHeaders)
	for _, header := range authHeaders {
		require.Empty(t, header)
	}
}
