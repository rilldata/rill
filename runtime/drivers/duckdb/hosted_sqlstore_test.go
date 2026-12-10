package duckdb

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/rilldata/rill/admin/pkg/pgtestcontainer"
	"github.com/rilldata/rill/runtime/drivers"
	activity "github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/rilldata/rill/runtime/testruntime/testmode"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"go.uber.org/zap"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/rilldata/rill/runtime/drivers/mysql"
	_ "github.com/rilldata/rill/runtime/drivers/postgres"
)

// TestHostedSQLStoreIngestion checks that Postgres and MySQL models work without host access on every kind of DuckDB handle,
// including a DuckLake and an external DuckDB, whose database is restricted when the handle opens,
// and that model SQL cannot use the Postgres extension, whose postgres_scan connects with any connection string even after the restriction.
func TestHostedSQLStoreIngestion(t *testing.T) {
	testmode.Expensive(t)
	ctx := t.Context()
	pg := pgtestcontainer.New(t)
	defer pg.Terminate(t)
	pgdb, err := sql.Open("pgx", pg.DatabaseURL)
	require.NoError(t, err)
	defer pgdb.Close()
	_, err = pgdb.ExecContext(ctx, "CREATE TABLE src AS SELECT 1 AS x, 'a' AS s")
	require.NoError(t, err)
	_, err = pgdb.ExecContext(ctx, "CREATE DATABASE lake_catalog")
	require.NoError(t, err)

	mysqlContainer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		Started: true,
		ContainerRequest: testcontainers.ContainerRequest{
			WaitingFor:   wait.ForLog("mysqld: ready for connections").WithOccurrence(2).WithStartupTimeout(time.Minute),
			Image:        "mysql:8.3.0",
			ExposedPorts: []string{"3306/tcp"},
			Env: map[string]string{
				"MYSQL_ROOT_PASSWORD": "mypassword",
				"MYSQL_DATABASE":      "mydb",
				"MYSQL_USER":          "myuser",
				"MYSQL_PASSWORD":      "mypassword",
			},
		},
	})
	require.NoError(t, err)
	defer func() { require.NoError(t, mysqlContainer.Terminate(ctx)) }()
	mysqlHost, err := mysqlContainer.Host(ctx)
	require.NoError(t, err)
	mysqlPort, err := mysqlContainer.MappedPort(ctx, "3306/tcp")
	require.NoError(t, err)
	mysqldb, err := sql.Open("mysql", fmt.Sprintf("myuser:mypassword@tcp(%s:%d)/mydb", mysqlHost, mysqlPort.Int()))
	require.NoError(t, err)
	defer mysqldb.Close()
	_, err = mysqldb.ExecContext(ctx, "CREATE TABLE src AS SELECT 2 AS x, 'b' AS s")
	require.NoError(t, err)

	h := newHostedTestHandle(t, nil)
	openInput := func(driver string, cfg map[string]any) drivers.Handle {
		handle, err := drivers.Open(ctx, driver, driver, "instance", cfg, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, handle.Close()) })
		return handle
	}
	inputs := map[string]drivers.Handle{
		"postgres": openInput("postgres", map[string]any{"database_url": pg.DatabaseURL}),
		"mysql":    openInput("mysql", map[string]any{"dsn": fmt.Sprintf("mysql://myuser:mypassword@%s:%d/mydb", mysqlHost, mysqlPort.Int())}),
	}
	execute := func(t *testing.T, input string, output drivers.Handle, outputProps map[string]any) error {
		opts := &drivers.ModelExecutorOptions{
			ModelName:                   "model",
			InputHandle:                 inputs[input],
			InputConnector:              input,
			OutputHandle:                output,
			OutputConnector:             "duckdb",
			Env:                         &drivers.ModelEnv{AllowHostAccess: false, RepoRoot: h.repoRoot, StageChanges: true},
			PreliminaryInputProperties:  map[string]any{"sql": "SELECT * FROM src"},
			PreliminaryOutputProperties: outputProps,
		}
		me, err := output.AsModelExecutor("instance", opts)
		require.NoError(t, err)
		_, err = me.Execute(ctx, &drivers.ModelExecuteOptions{
			ModelExecutorOptions: opts,
			InputProperties:      opts.PreliminaryInputProperties,
			OutputProperties:     opts.PreliminaryOutputProperties,
		})
		return err
	}
	// ingest runs a model from each input into output, and checks that the output has the input's row.
	ingest := func(t *testing.T, output *hostedTestHandle) {
		for input, want := range map[string]string{"postgres": "a", "mysql": "b"} {
			table := input + "_sink"
			require.NoError(t, execute(t, input, output.handle, map[string]any{"table": table}), input)
			require.Equal(t, want, output.queryString(t, fmt.Sprintf("SELECT s FROM %s", safeSQLName(table))), input)
		}
	}
	openHosted := func(t *testing.T, name string, cfg map[string]any) *hostedTestHandle {
		handle, err := drivers.Open(ctx, "duckdb", name, "instance", cfg, h.storage.WithPrefix("instance", name), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, handle.Close()) })
		return &hostedTestHandle{handle: handle, storage: h.storage, repoRoot: h.repoRoot, outsideFile: h.outsideFile}
	}
	instanceTempDir, err := h.storage.WithPrefix("instance").TempDir()
	require.NoError(t, err)

	t.Run("duckdb", func(t *testing.T) {
		ingest(t, h)

		// libpq appends TLS secrets to the file named by sslkeylogfile during the TLS handshake, which the fake server completes.
		port, connections := startFakeTLSPostgres(t)
		keylog := filepath.Join(filepath.Dir(h.outsideFile), "keylog.txt")
		dsn := fmt.Sprintf("host=127.0.0.1 port=%d dbname=x user=x sslmode=require connect_timeout=5 sslkeylogfile=%s", port, keylog)
		err := execute(t, "postgres", h.handle, map[string]any{"table": "sink2", "pre_exec": fmt.Sprintf("SELECT * FROM postgres_scan(%s, 'public', 'src')", safeSQLString(dsn))})
		require.ErrorContains(t, err, "Loading external extensions is disabled")
		require.Zero(t, connections.Load())
		require.NoFileExists(t, keylog)
	})

	t.Run("ducklake", func(t *testing.T) {
		catalogURL, err := url.Parse(pg.DatabaseURL)
		require.NoError(t, err)
		catalogURL.Path = "/lake_catalog"
		ingest(t, openHosted(t, "lake", map[string]any{
			"attach":        fmt.Sprintf("'ducklake:postgres:%s' AS lake (DATA_PATH '%s', DATA_INLINING_ROW_LIMIT 0)", catalogURL, filepath.Join(instanceTempDir, "lake")),
			"database_name": "lake",
			"mode":          "readwrite",
		}))
	})

	t.Run("external_duckdb", func(t *testing.T) {
		ingest(t, openHosted(t, "external", map[string]any{
			"path": filepath.Join(instanceTempDir, "external.db"),
			"mode": "readwrite",
		}))
	})
}
