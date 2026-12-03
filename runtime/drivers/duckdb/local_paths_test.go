package duckdb_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	_ "github.com/rilldata/rill/runtime/drivers/file"
	_ "github.com/rilldata/rill/runtime/resolvers"
)

// TestLocalFileModelsCantReadGitMetadata checks that, without host access, models can't read the checkout's Git config through local file paths.
// It covers paths in a model's SQL, which DuckDB expands with its own glob syntax,
// and the local_file connector, whose matches DuckDB reads as a list of files.
// It also checks SQL paths that url.Parse rejects or reads as URLs, aimed at the Git config and at a file outside the repo.
func TestLocalFileModelsCantReadGitMetadata(t *testing.T) {
	root := t.TempDir()
	write := func(p, content string) {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, p), []byte(content), 0o644))
	}
	write(".git/config", "token\nSECRET\n")
	// Git allows a directory named "[.]git", but DuckDB reads "[.]git" in a list of files as a pattern that matches ".git".
	write("[.]git/config", "token\nliteral\n")
	write("data/a.csv", "token\nok\n")
	write("pct/50%.csv", "token\nok\n")

	duckDB, err := drivers.Open(t.Context(), "duckdb", "", "default", map[string]any{"data_dir": t.TempDir()}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer duckDB.Close()
	fileConn, err := drivers.Open(t.Context(), "file", "", "default", map[string]any{"dsn": root}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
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
		me, err := duckDB.AsModelExecutor("default", opts)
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
	readFile := func(pattern string) (string, error) {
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
		for name, read := range map[string]func(string) (string, error){"sql": readSQL, "local_file": readFile} {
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
	content, err = readFile("data/*.csv")
	require.NoError(t, err)
	require.Equal(t, "ok", content)

	// A pattern that matches nothing still gets DuckDB's error.
	_, err = readSQL("missing/*.csv")
	require.ErrorContains(t, err, "No files found that match the pattern")
}

// TestLocalGlobViewsFollowRepoChanges checks that, without host access, a view over a glob pattern reads the files that match when it's queried,
// not the files that matched when the model ran.
func TestLocalGlobViewsFollowRepoChanges(t *testing.T) {
	model := `
type: model
materialize: false
sql: SELECT * FROM read_csv('data/*.csv')
`
	t.Run("added file", func(t *testing.T) {
		rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
			Files:             map[string]string{"data/a.csv": "token\na\n", "models/m.yaml": model},
			DisableHostAccess: true,
		})
		testruntime.ReconcileParserAndWait(t, rt, id)
		testruntime.RequireReconcileState(t, rt, id, 2, 0, 0)
		testruntime.RequireOLAPTableCount(t, rt, id, "m", 1)

		testruntime.PutFiles(t, rt, id, map[string]string{"data/b.csv": "token\nb\n"})
		testruntime.ReconcileParserAndWait(t, rt, id)
		testruntime.RequireOLAPTableCount(t, rt, id, "m", 2)
	})

	t.Run("removed file", func(t *testing.T) {
		rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
			Files:             map[string]string{"data/a.csv": "token\na\n", "data/b.csv": "token\nb\n", "models/m.yaml": model},
			DisableHostAccess: true,
		})
		testruntime.ReconcileParserAndWait(t, rt, id)
		testruntime.RequireReconcileState(t, rt, id, 2, 0, 0)
		testruntime.RequireOLAPTableCount(t, rt, id, "m", 2)

		testruntime.DeleteFiles(t, rt, id, "data/b.csv")
		testruntime.ReconcileParserAndWait(t, rt, id)
		testruntime.RequireOLAPTableCount(t, rt, id, "m", 1)
	})
}

// TestLocalGlobAfterPreExec checks that, without host access, a model can read files matching a glob pattern that its pre_exec creates.
func TestLocalGlobAfterPreExec(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "generated"), 0o755))

	duckDB, err := drivers.Open(t.Context(), "duckdb", "", "default", map[string]any{"data_dir": t.TempDir()}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer duckDB.Close()

	opts := &drivers.ModelExecutorOptions{
		InputHandle:     duckDB,
		InputConnector:  "duckdb",
		OutputHandle:    duckDB,
		OutputConnector: "duckdb",
		Env:             &drivers.ModelEnv{RepoRoot: root},
		PreliminaryInputProperties: map[string]any{
			"pre_exec": fmt.Sprintf("COPY (SELECT 'generated' AS token) TO '%s' (HEADER)", filepath.Join(root, "generated", "a.csv")),
			"sql":      "SELECT * FROM read_csv('generated/*.csv')",
		},
		PreliminaryOutputProperties: map[string]any{"table": "sink", "materialize": true},
	}
	me, err := duckDB.AsModelExecutor("default", opts)
	require.NoError(t, err)
	_, err = me.Execute(t.Context(), &drivers.ModelExecuteOptions{
		ModelExecutorOptions: opts,
		InputProperties:      opts.PreliminaryInputProperties,
		OutputProperties:     opts.PreliminaryOutputProperties,
	})
	require.NoError(t, err)

	olap, _ := duckDB.AsOLAP("")
	res, err := olap.Query(t.Context(), &drivers.Statement{Query: "SELECT token FROM sink"})
	require.NoError(t, err)
	defer res.Close()
	var token string
	require.True(t, res.Next())
	require.NoError(t, res.Scan(&token))
	require.Equal(t, "generated", token)
}

// TestLocalGlobDoesntWaitForQuerySlots checks that, without host access, a glob model runs while queries hold every OLAP connection.
// The pattern check shouldn't queue behind dashboard queries.
func TestLocalGlobDoesntWaitForQuerySlots(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "data"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "data", "a.csv"), []byte("token\nok\n"), 0o644))

	// The default pool size leaves one connection for OLAP queries.
	duckDB, err := drivers.Open(t.Context(), "duckdb", "", "default", map[string]any{"data_dir": t.TempDir()}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer duckDB.Close()
	olap, _ := duckDB.AsOLAP("")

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
	opts := &drivers.ModelExecutorOptions{
		InputHandle:                 duckDB,
		InputConnector:              "duckdb",
		OutputHandle:                duckDB,
		OutputConnector:             "duckdb",
		Env:                         &drivers.ModelEnv{RepoRoot: root},
		PreliminaryInputProperties:  map[string]any{"sql": "SELECT * FROM read_csv('data/*.csv')"},
		PreliminaryOutputProperties: map[string]any{"table": "sink", "materialize": true},
	}
	me, err := duckDB.AsModelExecutor("default", opts)
	require.NoError(t, err)
	_, err = me.Execute(ctx, &drivers.ModelExecuteOptions{
		ModelExecutorOptions: opts,
		InputProperties:      opts.PreliminaryInputProperties,
		OutputProperties:     opts.PreliminaryOutputProperties,
	})
	require.NoError(t, err)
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
		// Patterns that can't leave the repo or match ".git" still work.
		{pattern: "data/*.csv", works: true},
		{pattern: "data/**/*.csv", works: true},
		{pattern: "*.csv", works: true},
		{pattern: "[a-z]*/a.csv", works: true},
	}
	files := map[string]string{
		"data/a.csv":       "token\nok\n",
		"data/config.lock": "token\nok\n",
		"probe.csv":        "token\nok\n",
	}
	for i, tc := range cases {
		files[fmt.Sprintf("models/m%d.yaml", i)] = fmt.Sprintf("type: model\nmaterialize: false\nsql: SELECT * FROM read_csv('%s')\n", tc.pattern)
	}
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{Files: files, DisableHostAccess: true})
	repo, release, err := rt.Repo(t.Context(), id)
	require.NoError(t, err)
	root, err := repo.Root(t.Context())
	release()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".git", "config"), []byte("[core]\n"), 0o644))

	testruntime.ReconcileParserAndWait(t, rt, id)

	// Files appear after the models ran: one outside the repo, and a Git lock file with a copy of the config.
	require.NoError(t, os.MkdirAll(filepath.Join(filepath.Dir(root), "other"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(root), "other", "probe.csv"), []byte("token\nOUTSIDE\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".git", "config.lock"), []byte("token\nSECRET\n"), 0o644))

	olap, release, err := rt.OLAP(t.Context(), id, "")
	require.NoError(t, err)
	defer release()
	for i, tc := range cases {
		t.Run(tc.pattern, func(t *testing.T) {
			name := fmt.Sprintf("m%d", i)
			res, err := olap.Query(t.Context(), &drivers.Statement{Query: "SELECT string_agg(token, '|') FROM " + name})
			if !tc.works {
				if err == nil {
					defer res.Close()
					var content string
					require.True(t, res.Next())
					require.NoError(t, res.Scan(&content))
					require.NotContains(t, content, "OUTSIDE")
					require.NotContains(t, content, "SECRET")
				}
				// The model fails, rather than reading nothing for another reason.
				r := testruntime.GetResource(t, rt, id, runtime.ResourceKindModel, name)
				require.NotEmpty(t, r.Meta.ReconcileError)
				return
			}
			require.NoError(t, err)
			defer res.Close()
			var content string
			require.True(t, res.Next())
			require.NoError(t, res.Scan(&content))
			require.Equal(t, "ok", content)
		})
	}
}
