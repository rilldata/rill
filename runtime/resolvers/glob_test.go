package resolvers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"

	_ "github.com/rilldata/rill/runtime/drivers/mock"
)

func TestGlobUnpartitioned(t *testing.T) {
	rt, instanceID := prepareGlobTest(t, "mock", map[string]string{
		"file1.csv":     ``,
		"dir/file2.csv": ``,
		"dir/file3.csv": ``,
	})

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "glob",
		ResolverProperties: map[string]any{
			"connector": "mock",
			"path":      "mock://bucket/**/*.csv",
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))

	require.Len(t, rows, 3)
	require.Equal(t, "dir/file2.csv", rows[0]["path"])
	require.Equal(t, "dir/file3.csv", rows[1]["path"])
	require.Equal(t, "file1.csv", rows[2]["path"])
}

func TestGlobTrimsWhitespace(t *testing.T) {
	rt, instanceID := prepareGlobTest(t, "mock", map[string]string{
		"file1.csv":     ``,
		"dir/file2.csv": ``,
		"dir/file3.csv": ``,
	})

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "glob",
		ResolverProperties: map[string]any{
			"connector": "mock",
			"path":      "\n mock://bucket/**/*.csv \n",
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))

	require.Len(t, rows, 3)
	require.Equal(t, "dir/file2.csv", rows[0]["path"])
	require.Equal(t, "dir/file3.csv", rows[1]["path"])
	require.Equal(t, "file1.csv", rows[2]["path"])
}

func TestGlobLast(t *testing.T) {
	rt, instanceID := prepareGlobTest(t, "mock", map[string]string{
		"file1.csv":     ``,
		"dir/file2.csv": ``,
		"dir/file3.csv": ``,
	})

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "glob",
		ResolverProperties: map[string]any{
			"connector": "mock",
			"path":      "mock://bucket/**/*.csv",
			"last":      2,
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))

	// With no existing partitions, `last` acts as a hard limit on the last N rows (the N highest paths).
	require.Len(t, rows, 2)
	require.Equal(t, "dir/file3.csv", rows[0]["path"])
	require.Equal(t, "file1.csv", rows[1]["path"])
}

func TestGlobLastPartitioned(t *testing.T) {
	rt, instanceID := prepareGlobTest(t, "mock", map[string]string{
		"dir/file1.csv":        ``,
		"dir/subdir/file2.csv": ``,
		"dir/subdir/file3.csv": ``,
	})

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "glob",
		ResolverProperties: map[string]any{
			"connector":    "mock",
			"path":         "mock://bucket/**/*.csv",
			"partition":    "directory",
			"rollup_files": true,
			"last":         1,
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))

	for _, row := range rows {
		delete(row, "updated_on")
	}

	// The limit applies to partition rows, not files: only the last partition is returned.
	require.Equal(t, []map[string]interface{}{
		{"uri": "mock://bucket/dir/subdir", "path": "dir/subdir", "files": []any{"dir/subdir/file2.csv", "dir/subdir/file3.csv"}},
	}, rows)
}

func TestGlobDirectoryPartitioned(t *testing.T) {
	rt, instanceID := prepareGlobTest(t, "mock", map[string]string{
		"dir/file1.csv":        ``,
		"dir/subdir/file2.csv": ``,
		"dir/subdir/file3.csv": ``,
	})

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "glob",
		ResolverProperties: map[string]any{
			"connector":    "mock",
			"path":         "mock://bucket/**/*.csv",
			"partition":    "directory",
			"rollup_files": true,
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))

	for _, row := range rows {
		delete(row, "updated_on")
	}

	require.Equal(t, []map[string]interface{}{
		{"uri": "mock://bucket/dir", "path": "dir", "files": []any{"dir/file1.csv"}},
		{"uri": "mock://bucket/dir/subdir", "path": "dir/subdir", "files": []any{"dir/subdir/file2.csv", "dir/subdir/file3.csv"}},
	}, rows)
}

func TestGlobDirectoryLevelGlob(t *testing.T) {
	resolve := func(props map[string]any) ([]map[string]any, error) {
		// The mock object store closes its bucket after each listing, so each call needs a new instance.
		rt, instanceID := prepareGlobTest(t, "mock", map[string]string{
			"dir/date=2024-01-01/file1.csv": ``,
			"dir/date=2024-01-02/file2.csv": ``,
			"dir/date=2024-01-02/file3.csv": ``,
		})

		props["connector"] = "mock"
		props["path"] = "mock://bucket/dir/date=*"
		res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
			InstanceID:         instanceID,
			Resolver:           "glob",
			ResolverProperties: props,
			Claims:             &runtime.SecurityClaims{},
		})
		if err != nil {
			return nil, err
		}
		defer res.Close()

		var rows []map[string]any
		require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))
		for _, row := range rows {
			delete(row, "updated_on")
		}
		return rows, nil
	}

	// The default file mode returns one row per matched directory.
	rows, err := resolve(map[string]any{})
	require.NoError(t, err)
	require.Equal(t, []map[string]any{
		{"uri": "mock://bucket/dir/date=2024-01-01", "path": "dir/date=2024-01-01"},
		{"uri": "mock://bucket/dir/date=2024-01-02", "path": "dir/date=2024-01-02"},
	}, rows)

	rows, err = resolve(map[string]any{"last": 1})
	require.NoError(t, err)
	require.Equal(t, []map[string]any{
		{"uri": "mock://bucket/dir/date=2024-01-02", "path": "dir/date=2024-01-02"},
	}, rows)

	// The directory and hive modes group files, so a glob that matches only directories errors.
	for _, partition := range []string{"directory", "hive"} {
		_, err = resolve(map[string]any{"partition": partition})
		require.ErrorContains(t, err, "matched only directories")
	}
}

func TestGlobDirectoryPartitionedMixedEntries(t *testing.T) {
	rt, instanceID := prepareGlobTest(t, "mock", map[string]string{
		"dir/file1.csv":        ``,
		"dir/subdir/file2.csv": ``,
	})

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "glob",
		ResolverProperties: map[string]any{
			"connector": "mock",
			"path":      "mock://bucket/dir/*",
			"partition": "directory",
		},
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	var rows []map[string]any
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))
	for _, row := range rows {
		delete(row, "updated_on")
	}

	// Directories matched alongside files are skipped.
	require.Equal(t, []map[string]any{
		{"uri": "mock://bucket/dir", "path": "dir"},
	}, rows)
}

func TestGlobHivePartitioned(t *testing.T) {
	rt, instanceID := prepareGlobTest(t, "mock", map[string]string{
		"dir/year=2024/month=02/file1.csv": ``,
		"dir/year=2024/month=03/file2.csv": ``,
		"dir/year=2024/month=03/file3.csv": ``,
	})

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "glob",
		ResolverProperties: map[string]any{
			"connector": "mock",
			"path":      "mock://bucket/**/*.csv",
			"partition": "hive",
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))

	for _, row := range rows {
		delete(row, "updated_on")
	}

	require.Equal(t, []map[string]interface{}{
		{"uri": "mock://bucket/dir/year=2024/month=02", "path": "dir/year=2024/month=02", "year": "2024", "month": "02"},
		{"uri": "mock://bucket/dir/year=2024/month=03", "path": "dir/year=2024/month=03", "year": "2024", "month": "03"},
	}, rows)
}

func TestGlobHivePartitionedTransformSQL(t *testing.T) {
	rt, instanceID := prepareGlobTest(t, "mock", map[string]string{
		"dir/year=2024/month=02/file1.csv": ``,
		"dir/year=2024/month=03/file2.csv": ``,
		"dir/year=2024/month=03/file3.csv": ``,
	})

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "glob",
		ResolverProperties: map[string]any{
			"connector":     "mock",
			"path":          "mock://bucket/**/*.csv",
			"partition":     "hive",
			"rollup_files":  true,
			"transform_sql": "SELECT path, LAG(path) OVER (ORDER BY path) AS prev_path, len(files) AS num_files, updated_on FROM {{ .table }}",
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))

	for _, row := range rows {
		delete(row, "updated_on")
	}

	require.Equal(t, []map[string]interface{}{
		{"path": "dir/year=2024/month=02", "prev_path": nil, "num_files": float64(1)},
		{"path": "dir/year=2024/month=03", "prev_path": "dir/year=2024/month=02", "num_files": float64(2)},
	}, rows)
}

func TestGlobWindowedTransformSQL(t *testing.T) {
	rt, instanceID := prepareGlobTest(t, "mock", map[string]string{
		"dir/year=2024/month=02/file1.csv": ``,
		"dir/year=2024/month=03/file2.csv": ``,
		"dir/year=2024/month=03/file3.csv": ``,
	})

	// `start` and `end` are static path bounds applied during listing, so they compose
	// with `transform_sql`, which runs afterward on the resulting rows. Here the window
	// keeps only the month=02 partition (end is exclusive), and the transform reshapes it.
	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "glob",
		ResolverProperties: map[string]any{
			"connector":     "mock",
			"path":          "mock://bucket/**/*.csv",
			"partition":     "hive",
			"rollup_files":  true,
			"start":         "mock://bucket/dir/year=2024/month=02",
			"end":           "mock://bucket/dir/year=2024/month=03",
			"transform_sql": "SELECT path, len(files) AS num_files FROM {{ .table }}",
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))

	require.Equal(t, []map[string]interface{}{
		{"path": "dir/year=2024/month=02", "num_files": float64(1)},
	}, rows)
}

func TestGlobLastTransformSQLError(t *testing.T) {
	rt, instanceID := prepareGlobTest(t, "mock", map[string]string{
		"file1.csv": ``,
		"file2.csv": ``,
	})

	// `last` is stateful and re-trims rows after listing, so it is not supported with `transform_sql`.
	_, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "glob",
		ResolverProperties: map[string]any{
			"connector":     "mock",
			"path":          "mock://bucket/**/*.csv",
			"last":          1,
			"transform_sql": "SELECT * FROM {{ .table }}",
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.ErrorContains(t, err, "`last` is not supported with `transform_sql`")
}

func prepareGlobTest(t *testing.T, connector string, files map[string]string) (*runtime.Runtime, string) {
	// Write the provided file contents into a temporary directory.
	tempDir := t.TempDir()
	for k, v := range files {
		subdir := filepath.Dir(k)
		if subdir != "" {
			err := os.MkdirAll(filepath.Join(tempDir, subdir), 0755)
			require.NoError(t, err)
		}

		err := os.WriteFile(filepath.Join(tempDir, k), []byte(v), 0644)
		require.NoError(t, err)
	}

	// Prepare a mock_object_store connector that serves files from the temporary directory.
	connectorYAML := fmt.Sprintf(`
type: connector
name: %s
driver: mock_object_store
path: %s
`, connector, tempDir)

	// Initialize the test runtime
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml":      ``,
			"connector.yaml": connectorYAML,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 2, 0, 0)
	return rt, instanceID
}

// TestGlobStateArgs verifies that only the model reconciler (ProjectDeclared) can set the state that the glob's templates read,
// since other callers, such as a custom API's, pass args that their users control.
func TestGlobStateArgs(t *testing.T) {
	resolve := func(projectDeclared bool) []map[string]any {
		rt, instanceID := prepareGlobTest(t, "mock", map[string]string{
			"a.csv": ``,
			"b.csv": ``,
		})
		res, _, err := rt.Resolve(t.Context(), &runtime.ResolveOptions{
			InstanceID: instanceID,
			Resolver:   "glob",
			ResolverProperties: map[string]any{
				"connector":     "mock",
				"path":          "mock://bucket/*.csv",
				"transform_sql": "SELECT path FROM {{ .table }} WHERE path > '{{ index .state \"after\" | default \"\" }}' ORDER BY path",
			},
			ProjectDeclared: projectDeclared,
			Args:            map[string]any{"state": map[string]any{"after": "a.csv"}},
			Claims:          &runtime.SecurityClaims{SkipChecks: true},
		})
		require.NoError(t, err)
		defer res.Close()
		var rows []map[string]any
		require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))
		return rows
	}

	require.Equal(t, []map[string]any{{"path": "b.csv"}}, resolve(true))
	require.Equal(t, []map[string]any{{"path": "a.csv"}, {"path": "b.csv"}}, resolve(false))
}
