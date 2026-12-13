package https

import (
	"bytes"
	"compress/gzip"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestFilePathsHostAccess(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("Metadata-Flavor") != "Google" {
			http.Error(w, "missing header", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte("secret\n"))
	}))
	defer srv.Close()

	src := map[string]any{
		"path":    srv.URL + "/computeMetadata/v1/token.csv",
		"headers": map[string]any{"Metadata-Flavor": "Google"},
	}

	// Hosted runtimes must not download from the test server, which listens on a loopback address like internal services do
	fs := openFileStore(t, "false")
	_, _, err := fs.FilePaths(t.Context(), src)
	require.ErrorContains(t, err, "private address")
	require.Equal(t, 0, requests)

	// Rill Developer may download from local servers
	fs = openFileStore(t, "true")
	paths, release, err := fs.FilePaths(t.Context(), src)
	require.NoError(t, err)
	defer release()
	require.Len(t, paths, 1)
	data, err := os.ReadFile(paths[0])
	require.NoError(t, err)
	require.Equal(t, "secret\n", string(data))
	require.Equal(t, 1, requests)
}

// openFileStore opens the https driver with allow_host_access set like the runtime does for every connector.
func openFileStore(t *testing.T, allowHostAccess string) drivers.FileStore {
	h, err := drivers.Open(t.Context(), "https", "https", "default", map[string]any{"allow_host_access": allowHostAccess}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, h.Close()) })
	fs, ok := h.AsFileStore()
	require.True(t, ok)
	return fs
}

func TestCopyToTempFileLimit(t *testing.T) {
	// The HTTP client decompresses a gzip response transparently, so a small response can expand to a much larger file.
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	_, err := zw.Write(make([]byte, 8<<20))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.Less(t, compressed.Len(), 64<<10)

	tempFiles := func() []string {
		matches, err := filepath.Glob(filepath.Join(os.TempDir(), "*.csv.gz.test"))
		require.NoError(t, err)
		return matches
	}
	before := tempFiles()

	zr, err := gzip.NewReader(bytes.NewReader(compressed.Bytes()))
	require.NoError(t, err)
	_, err = copyToTempFile(zr, ".csv.gz.test", 1<<20)
	require.ErrorContains(t, err, "larger than the limit of 1048576 bytes")
	require.ElementsMatch(t, before, tempFiles(), "the partial file must be removed")

	// A file at the limit is kept whole.
	file, err := copyToTempFile(io.LimitReader(zeroReader{}, 1<<20), ".csv.gz.test", 1<<20)
	require.NoError(t, err)
	defer os.Remove(file)
	info, err := os.Stat(file)
	require.NoError(t, err)
	require.EqualValues(t, 1<<20, info.Size())

	// The largest limit doesn't overflow.
	file, err = copyToTempFile(io.LimitReader(zeroReader{}, 1024), ".csv.gz.test", math.MaxInt64)
	require.NoError(t, err)
	defer os.Remove(file)
	info, err = os.Stat(file)
	require.NoError(t, err)
	require.EqualValues(t, 1024, info.Size())
}

func TestFilePathsRedirectHeaders(t *testing.T) {
	var leaked bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = leaked || r.Header.Get("X-API-Key") != ""
		_, _ = w.Write([]byte("a\n"))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/data.csv", http.StatusFound)
	}))
	defer srv.Close()

	// The test servers listen on loopback.
	fs := openFileStore(t, "true")

	// A download without headers may follow a redirect to another origin.
	_, release, err := fs.FilePaths(t.Context(), map[string]any{"path": srv.URL + "/data.csv"})
	require.NoError(t, err)
	release()

	// A download with headers must not send them to another origin.
	_, _, err = fs.FilePaths(t.Context(), map[string]any{"path": srv.URL + "/data.csv", "headers": map[string]any{"X-API-Key": "secret"}})
	require.ErrorContains(t, err, "refusing to follow redirect to a different origin")
	require.False(t, leaked)
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestFilePathsSizeLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		if declared := r.URL.Query().Get("declare"); declared != "" {
			// Declare a length without sending it, to check that the limit applies before the download.
			w.Header().Set("Content-Length", declared)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, io.LimitReader(zeroReader{}, int64(size)))
	}))
	defer srv.Close()

	filePaths := func(config map[string]any, query string) error {
		// The test server listens on loopback.
		config["allow_host_access"] = true
		h, err := driver{}.Open(t.Context(), "", "test", config, nil, nil, zap.NewNop())
		require.NoError(t, err)
		fs, ok := h.AsFileStore()
		require.True(t, ok)
		paths, release, err := fs.FilePaths(t.Context(), map[string]any{"path": srv.URL + "/data.csv?" + query})
		if err == nil {
			require.Len(t, paths, 1)
			release()
		}
		return err
	}

	// The default limit applies to a declared length before anything is downloaded.
	err := filePaths(map[string]any{}, "size=4&declare="+strconv.Itoa(defaultMaxFileSizeBytes+1))
	// The error leaves out the query, which can hold credentials such as a signature.
	require.ErrorContains(t, err, "/data.csv: the file is larger than the limit of 536870912 bytes (see the connector's max_file_size_bytes)")

	// The connector's max_file_size_bytes overrides it, also when set from an environment variable as a string.
	config := map[string]any{"max_file_size_bytes": "1024"}
	require.NoError(t, filePaths(config, "size=1024"))
	require.ErrorContains(t, filePaths(config, "size=1025"), "the file is larger than the limit of 1024 bytes")
	require.NoError(t, filePaths(map[string]any{"max_file_size_bytes": 4096}, "size=2048"))
}
