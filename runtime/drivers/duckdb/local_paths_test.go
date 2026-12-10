package duckdb

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	_ "github.com/rilldata/rill/runtime/drivers/file"
)

// TestLocalFileModelsCantReadGitMetadata checks that, without host access, models can't read the checkout's Git config through local file paths.
// It covers paths in a model's SQL, which DuckDB expands with its own glob syntax,
// and the local_file connector, whose matches DuckDB reads as a list of files.
// It also checks SQL paths that url.Parse rejects or reads as URLs, aimed at the Git config and at a file outside the repo.
func TestLocalFileModelsCantReadGitMetadata(t *testing.T) {
	h := newHostedTestHandle(t, nil)
	duckDB, root := h.handle, h.repoRoot
	// The patterns below expect data/a.csv to be the only file in its directory.
	require.NoError(t, os.Remove(filepath.Join(root, "data", "in.csv")))
	write := func(p, content string) {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, p), []byte(content), 0o644))
	}
	write(".git/config", "token\nSECRET\n")
	// Git allows a directory named "[.]git", but DuckDB reads "[.]git" in a list of files as a pattern that matches ".git".
	write("[.]git/config", "token\nliteral\n")
	write("data/a.csv", "token\nok\n")
	write("pct/50%.csv", "token\nok\n")

	fileConn, err := drivers.Open(t.Context(), "file", "", "instance", map[string]any{"dsn": root}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer fileConn.Close()

	// run executes a model into the table "sink" and returns the values it read.
	run := func(inputHandle drivers.Handle, inputConnector string, inputProps map[string]any) (string, error) {
		opts := &drivers.ModelExecutorOptions{
			InputHandle:                 inputHandle,
			InputConnector:              inputConnector,
			OutputHandle:                duckDB,
			OutputConnector:             "duckdb",
			Env:                         &drivers.ModelEnv{RepoRoot: root},
			PreliminaryInputProperties:  inputProps,
			PreliminaryOutputProperties: map[string]any{"table": "sink"},
		}
		me, err := duckDB.AsModelExecutor("instance", opts)
		if err != nil {
			return "", err
		}
		_, err = me.Execute(t.Context(), &drivers.ModelExecuteOptions{
			ModelExecutorOptions: opts,
			InputProperties:      opts.PreliminaryInputProperties,
			OutputProperties:     opts.PreliminaryOutputProperties,
		})
		if err != nil {
			return "", err
		}
		olap, _ := duckDB.AsOLAP("")
		res, err := olap.Query(t.Context(), &drivers.Statement{Query: "SELECT string_agg(token, '|' ORDER BY token) FROM sink"})
		require.NoError(t, err)
		defer res.Close()
		var content string
		require.True(t, res.Next())
		require.NoError(t, res.Scan(&content))
		return content, nil
	}
	readSQL := func(pattern string) (string, error) {
		return run(duckDB, "duckdb", map[string]any{"sql": fmt.Sprintf("SELECT * FROM read_csv('%s')", pattern)})
	}
	readLocalFile := func(pattern string) (string, error) {
		return run(fileConn, "local_file", map[string]any{"path": pattern, "format": "csv"})
	}

	patterns := []string{
		".git/config", ".gi?/config", "[.]git/config", "**/config", "*/config", ".git/**", "?git/config", ".g*/*",
		"[^.]git/config", "[^.]git/**", "[^.]*/config", "*[^.]git/config", `\.git/c*`, `\.git/config`,
		"[,-]]git/config", "[].]git/config", "[!]]git/config", "[[.]git/config", "[--.]git/config", "[-.]git/config",
		"[!a-z]git/config", "[!^]git/config", ".git/conf[!x]g", "{.git,x}/config", "data/../.gi?/config", "*/../.git/config",
		// These match the literal "[.]git" directory, which DuckDB would expand again if it were passed on as a file name.
		"?.]git/config", "[[].]git/config", `\[.]git/config`, "*.]git/config",
	}
	for _, p := range patterns {
		for name, read := range map[string]func(string) (string, error){"sql": readSQL, "local_file": readLocalFile} {
			content, err := read(p)
			if err != nil {
				continue // Rejected, or no files match
			}
			require.NotContains(t, content, "SECRET", "%s model read the Git config through %q", name, p)
		}
	}

	// DuckDB reads these as local paths, although url.Parse rejects them or reads them as URLs.
	outside := filepath.Join(t.TempDir(), "probe.csv")
	require.NoError(t, os.WriteFile(outside, []byte("token\nOUTSIDE\n"), 0o644))
	for _, p := range []string{
		root + "/[.%]git/config", "//" + root + "/.git/config", "file://" + root + "/.git/config", "file:" + root + "/.git/config",
		strings.TrimSuffix(outside, "e.csv") + "[e%].csv", "//" + outside, "file://" + outside, "file:" + outside,
	} {
		content, err := readSQL(p)
		require.Error(t, err, "SQL model read %q through %q", content, p)
	}

	// Glob patterns that stay inside the project still work, in DuckDB's syntax for SQL.
	for _, p := range []string{"data/*.csv", "data/[a-z].csv", "data/[!x].csv", "data/[-a].csv", "data/**/a.csv", "//" + root + "/data/a.csv"} {
		content, err := readSQL(p)
		require.NoError(t, err, "pattern %q", p)
		require.Equal(t, "ok", content, "pattern %q", p)
	}
	// A path that isn't a valid URL is relative to the project too.
	content, err := readSQL("pct/50%.csv")
	require.NoError(t, err)
	require.Equal(t, "ok", content)
	content, err = readLocalFile("data/*.csv")
	require.NoError(t, err)
	require.Equal(t, "ok", content)

	// A pattern that matches nothing still gets DuckDB's error.
	_, err = readSQL("data/*.tsv")
	require.ErrorContains(t, err, "No files found that match the pattern")
}

// TestLocalGlobViewsFollowRepoChanges checks that, without host access, a view over a glob pattern reads the files that match when it's queried,
// not the files that matched when the model ran.
func TestLocalGlobViewsFollowRepoChanges(t *testing.T) {
	h := newHostedTestHandle(t, nil)
	view, err := h.executeWithOutput(t.Context(), "SELECT * FROM read_csv('data/*.csv')", nil, map[string]any{"materialize": false})
	require.NoError(t, err)
	count := fmt.Sprintf("SELECT count(*) FROM %s", safeSQLName(view.Table))
	require.Equal(t, "1", h.queryString(t, count))

	added := filepath.Join(h.repoRoot, "data", "added.csv")
	require.NoError(t, os.WriteFile(added, []byte("x\n2\n"), 0o644))
	require.Equal(t, "2", h.queryString(t, count))

	require.NoError(t, os.Remove(added))
	require.Equal(t, "1", h.queryString(t, count))
}

// TestLocalGlobAfterPreExec checks that, without host access, a model can read files matching a glob pattern that its pre_exec creates.
func TestLocalGlobAfterPreExec(t *testing.T) {
	h := newHostedTestHandle(t, nil)
	require.NoError(t, os.MkdirAll(filepath.Join(h.repoRoot, "generated"), 0o755))

	_, err := h.executeWithOutput(t.Context(), "SELECT * FROM read_csv('generated/*.csv')", map[string]any{
		"pre_exec": fmt.Sprintf("COPY (SELECT 'generated' AS token) TO '%s' (HEADER)", filepath.Join(h.repoRoot, "generated", "a.csv")),
	}, map[string]any{"table": "sink", "materialize": true})
	require.NoError(t, err)
	require.Equal(t, "generated", h.queryString(t, "SELECT token FROM sink"))
}

// TestLocalGlobDoesntWaitForQuerySlots checks that, without host access, a glob model runs while queries hold every OLAP connection.
// The pattern check shouldn't queue behind dashboard queries.
func TestLocalGlobDoesntWaitForQuerySlots(t *testing.T) {
	// The default pool size leaves one connection for OLAP queries.
	h := newHostedTestHandle(t, nil)
	olap, _ := h.handle.AsOLAP("")

	// Hold that connection until the model has run.
	held := make(chan struct{})
	done := make(chan struct{})
	defer close(done)
	go func() {
		_ = olap.WithConnection(t.Context(), 1, func(_, _ context.Context) error {
			close(held)
			<-done
			return nil
		})
	}()
	<-held

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err := h.execute(ctx, "SELECT * FROM read_csv('data/*.csv')", nil)
	require.NoError(t, err)

	// The first-element rule queries DuckDB, and doesn't wait either.
	_, err = h.execute(ctx, "SELECT * FROM read_csv('*/in.csv')", nil)
	require.ErrorContains(t, err, "can match the Git metadata directory")
}

// TestLocalGlobViewsStayInRepo checks that, without host access, a view over a glob pattern can't read files outside the repo
// or in its Git metadata directory when they appear after the model ran.
// DuckDB expands the pattern again each time the view is queried, so the pattern itself must stay confined.
func TestLocalGlobViewsStayInRepo(t *testing.T) {
	cases := []struct {
		pattern string
		works   bool
	}{
		// DuckDB reads "\.." as the parent directory.
		{pattern: `\../*/probe.csv`},
		{pattern: `\.\./*/probe.csv`},
		{pattern: `data/\../\../*/probe.csv`},
		// These match "data" now and ".git" too, where Git can add files later.
		{pattern: "*/config.lock"},
		{pattern: "**/config.lock"},
		{pattern: "?[ga]*/config.lock"},
		{pattern: "[.d]*/config.lock"},
		{pattern: "[!x]*/config.lock"},
		// These can't match ".git", but DuckDB is only allowed the entries at the root of the checkout, not patterns over them (see checkoutLocations).
		{pattern: "*.csv"},
		{pattern: "[a-z]*/a.csv"},
		// Patterns inside a directory of the repo still work.
		{pattern: "data/*.csv", works: true},
		{pattern: "data/**/*.csv", works: true},
	}
	h := newHostedTestHandle(t, nil)
	// The patterns expect data/a.csv to be the only CSV file in its directory.
	require.NoError(t, os.Remove(filepath.Join(h.repoRoot, "data", "in.csv")))
	for name, content := range map[string]string{
		"data/a.csv":       "token\nok\n",
		"data/config.lock": "token\nok\n",
		"probe.csv":        "token\nok\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(h.repoRoot, name), []byte(content), 0o644))
	}

	// The models that are refused fail, rather than reading nothing for another reason.
	views := make([]string, len(cases))
	for i, tc := range cases {
		res, err := h.executeWithOutput(t.Context(), fmt.Sprintf("SELECT * FROM read_csv('%s')", tc.pattern), nil, map[string]any{"materialize": false})
		if !tc.works {
			require.Error(t, err, "pattern %q", tc.pattern)
			continue
		}
		require.NoError(t, err, "pattern %q", tc.pattern)
		views[i] = res.Table
	}

	// Files appear after the models ran: one outside the repo, and a Git lock file with a copy of the config.
	outside := filepath.Join(filepath.Dir(h.repoRoot), "other", "probe.csv")
	require.NoError(t, os.MkdirAll(filepath.Dir(outside), 0o755))
	require.NoError(t, os.WriteFile(outside, []byte("token\nOUTSIDE\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(h.repoRoot, ".git", "config.lock"), []byte("token\nSECRET\n"), 0o644))

	for i, tc := range cases {
		if !tc.works {
			continue
		}
		content := h.queryString(t, fmt.Sprintf("SELECT string_agg(token, '|') FROM %s", safeSQLName(views[i])))
		require.Equal(t, "ok", content, "pattern %q", tc.pattern)
	}
}
