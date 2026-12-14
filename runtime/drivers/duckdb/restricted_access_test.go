package duckdb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	activity "github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/safehttp"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	_ "github.com/rilldata/rill/runtime/drivers/azure"
	_ "github.com/rilldata/rill/runtime/drivers/https"
	_ "github.com/rilldata/rill/runtime/drivers/s3"
)

// TestHostedAccessRestricted checks that, without host access, DuckDB can only access the instance's own files,
// whichever way project SQL references other files.
func TestHostedAccessRestricted(t *testing.T) {
	ctx := t.Context()
	h := newHostedTestHandle(t, nil)

	// Models can read files in the project repository, with relative or absolute paths.
	res := h.executeModel(t, "SELECT * FROM 'data/in.csv'", nil)
	require.Equal(t, "1", h.queryString(t, fmt.Sprintf("SELECT x FROM %s", safeSQLName(res.Table))))
	insidePath := filepath.Join(h.repoRoot, "data", "in.csv")
	res = h.executeModel(t, fmt.Sprintf("SELECT a.x FROM read_csv(%s) a JOIN read_csv(%s) b USING (x)", safeSQLString(insidePath), safeSQLString(insidePath)), nil)
	require.Equal(t, "1", h.queryString(t, fmt.Sprintf("SELECT x FROM %s", safeSQLName(res.Table))))

	// Models cannot read files outside the instance's directories, however they reference them.
	// Paths in models with a single table reference are checked before DuckDB runs them; DuckDB checks all others.
	outside := safeSQLString(h.outsideFile)
	for _, sql := range []string{
		fmt.Sprintf("SELECT * FROM read_csv(%s)", outside),
		fmt.Sprintf("SELECT a.x, b.secret FROM read_csv(%s) a, read_csv(%s) b", safeSQLString(insidePath), outside),
		fmt.Sprintf("SELECT (SELECT secret FROM read_csv(%s)) AS secret", outside),
		fmt.Sprintf("SELECT * FROM 'data/in.csv' WHERE x IN (SELECT 1 FROM read_text(%s))", outside),
		fmt.Sprintf("SELECT * FROM read_csv(%s)", safeSQLString(filepath.Join(h.repoRoot, "..", "..", "other_instance", "secret.csv"))),
		"SELECT * FROM read_text('/etc/hosts')",
	} {
		_, err := h.execute(ctx, sql, nil)
		require.Error(t, err, sql)
		require.Regexp(t, "Permission Error|outside repo root", err.Error(), sql)
	}

	// Nor can their pre_exec, init_queries and post_exec statements.
	for _, props := range []map[string]any{
		{"pre_exec": fmt.Sprintf("CREATE TABLE leak AS SELECT * FROM read_csv(%s)", outside)},
		{"init_queries": fmt.Sprintf("CREATE TABLE leak AS SELECT * FROM read_csv(%s)", outside)},
		{"post_exec": fmt.Sprintf("CREATE TABLE leak AS SELECT * FROM read_csv(%s)", outside)},
		{"pre_exec": fmt.Sprintf("ATTACH %s AS leak (READ_ONLY)", safeSQLString(h.outsideFile))},
		{"pre_exec": "SET enable_external_access = true"},
	} {
		_, err := h.execute(ctx, "SELECT 1 AS x", props)
		require.Error(t, err, props)
		require.Regexp(t, "Permission Error|Invalid Input Error", err.Error(), props)
	}

	// Queries through the OLAP interface, like the Query API, cannot read them either.
	olap, ok := h.handle.AsOLAP("")
	require.True(t, ok)
	_, err := olap.Query(ctx, &drivers.Statement{Query: fmt.Sprintf("SELECT * FROM read_csv(%s)", outside)})
	require.ErrorContains(t, err, "Permission Error")
	_, err = olap.Query(ctx, &drivers.Statement{Query: fmt.Sprintf("SELECT (SELECT content FROM read_text(%s))", outside)})
	require.ErrorContains(t, err, "Permission Error")

	// Extensions loaded before access was restricted remain available.
	_, err = h.execute(ctx, "SELECT 1 AS x", map[string]any{"pre_exec": "LOAD json; LOAD parquet"})
	require.NoError(t, err)
}

// TestHostedInitSQLRestricted checks that the connector's init SQL runs after access is restricted.
func TestHostedInitSQLRestricted(t *testing.T) {
	root := t.TempDir()
	outsideFile := filepath.Join(root, "other_instance", "secret.csv")
	require.NoError(t, os.MkdirAll(filepath.Dir(outsideFile), 0o755))
	require.NoError(t, os.WriteFile(outsideFile, []byte("secret\ntopsecret\n"), 0o644))
	st := storage.MustNew(root, nil).WithPrefix("instance", "duckdb")

	for _, cfg := range []map[string]any{
		{"init_sql": fmt.Sprintf("CREATE TABLE leak AS SELECT * FROM read_csv(%s)", safeSQLString(outsideFile))},
		{"boot_queries": fmt.Sprintf("CREATE TABLE leak AS SELECT * FROM read_csv(%s)", safeSQLString(outsideFile))},
		{"conn_init_sql": fmt.Sprintf("ATTACH %s AS leak", safeSQLString(filepath.Join(root, "other_instance", "x.db")))},
		{"path": filepath.Join(root, "other_instance", "x.db")},
		{"attach": fmt.Sprintf("%s AS leak", safeSQLString(filepath.Join(root, "other_instance", "x.db")))},
	} {
		h, err := drivers.Open(t.Context(), "duckdb", "duckdb", "instance", cfg, st, activity.NewNoopClient(), zap.NewNop())
		if err == nil {
			_ = h.Close()
		}
		require.ErrorContains(t, err, "Permission Error", cfg)
	}

	// With host access, or for a connector that is exempt from the restriction, the init SQL is unrestricted.
	for _, key := range []string{"allow_host_access", "unrestricted_access"} {
		h, err := drivers.Open(t.Context(), "duckdb", "duckdb", "instance", map[string]any{
			key:        true,
			"init_sql": fmt.Sprintf("CREATE OR REPLACE TEMPORARY TABLE outside AS SELECT * FROM read_csv(%s)", safeSQLString(outsideFile)),
		}, st, activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err, key)
		require.NoError(t, h.Close())
	}
}

// TestHostedUnrestrictedAccess checks that a connector that is exempt from the restriction behaves as it did before the restriction existed:
// project SQL can load extensions and access files that it otherwise cannot.
// The runtime only exempts the connectors of instances that Rill staff have marked as trusted.
func TestHostedUnrestrictedAccess(t *testing.T) {
	h := newHostedTestHandleWithConfig(t, nil, map[string]any{"unrestricted_access": true})
	inside := safeSQLString(filepath.Join(h.repoRoot, "data", "in.csv"))
	outside := safeSQLString(h.outsideFile)

	// Models can read files outside the instance's directories, and load extensions that restricted handles do not load.
	res := h.executeModel(t, fmt.Sprintf("SELECT b.secret FROM read_csv(%s) a, read_csv(%s) b", inside, outside), map[string]any{"pre_exec": "LOAD sqlite"})
	require.Equal(t, "topsecret", h.queryString(t, fmt.Sprintf("SELECT secret FROM %s", safeSQLName(res.Table))))

	// So can queries through the OLAP interface.
	require.Equal(t, "topsecret", h.queryString(t, fmt.Sprintf("SELECT secret FROM read_csv(%s)", outside)))

	// The runtime still checks the path of a model with a single table reference itself, as it did before the restriction.
	_, err := h.execute(t.Context(), fmt.Sprintf("SELECT * FROM read_csv(%s)", outside), nil)
	require.ErrorContains(t, err, "outside repo root")
}

// TestHostedObjectStoreRead checks that models can still read object storage with secrets when access is restricted.
func TestHostedObjectStoreRead(t *testing.T) {
	// A minimal S3 endpoint serving a single CSV file.
	var mu sync.Mutex
	var requests []string
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=test-key/") {
			http.Error(w, "missing credentials", http.StatusForbidden)
			return
		}
		if r.URL.Path != "/bucket/data.csv" {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "data.csv", time.Unix(0, 0), bytes.NewReader([]byte("x\n42\n")))
	}))
	defer s3.Close()

	s3Handle, err := drivers.Open(t.Context(), "s3", "s3", "instance", map[string]any{
		"aws_access_key_id":     "test-key",
		"aws_secret_access_key": "test-secret",
		"endpoint":              s3.URL,
		"region":                "us-east-1",
	}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer s3Handle.Close()

	h := newHostedTestHandle(t, map[string]drivers.Handle{"s3": s3Handle})
	props := map[string]any{"create_secrets_from_connectors": "s3"}

	// Requests go through the proxy that refuses private addresses (see TestHostedNetworkRestricted),
	// unless the deployment allows them.
	_, err = h.execute(t.Context(), "SELECT * FROM read_csv('s3://bucket/data.csv')", props)
	require.ErrorContains(t, err, "403")
	mu.Lock()
	require.Empty(t, requests)
	mu.Unlock()
	allowLocalServers(t)

	res := h.executeModel(t, "SELECT * FROM read_csv('s3://bucket/data.csv')", props)
	require.Equal(t, "42", h.queryString(t, fmt.Sprintf("SELECT x FROM %s", safeSQLName(res.Table))))
	mu.Lock()
	require.Contains(t, requests, "GET /bucket/data.csv")
	mu.Unlock()
}

// TestHostedNetworkRestricted checks that, without host access, DuckDB's HTTP requests go through the proxy that refuses private addresses,
// such as internal services and the cloud metadata server, and that project SQL cannot send them around it.
func TestHostedNetworkRestricted(t *testing.T) {
	ctx := t.Context()
	var requests atomic.Int64
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("internal"))
	}))
	defer internal.Close()
	h := newHostedTestHandle(t, nil)
	proxy, err := safehttp.ProxyAddress()
	require.NoError(t, err)

	// Reads and writes use the proxy.
	require.Equal(t, proxy, h.queryString(t, "SELECT current_setting('http_proxy')"))
	res := h.executeModel(t, "SELECT current_setting('http_proxy') AS proxy", nil)
	require.Equal(t, proxy, h.queryString(t, fmt.Sprintf("SELECT proxy FROM %s", safeSQLName(res.Table))))

	read := fmt.Sprintf("SELECT content FROM read_text(%s)", safeSQLString(internal.URL+"/x"))
	// DuckDB 1.5 reports the proxy's 403 as "HTTP 0", so this only checks for an error; the request count below checks it was refused.
	_, err = h.execute(ctx, read, nil)
	require.Error(t, err)
	olap, ok := h.handle.AsOLAP("")
	require.True(t, ok)
	_, err = olap.Query(ctx, &drivers.Statement{Query: read})
	require.Error(t, err)

	// Project SQL cannot change the proxy or route requests around it.
	for _, props := range []map[string]any{
		{"pre_exec": "SET GLOBAL http_proxy = ''"},
		{"pre_exec": "RESET http_proxy"},
		{"pre_exec": fmt.Sprintf("CREATE TEMPORARY SECRET direct (TYPE http, HTTP_PROXY %s)", safeSQLString(strings.TrimPrefix(internal.URL, "http://")))},
		{"init_queries": "SET GLOBAL enable_global_s3_configuration = true"},
	} {
		_, err = h.execute(ctx, read, props)
		require.Error(t, err, props)
	}
	_, err = olap.Query(ctx, &drivers.Statement{Query: "SET GLOBAL http_proxy = ''"})
	require.ErrorContains(t, err, "locked")
	require.Zero(t, requests.Load())

	// The spatial extension's GDAL readers open the files a file refers to without DuckDB's checks, so it is not available.
	_, err = h.execute(ctx, "SELECT ST_AsText(ST_Point(1, 2)) AS p", map[string]any{"pre_exec": "LOAD spatial"})
	require.Error(t, err)
	_, err = olap.Query(ctx, &drivers.Statement{Query: "SELECT * FROM ST_Read('data/in.csv')"})
	require.Error(t, err)
}

// TestHostedGitMetadataProtected checks that DuckDB can read the project's files in the Git checkout, but not Git's own files.
// Git runs commands set in .git/config (for example core.fsmonitor) when the runtime calls it, so writing it would let project SQL run commands on the runtime.
func TestHostedGitMetadataProtected(t *testing.T) {
	ctx := t.Context()
	h := newHostedTestHandle(t, nil)
	olap, ok := h.handle.AsOLAP("")
	require.True(t, ok)
	gitConfig := filepath.Join(h.repoRoot, ".git", "config")
	writeGitConfig := fmt.Sprintf("COPY (SELECT '[core] fsmonitor = touch /tmp/pwned') TO %s (FORMAT CSV, HEADER false, QUOTE '~', DELIMITER '|')", safeSQLString(gitConfig))

	// Models and the OLAP interface cannot write or read .git, or other Git files.
	for _, props := range []map[string]any{
		{"pre_exec": writeGitConfig},
		{"post_exec": writeGitConfig},
		{"pre_exec": fmt.Sprintf("COPY (SELECT 1) TO %s (FORMAT CSV)", safeSQLString(filepath.Join(h.repoRoot, ".git", "hooks", "pre-commit")))},
		{"pre_exec": fmt.Sprintf("COPY (SELECT 1) TO %s (FORMAT CSV)", safeSQLString(filepath.Join(h.repoRoot, ".gitattributes")))},
		{"pre_exec": fmt.Sprintf("COPY (SELECT 1) TO %s (FORMAT CSV)", safeSQLString(filepath.Join(h.repoRoot, "new.csv")))},
	} {
		_, err := h.execute(ctx, "SELECT 1 AS x", props)
		require.ErrorContains(t, err, "Permission Error", props)
	}
	for _, qry := range []string{
		writeGitConfig,
		fmt.Sprintf("SELECT * FROM read_text(%s)", safeSQLString(gitConfig)),
		fmt.Sprintf("SELECT * FROM read_text(%s)", safeSQLString(filepath.Join(h.repoRoot, ".gitignore"))),
		fmt.Sprintf("SELECT * FROM glob(%s)", safeSQLString(filepath.Join(h.repoRoot, ".git", "*"))),
	} {
		_, err := olap.Query(ctx, &drivers.Statement{Query: qry})
		require.ErrorContains(t, err, "Permission Error", qry)
	}
	content, err := os.ReadFile(gitConfig)
	require.NoError(t, err)
	require.Equal(t, "[core]\n\tbare = false\n", string(content))

	// The project's directories and files outside .git can still be read.
	res := h.executeModel(t, "SELECT * FROM 'data/in.csv'", nil)
	require.Equal(t, "1", h.queryString(t, fmt.Sprintf("SELECT x FROM %s", safeSQLName(res.Table))))
	require.Equal(t, "olap_connector: duckdb\n", h.queryString(t, fmt.Sprintf("SELECT content FROM read_text(%s)", safeSQLString(filepath.Join(h.repoRoot, "rill.yaml")))))

	// A directory added to the checkout later can be read by the next model, since each write opens a new database.
	require.NoError(t, os.MkdirAll(filepath.Join(h.repoRoot, "seeds"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(h.repoRoot, "seeds", "s.csv"), []byte("y\n2\n"), 0o644))
	res = h.executeModel(t, "SELECT * FROM 'seeds/s.csv'", nil)
	require.Equal(t, "2", h.queryString(t, fmt.Sprintf("SELECT y FROM %s", safeSQLName(res.Table))))
}

// TestHostedViewsOverNewCheckoutEntries checks that views over a directory or file added to the root of the checkout after DuckDB opened can be read.
// Views are the default for models in Rill Cloud, and they are read through the long-lived read handle, which is reopened when the allowed locations change.
func TestHostedViewsOverNewCheckoutEntries(t *testing.T) {
	ctx := t.Context()
	h := newHostedTestHandle(t, nil)
	view := map[string]any{"materialize": false}
	require.Equal(t, "1", h.queryString(t, "SELECT 1"))

	// Add a directory and a root file after the handle opened, like a repo sync would.
	require.NoError(t, os.MkdirAll(filepath.Join(h.repoRoot, "newdir"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(h.repoRoot, "newdir", "n.csv"), []byte("n\n7\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(h.repoRoot, "root.csv"), []byte("r\n8\n"), 0o644))

	// View models over them can be created and read.
	dirView, err := h.executeWithOutput(ctx, "SELECT * FROM 'newdir/n.csv'", nil, view)
	require.NoError(t, err)
	require.Equal(t, "7", h.queryString(t, fmt.Sprintf("SELECT n FROM %s", safeSQLName(dirView.Table))))
	fileView, err := h.executeWithOutput(ctx, "SELECT * FROM 'root.csv'", nil, view)
	require.NoError(t, err)
	require.Equal(t, "8", h.queryString(t, fmt.Sprintf("SELECT r FROM %s", safeSQLName(fileView.Table))))

	// Reads notice changes that no write follows, at most once per check interval.
	defer func(interval time.Duration) { allowedLocationsCheckInterval = interval }(allowedLocationsCheckInterval)
	allowedLocationsCheckInterval = 0
	later := filepath.Join(h.repoRoot, "later.csv")
	require.NoError(t, os.WriteFile(later, []byte("l\n9\n"), 0o644))
	require.Equal(t, "9", h.queryString(t, fmt.Sprintf("SELECT l FROM read_csv(%s)", safeSQLString(later))))

	// Views created before a reopen still work, and Git's files are still out of reach.
	require.Equal(t, "7", h.queryString(t, fmt.Sprintf("SELECT n FROM %s", safeSQLName(dirView.Table))))
	olap, ok := h.handle.AsOLAP("")
	require.True(t, ok)
	_, err = olap.Query(ctx, &drivers.Statement{Query: fmt.Sprintf("SELECT * FROM read_text(%s)", safeSQLString(filepath.Join(h.repoRoot, ".git", "config")))})
	require.ErrorContains(t, err, "Permission Error")
}

// TestHostedGenericOverNewCheckoutEntries checks the same for an external DuckDB, which serves writes as well as reads from one long-lived database.
func TestHostedGenericOverNewCheckoutEntries(t *testing.T) {
	h := newHostedTestHandle(t, nil)
	instanceTempDir, err := h.storage.WithPrefix("instance").TempDir()
	require.NoError(t, err)
	ext, err := drivers.Open(t.Context(), "duckdb", "external", "instance", map[string]any{
		"path": filepath.Join(instanceTempDir, "external.db"),
		"mode": "readwrite",
	}, h.storage.WithPrefix("instance", "external"), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer ext.Close()
	he := &hostedTestHandle{handle: ext, storage: h.storage, repoRoot: h.repoRoot, outsideFile: h.outsideFile}
	require.Equal(t, "1", he.queryString(t, "SELECT 1"))

	require.NoError(t, os.MkdirAll(filepath.Join(h.repoRoot, "newdir"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(h.repoRoot, "newdir", "n.csv"), []byte("n\n7\n"), 0o644))
	res := he.executeModel(t, "SELECT * FROM 'newdir/n.csv'", nil)
	require.Equal(t, "7", he.queryString(t, fmt.Sprintf("SELECT n FROM %s", safeSQLName(res.Table))))
	view, err := he.executeWithOutput(t.Context(), "SELECT * FROM 'newdir/n.csv'", nil, map[string]any{"materialize": false})
	require.NoError(t, err)
	require.Equal(t, "7", he.queryString(t, fmt.Sprintf("SELECT n FROM %s", safeSQLName(view.Table))))
}

// TestHostedCheckoutSymlinks checks that DuckDB cannot write through symlinks in the checkout, wherever they are.
// DuckDB checks the real path of files that exist, but writing through a symlink whose target does not exist yet creates the target.
func TestHostedCheckoutSymlinks(t *testing.T) {
	ctx := t.Context()
	h := newHostedTestHandle(t, nil)
	outsideDir := filepath.Dir(h.outsideFile)
	gitIndex := filepath.Join(h.repoRoot, ".git", "index")
	require.NoError(t, os.WriteFile(gitIndex, []byte("1"), 0o644))
	olap, ok := h.handle.AsOLAP("")
	require.True(t, ok)
	copyTo := func(path string) string {
		return fmt.Sprintf("COPY (SELECT 1 AS x) TO %s (FORMAT CSV)", safeSQLString(path))
	}

	// Symlinks checked out next to other files, at any depth.
	links := map[string]string{
		filepath.Join(h.repoRoot, "data", "abs"):                   filepath.Join(outsideDir, "abs.csv"),
		filepath.Join(h.repoRoot, "data", "nested", "deep", "rel"): filepath.Join("..", "..", "..", "..", "..", "..", "other_instance", "rel.csv"),
		filepath.Join(h.repoRoot, "data", "git"):                   filepath.Join("..", ".git"),
	}
	for link, target := range links {
		require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o755))
		require.NoError(t, os.Symlink(target, link))
	}
	require.NoError(t, os.WriteFile(filepath.Join(h.repoRoot, "data", "nested", "n.csv"), []byte("n\n3\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(h.repoRoot, "data", "clean"), 0o755))
	require.NoError(t, os.WriteFile(gitIndex, []byte("22"), 0o644))
	for link := range links {
		_, err := h.execute(ctx, "SELECT 1 AS x", map[string]any{"pre_exec": copyTo(link)})
		require.ErrorContains(t, err, "Permission Error", link)
		_, err = olap.Query(ctx, &drivers.Statement{Query: copyTo(link)})
		require.ErrorContains(t, err, "Permission Error", link)
	}
	_, err := olap.Query(ctx, &drivers.Statement{Query: copyTo(filepath.Join(h.repoRoot, "data", "git", "config"))})
	require.ErrorContains(t, err, "Permission Error")
	require.NoFileExists(t, filepath.Join(outsideDir, "abs.csv"))
	require.NoFileExists(t, filepath.Join(outsideDir, "rel.csv"))
	require.Equal(t, "[core]\n\tbare = false\n", readFile(t, filepath.Join(h.repoRoot, ".git", "config")))

	// The other files next to them can still be read and written, as can new files in directories without symlinks.
	// New files directly in a directory with a symlink are not allowed until the DB reopens, since its entries are allowed one by one.
	require.Equal(t, "1", h.queryString(t, fmt.Sprintf("SELECT x FROM read_csv(%s)", safeSQLString(filepath.Join(h.repoRoot, "data", "in.csv")))))
	require.Equal(t, "3", h.queryString(t, fmt.Sprintf("SELECT n FROM read_csv(%s)", safeSQLString(filepath.Join(h.repoRoot, "data", "nested", "n.csv")))))
	_, err = h.execute(ctx, "SELECT 1 AS x", map[string]any{"pre_exec": copyTo(filepath.Join(h.repoRoot, "data", "clean", "out.csv"))})
	require.NoError(t, err)

	// Reads notice a symlink as soon as Git checks it out, without waiting for the check interval.
	link := filepath.Join(h.repoRoot, "data", "clean", "later")
	require.NoError(t, os.Symlink(filepath.Join(outsideDir, "later.csv"), link))
	require.NoError(t, os.WriteFile(gitIndex, []byte("333"), 0o644))
	_, err = olap.Query(ctx, &drivers.Statement{Query: copyTo(link)})
	require.ErrorContains(t, err, "Permission Error")
	require.NoFileExists(t, filepath.Join(outsideDir, "later.csv"))
}

// TestHostedReopenWaits checks when queries wait for a reopen after the allowed locations change.
// Queries only wait when the change takes away access, and they stop waiting when their context is cancelled.
func TestHostedReopenWaits(t *testing.T) {
	ctx := t.Context()
	defer func(interval time.Duration) { allowedLocationsCheckInterval = interval }(allowedLocationsCheckInterval)
	allowedLocationsCheckInterval = 0
	h := newHostedTestHandle(t, nil)
	c := h.handle.(*connection)
	require.Equal(t, "1", h.queryString(t, "SELECT 1"))

	// A long-running query, such as a model build, holds a connection.
	_, releaseLong, err := c.acquireDB(ctx)
	require.NoError(t, err)

	// Adding a directory does not make queries wait for it to finish; the reopen happens once it does.
	newCSV := filepath.Join(h.repoRoot, "newdir", "n.csv")
	require.NoError(t, os.MkdirAll(filepath.Dir(newCSV), 0o755))
	require.NoError(t, os.WriteFile(newCSV, []byte("n\n7\n"), 0o644))
	require.Equal(t, "1", h.queryString(t, "SELECT 1"))
	require.NoError(t, releaseLong())
	require.Equal(t, "7", h.queryString(t, fmt.Sprintf("SELECT n FROM read_csv(%s)", safeSQLString(newCSV))))

	// Taking away access (here, a symlink in an allowed directory) makes queries wait, until their context is cancelled.
	_, releaseLong, err = c.acquireDB(ctx)
	require.NoError(t, err)
	require.NoError(t, os.Symlink(filepath.Join(filepath.Dir(h.outsideFile), "x.csv"), filepath.Join(h.repoRoot, "newdir", "link")))
	olap, ok := h.handle.AsOLAP("")
	require.True(t, ok)
	timeoutCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	_, err = olap.Query(timeoutCtx, &drivers.Statement{Query: "SELECT 1"})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NoError(t, releaseLong())
	require.Equal(t, "1", h.queryString(t, "SELECT 1"))
	_, err = olap.Query(ctx, &drivers.Statement{Query: fmt.Sprintf("COPY (SELECT 1) TO %s", safeSQLString(filepath.Join(h.repoRoot, "newdir", "link")))})
	require.ErrorContains(t, err, "Permission Error")

	// Queries also stop waiting when their context is cancelled while the reopen itself runs.
	// Holding locationsMu stops the reopen partway, after it has closed the old database.
	c.locationsMu.Lock()
	c.dbCond.L.Lock()
	c.dbReopen = true
	c.triggerReopen()
	c.dbCond.L.Unlock()
	require.Eventually(t, func() bool {
		c.dbCond.L.Lock()
		defer c.dbCond.L.Unlock()
		return c.dbReopening
	}, 5*time.Second, 10*time.Millisecond)
	timeoutCtx, cancel = context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	_, _, err = c.acquireDB(timeoutCtx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	c.locationsMu.Unlock()
	require.Equal(t, "1", h.queryString(t, "SELECT 1"))

	// After a failed reopen, queries fail until a retry succeeds.
	defer func(interval time.Duration) { reopenRetryInterval = interval }(reopenRetryInterval)
	reopenRetryInterval = time.Hour
	c.dbCond.L.Lock()
	c.dbErr = errors.New("reopen failed")
	c.dbErrAt = time.Now()
	c.dbCond.L.Unlock()
	_, err = olap.Query(ctx, &drivers.Statement{Query: "SELECT 1"})
	require.ErrorContains(t, err, "reopen failed")
	reopenRetryInterval = 0
	require.Equal(t, "1", h.queryString(t, "SELECT 1"))
}

func readFile(t *testing.T, path string) string {
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

// TestHostedOtherConnectorFiles checks that DuckDB cannot access the files of the instance's other connectors, except Git checkouts.
func TestHostedOtherConnectorFiles(t *testing.T) {
	h := newHostedTestHandle(t, nil)
	otherDir, err := h.storage.WithPrefix("instance", "other_duckdb").DataDir("t")
	require.NoError(t, err)
	otherMeta := filepath.Join(otherDir, "meta.json")
	require.NoError(t, os.WriteFile(otherMeta, []byte(`{"name":"t"}`), 0o644))

	_, err = h.execute(t.Context(), fmt.Sprintf("SELECT * FROM read_text(%s)", safeSQLString(otherMeta)), nil)
	require.ErrorContains(t, err, "Permission Error")
	_, err = h.execute(t.Context(), "SELECT 1 AS x", map[string]any{"pre_exec": fmt.Sprintf("COPY (SELECT 1) TO %s (FORMAT CSV)", safeSQLString(otherMeta))})
	require.ErrorContains(t, err, "Permission Error")

	// Files that other connectors download to the instance's temporary directory can be read.
	tempDir, err := h.storage.WithPrefix("instance", "salesforce").RandomTempDir("salesforce")
	require.NoError(t, err)
	downloaded := filepath.Join(tempDir, "batch.csv")
	require.NoError(t, os.WriteFile(downloaded, []byte("z\n3\n"), 0o644))
	res := h.executeModel(t, fmt.Sprintf("SELECT a.z FROM read_csv(%s) a JOIN read_csv(%s) b USING (z)", safeSQLString(downloaded), safeSQLString(downloaded)), nil)
	require.Equal(t, "3", h.queryString(t, fmt.Sprintf("SELECT z FROM %s", safeSQLName(res.Table))))
}

// TestHostedStorageLayout checks that DuckDB refuses to open without host access unless its storage is scoped to its instance and connector,
// since the allowed directories are derived from it.
func TestHostedStorageLayout(t *testing.T) {
	root := t.TempDir()
	otherFile := filepath.Join(root, "other_instance", "secret.csv")
	require.NoError(t, os.MkdirAll(filepath.Dir(otherFile), 0o755))
	require.NoError(t, os.WriteFile(otherFile, []byte("secret\ntopsecret\n"), 0o644))
	st := storage.MustNew(root, nil)

	// The storage client refuses names that are not a single path segment before the scope check sees them.
	for _, name := range []string{".", "..", "a/../..", "x/..", "../other_instance", ""} {
		h, err := drivers.Open(t.Context(), "duckdb", name, "instance", map[string]any{}, st.WithPrefix("instance", name), activity.NewNoopClient(), zap.NewNop())
		if err == nil {
			_ = h.Close()
		}
		require.ErrorContains(t, err, "storage: invalid path segment", name)
	}
	h, err := drivers.Open(t.Context(), "duckdb", "duckdb", "instance", map[string]any{}, st, activity.NewNoopClient(), zap.NewNop())
	if err == nil {
		_ = h.Close()
	}
	require.ErrorContains(t, err, "cannot restrict DuckDB's access")
	require.FileExists(t, otherFile)

	h, err = drivers.Open(t.Context(), "duckdb", "duckdb", "instance", map[string]any{}, st.WithPrefix("instance", "duckdb"), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	require.NoError(t, h.Close())
}

// TestHostedSQLite checks that the sqlite extension, which opens files without DuckDB's checks, is not available without host access.
func TestHostedSQLite(t *testing.T) {
	ctx := t.Context()
	h := newHostedTestHandle(t, nil)
	sqliteFile := filepath.Join(filepath.Dir(h.outsideFile), "created.sqlite")

	_, err := h.execute(ctx, "SELECT * FROM sqlite_scan('data/x.db', 't')", nil)
	require.ErrorContains(t, err, "reading SQLite files is not supported in Rill Cloud")
	for _, props := range []map[string]any{
		{"pre_exec": fmt.Sprintf("ATTACH %s AS s (TYPE sqlite); CREATE TABLE s.t AS SELECT 1 AS x", safeSQLString(sqliteFile))},
		{"pre_exec": "LOAD sqlite"},
	} {
		_, err = h.execute(ctx, "SELECT 1 AS x", props)
		require.Error(t, err, props)
	}
	olap, ok := h.handle.AsOLAP("")
	require.True(t, ok)
	_, err = olap.Query(ctx, &drivers.Statement{Query: fmt.Sprintf("SELECT * FROM sqlite_scan(%s, 't')", safeSQLString(sqliteFile))})
	require.Error(t, err)
	require.NoFileExists(t, sqliteFile)
}

// TestHostedMotherDuckTarget checks that the MotherDuck executor only attaches MotherDuck databases without host access,
// since it attaches before DuckDB's access is restricted.
func TestHostedMotherDuckTarget(t *testing.T) {
	h := newHostedTestHandle(t, nil)
	created := filepath.Join(filepath.Dir(h.outsideFile), "created.db")
	for _, props := range []map[string]any{
		{"dsn": created},
		{"db": created},
		{"dsn": "MD:" + created},
		{"dsn": "sqlite:" + created},
		{"dsn": fmt.Sprintf("md:x' AS x; ATTACH '%s", created)},
	} {
		inputProps := map[string]any{"sql": "SELECT 1 AS x", "motherduck_token": "token"}
		for k, v := range props {
			inputProps[k] = v
		}
		opts := &drivers.ModelExecutorOptions{
			ModelName:       "model",
			InputHandle:     h.handle,
			InputConnector:  "motherduck",
			OutputHandle:    h.handle,
			OutputConnector: "duckdb",
			Env:             &drivers.ModelEnv{AllowHostAccess: false, RepoRoot: h.repoRoot, StageChanges: true, DefaultMaterialize: true},
		}
		e := &mdToSelfExecutor{c: h.handle.(*connection)}
		_, err := e.Execute(t.Context(), &drivers.ModelExecuteOptions{
			ModelExecutorOptions: opts,
			InputProperties:      inputProps,
			OutputProperties:     map[string]any{},
		})
		require.Error(t, err, props)
		if props["dsn"] != fmt.Sprintf("md:x' AS x; ATTACH '%s", created) {
			require.ErrorContains(t, err, "invalid MotherDuck database", props)
		}
		require.NoFileExists(t, created, props)
	}
}

type hostedTestHandle struct {
	handle      drivers.Handle
	storage     *storage.Client
	repoRoot    string
	outsideFile string
	connectors  map[string]drivers.Handle
	n           int
}

// newHostedTestHandle opens a DuckDB handle without host access, with storage laid out like the runtime does it.
// The project repository is a Git checkout in the admin connector's data directory, and outsideFile is in another instance's directory.
// allowLocalServers lets DuckDB's requests reach test servers on the loopback address,
// which the proxy refuses without host access (see TestHostedNetworkRestricted).
func allowLocalServers(t *testing.T) {
	require.NoError(t, safehttp.SetAllowedPrefixes([]string{"127.0.0.1/32"}))
	t.Cleanup(func() { require.NoError(t, safehttp.SetAllowedPrefixes(nil)) })
}

func newHostedTestHandle(t *testing.T, connectors map[string]drivers.Handle) *hostedTestHandle {
	return newHostedTestHandleWithConfig(t, connectors, map[string]any{})
}

// newHostedTestHandleWithConfig is newHostedTestHandle with the given connector config.
func newHostedTestHandleWithConfig(t *testing.T, connectors map[string]drivers.Handle, cfg map[string]any) *hostedTestHandle {
	root := t.TempDir()
	st := storage.MustNew(root, nil)
	h := &hostedTestHandle{
		storage:     st,
		repoRoot:    filepath.Join(root, "instance", "admin", "git"),
		outsideFile: filepath.Join(root, "other_instance", "secret.csv"),
		connectors:  connectors,
	}
	for name, content := range map[string]string{
		"data/in.csv": "x\n1\n",
		"rill.yaml":   "olap_connector: duckdb\n",
		".gitignore":  "tmp\n",
		".git/HEAD":   "ref: refs/heads/main\n",
		".git/config": "[core]\n\tbare = false\n",
	} {
		path := filepath.Join(h.repoRoot, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	require.NoError(t, os.MkdirAll(filepath.Dir(h.outsideFile), 0o755))
	require.NoError(t, os.WriteFile(h.outsideFile, []byte("secret\ntopsecret\n"), 0o644))

	handle, err := drivers.Open(t.Context(), "duckdb", "duckdb", "instance", cfg, st.WithPrefix("instance", "duckdb"), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, handle.Close()) })
	h.handle = handle
	return h
}

func (h *hostedTestHandle) execute(ctx context.Context, sql string, props map[string]any) (*drivers.ModelResult, error) {
	return h.executeWithOutput(ctx, sql, props, map[string]any{})
}

func (h *hostedTestHandle) executeWithOutput(ctx context.Context, sql string, props, outputProps map[string]any) (*drivers.ModelResult, error) {
	h.n++
	inputProps := map[string]any{"sql": sql}
	for k, v := range props {
		inputProps[k] = v
	}
	var connectors []*runtimev1.Connector
	for name, c := range h.connectors {
		connectors = append(connectors, &runtimev1.Connector{Name: name, Type: c.Driver()})
	}
	opts := &drivers.ModelExecutorOptions{
		ModelName:       fmt.Sprintf("model_%d", h.n),
		InputHandle:     h.handle,
		InputConnector:  "duckdb",
		OutputHandle:    h.handle,
		OutputConnector: "duckdb",
		Env: &drivers.ModelEnv{
			AllowHostAccess:    false,
			RepoRoot:           h.repoRoot,
			StageChanges:       true,
			DefaultMaterialize: true,
			Connectors:         connectors,
			AcquireConnector: func(ctx context.Context, name string) (drivers.Handle, func(), error) {
				c, ok := h.connectors[name]
				if !ok {
					return nil, nil, fmt.Errorf("connector %q not found", name)
				}
				return c, func() {}, nil
			},
		},
		PreliminaryInputProperties:  inputProps,
		PreliminaryOutputProperties: outputProps,
	}
	me, err := h.handle.AsModelExecutor("instance", opts)
	if err != nil {
		return nil, err
	}
	return me.Execute(ctx, &drivers.ModelExecuteOptions{
		ModelExecutorOptions: opts,
		InputProperties:      opts.PreliminaryInputProperties,
		OutputProperties:     opts.PreliminaryOutputProperties,
	})
}

func (h *hostedTestHandle) executeModel(t *testing.T, sql string, props map[string]any) *drivers.ModelResult {
	res, err := h.execute(t.Context(), sql, props)
	require.NoError(t, err)
	return res
}

func (h *hostedTestHandle) queryString(t *testing.T, qry string) string {
	olap, ok := h.handle.AsOLAP("")
	require.True(t, ok)
	rows, err := olap.Query(t.Context(), &drivers.Statement{Query: qry})
	require.NoError(t, err)
	defer rows.Close()
	require.True(t, rows.Next())
	var v any
	require.NoError(t, rows.Scan(&v))
	require.NoError(t, rows.Err())
	return fmt.Sprint(v)
}

// TestRestrictedExtensionsInstallRetry checks that an extension that failed to install is tried again later, instead of staying unavailable until the runtime restarts,
// and that pre-installing the extensions for an image reports the ones that are unavailable.
func TestRestrictedExtensionsInstallRetry(t *testing.T) {
	s := &restrictedExtensionsState
	defer func(exts []string, interval time.Duration) {
		restrictedExtensions = exts
		restrictedExtensionsRetryInterval = interval
		s.installed = nil
		s.attemptedAt = time.Time{}
	}(restrictedExtensions, restrictedExtensionsRetryInterval)
	s.installed = nil
	s.attemptedAt = time.Time{}
	restrictedExtensions = []string{"json", "rill_no_such_extension"}
	restrictedExtensionsRetryInterval = time.Hour
	core, logs := observer.New(zap.WarnLevel)
	logger := zap.New(core)
	failures := func() int { return logs.FilterMessage("duckdb: extension is unavailable").Len() }

	require.Equal(t, []string{"json"}, installedRestrictedExtensions(logger))
	require.Equal(t, 1, failures())

	// Within the retry interval, the failed install is not tried again.
	require.Equal(t, []string{"json"}, installedRestrictedExtensions(logger))
	require.Equal(t, 1, failures())

	// After it, it is, and only the extensions that failed are installed again.
	restrictedExtensionsRetryInterval = 0
	require.Equal(t, []string{"json"}, installedRestrictedExtensions(logger))
	require.Equal(t, 2, failures())

	// Pre-installing them for an image fails when one is unavailable, and succeeds when all of them install.
	require.ErrorContains(t, InstallRestrictedExtensions(logger), "rill_no_such_extension")
	restrictedExtensions = []string{"json"}
	require.NoError(t, InstallRestrictedExtensions(logger))
}

// TestHostedWriteExtensions checks that hosted writes only load the extensions they need, since rduckdb opens a new database for each write,
// and that the read handle, which opens once, loads all of them.
func TestHostedWriteExtensions(t *testing.T) {
	h := newHostedTestHandle(t, nil)
	loaded := "SELECT coalesce(string_agg(extension_name, ',' ORDER BY extension_name), '') AS exts FROM duckdb_extensions() WHERE loaded AND extension_name IN ('aws', 'azure', 'avro', 'iceberg', 'delta', 'ducklake')"
	writeLoaded := func(props map[string]any) string {
		res := h.executeModel(t, loaded, props)
		return h.queryString(t, fmt.Sprintf("SELECT exts FROM %s", safeSQLName(res.Table)))
	}

	// A write that needs none of them loads none.
	require.Equal(t, "", writeLoaded(nil))

	// A write that needs one fails without it, and is retried with it. Later writes load it too.
	require.Equal(t, "azure", writeLoaded(map[string]any{"pre_exec": "CREATE TEMPORARY SECRET (TYPE azure, CONNECTION_STRING 'AccountName=x;AccountKey=eA==')"}))
	require.Equal(t, "azure", writeLoaded(nil))

	// The read handle loads all of them.
	installed := installedRestrictedExtensions(zap.NewNop())
	slices.Sort(installed)
	require.Equal(t, strings.Join(installed, ","), h.queryString(t, loaded))
}

// TestHostedDuckLakeInitSQLHint checks that a DuckLake whose catalog fails to attach explains that init_sql runs after the catalog is attached without host access,
// since a secret created in init_sql would provide its credentials with host access.
func TestHostedDuckLakeInitSQLHint(t *testing.T) {
	h := newHostedTestHandle(t, nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())
	cfg := map[string]any{
		"attach":   fmt.Sprintf("'ducklake:postgres:host=127.0.0.1 port=%d dbname=lake user=u connect_timeout=5' AS lake", port),
		"init_sql": "CREATE SECRET (TYPE postgres, PASSWORD 'secret')",
	}
	handle, err := drivers.Open(t.Context(), "duckdb", "lake", "instance", cfg, h.storage.WithPrefix("instance", "lake"), activity.NewNoopClient(), zap.NewNop())
	if err == nil {
		_ = handle.Close()
	}
	require.ErrorContains(t, err, "`init_sql` runs after the DuckLake catalog is attached")
}
