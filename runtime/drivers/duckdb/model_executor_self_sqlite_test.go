package duckdb

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/rilldata/rill/runtime/drivers"
	_ "github.com/rilldata/rill/runtime/drivers/sqlite"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	_ "modernc.org/sqlite"
)

func Test_sqliteToDuckDB_Transfer(t *testing.T) {
	tempDir := t.TempDir()

	dbPath := filepath.Join(tempDir, "source.db")
	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)

	_, err = db.Exec(`
	drop table if exists t;
	create table t(i);
	insert into t values(42), (314);
	`)
	require.NoError(t, err)
	db.Close()

	// DuckDB's sqlite extension is only available with host access.
	to, err := drivers.Open(t.Context(), "duckdb", "duckdb", "default", map[string]any{"dsn": ":memory:", "allow_host_access": true}, storage.MustNew(tempDir, nil).WithPrefix("default", "duckdb"), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	olap, _ := to.AsOLAP("")

	opts := &drivers.ModelExecutorOptions{
		InputHandle:     to,
		InputConnector:  "duckdb",
		OutputHandle:    to,
		OutputConnector: "duckdb",
		Env: &drivers.ModelEnv{
			AllowHostAccess: true,
			RepoRoot:        tempDir,
			StageChanges:    true,
		},
		PreliminaryInputProperties: map[string]any{
			"sql": fmt.Sprintf("SELECT * FROM sqlite_scan('%s', 't');", dbPath),
			"db":  dbPath,
		},
		PreliminaryOutputProperties: map[string]any{
			"table": "sink",
		},
	}

	me, err := to.AsModelExecutor("default", opts)
	require.NoError(t, err)
	execOpts := &drivers.ModelExecuteOptions{
		ModelExecutorOptions: opts,
		InputProperties:      opts.PreliminaryInputProperties,
		OutputProperties:     opts.PreliminaryOutputProperties,
	}
	_, err = me.Execute(context.Background(), execOpts)
	require.NoError(t, err)

	res, err := olap.Query(context.Background(), &drivers.Statement{Query: "SELECT count(*) from sink"})
	require.NoError(t, err)
	res.Next()
	var count int
	err = res.Scan(&count)
	require.NoError(t, err)
	require.NoError(t, res.Close())
	require.Equal(t, 2, count)
}
