package clickhouse

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestDownloadFile(t *testing.T) {
	ok := func(w http.ResponseWriter) {
		_, _ = w.Write([]byte("clickhouse"))
	}
	truncated := func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("click"))
	}
	status := func(code int) func(w http.ResponseWriter) {
		return func(w http.ResponseWriter) { w.WriteHeader(code) }
	}

	tests := []struct {
		name         string
		responses    []func(w http.ResponseWriter)
		wantErr      bool
		wantRequests int
	}{
		{name: "retries server errors", responses: []func(w http.ResponseWriter){status(http.StatusGatewayTimeout), ok}, wantRequests: 2},
		{name: "retries interrupted downloads", responses: []func(w http.ResponseWriter){truncated, ok}, wantRequests: 2},
		{name: "does not retry client errors", responses: []func(w http.ResponseWriter){status(http.StatusNotFound)}, wantErr: true, wantRequests: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Each request gets the next response; requests past the end repeat the last one.
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := int(requests.Add(1))
				tt.responses[min(n, len(tt.responses))-1](w)
			}))
			t.Cleanup(srv.Close)

			path := filepath.Join(t.TempDir(), "clickhouse")
			err := downloadFile(t.Context(), path, srv.URL)
			require.Equal(t, tt.wantRequests, int(requests.Load()))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "clickhouse", string(data))
		})
	}
}

func TestInstallReusesOnlyExecutableBinary(t *testing.T) {
	// With a cancelled ctx any download fails at once, so install only succeeds by reusing the existing file.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	tests := []struct {
		name   string
		mode   os.FileMode
		reused bool
	}{
		{name: "reuses an installed binary", mode: 0o755, reused: true},
		{name: "replaces an interrupted install", mode: 0o644, reused: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			destDir := t.TempDir()
			destPath := filepath.Join(destDir, embedVersion, "clickhouse")
			require.NoError(t, os.MkdirAll(filepath.Dir(destPath), 0o755))
			require.NoError(t, os.WriteFile(destPath, []byte("clickhouse"), tt.mode))

			path, err := (&embedClickHouse{}).install(ctx, destDir, zap.NewNop())
			if tt.reused {
				require.NoError(t, err)
				require.Equal(t, destPath, path)
				return
			}
			require.ErrorIs(t, err, context.Canceled)
		})
	}
}
