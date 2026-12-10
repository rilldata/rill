package duckdb

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/logbuffer"
	"github.com/rilldata/rill/runtime/pkg/logutil"
	"github.com/rilldata/rill/runtime/pkg/sqlstring"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/rilldata/rill/runtime/testruntime/testmode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"golang.org/x/sync/errgroup"
)

func TestQuery(t *testing.T) {
	conn := prepareConn(t)
	olap, _ := conn.AsOLAP("")

	rows, err := olap.Query(context.Background(), &drivers.Statement{Query: "SELECT COUNT(*) FROM foo"})
	require.NoError(t, err)

	var count int
	rows.Next()
	require.NoError(t, rows.Scan(&count))
	require.Equal(t, 4, count)
	require.NoError(t, rows.Close())

	err = conn.Close()
	require.NoError(t, err)
}

func TestPriorityQueue(t *testing.T) {
	testmode.Expensive(t)

	conn := prepareConn(t)
	olap, _ := conn.AsOLAP("")
	defer conn.Close()

	n := 100
	results := make(chan int, n)
	var g errgroup.Group

	for i := n; i > 0; i-- {
		priority := i
		g.Go(func() error {
			rows, err := olap.Query(context.Background(), &drivers.Statement{
				Query:    "SELECT ?",
				Args:     []any{priority},
				Priority: priority,
			})
			if err != nil {
				return err
			}

			var x int
			rows.Next()
			rows.Scan(&x)
			results <- x

			return rows.Close()
		})
	}

	// give the queue plenty of time to fill up
	time.Sleep(1000 * time.Millisecond)

	err := g.Wait()
	require.NoError(t, err)

	actual := 0
	expected := 0
	for i := n; i > 0; i-- {
		actual += <-results
		expected += i
	}
	assert.Equal(t, expected, actual)
}

func TestCancel(t *testing.T) {
	testmode.Expensive(t)

	conn := prepareConn(t)
	olap, _ := conn.AsOLAP("")
	defer conn.Close()

	n := 100
	cancelIdx := 50
	cancelCh := make(chan struct{})

	results := make(chan int, n)
	var g errgroup.Group

	for i := n; i > 0; i-- {
		priority := i
		g.Go(func() error {
			ctx := context.Background()

			if priority == cancelIdx {
				cctx, cancel := context.WithCancel(ctx)
				ctx = cctx
				go func() {
					// ensure the queue fills up before cancelling the context
					time.Sleep(100 * time.Millisecond)
					cancel()
					cancelCh <- struct{}{}
				}()
			}

			if priority == cancelIdx {
				// wait until context is cancelled
				<-cancelCh
			}

			rows, err := olap.Query(ctx, &drivers.Statement{
				Query:    "SELECT ?",
				Args:     []any{priority},
				Priority: priority,
			})

			if priority == cancelIdx {
				require.Error(t, err)
				return nil
			} else if err != nil {
				return err
			}

			var x int
			rows.Next()
			rows.Scan(&x)
			results <- x

			return rows.Close()
		})
	}

	// give the queue plenty of time to fill up
	time.Sleep(1000 * time.Millisecond)

	err := g.Wait()
	require.NoError(t, err)

	actual := 0
	expected := 0
	for i := n; i > 0; i-- {
		if i == cancelIdx {
			continue
		}
		actual += <-results
		expected += i
	}
	assert.Equal(t, expected, actual)
}

func TestClose(t *testing.T) {
	testmode.Expensive(t)

	conn := prepareConn(t)
	olap, _ := conn.AsOLAP("instanceID string")

	n := 100
	results := make(chan int, n)
	var g errgroup.Group

	for i := n; i > 0; i-- {
		priority := i
		g.Go(func() error {
			rows, err := olap.Query(context.Background(), &drivers.Statement{
				Query:    "SELECT ?",
				Args:     []any{priority},
				Priority: priority,
			})
			if err != nil {
				return err
			}

			var x int
			rows.Next()
			rows.Scan(&x)
			results <- x

			return rows.Close()
		})
	}

	g.Go(func() error {
		err := conn.Close()
		require.NoError(t, err)
		return nil
	})

	err := g.Wait()

	require.Error(t, err)
	isConnErr := strings.Contains(err.Error(), "database/sql/driver: could not connect to database")
	isClosedErr := strings.Contains(err.Error(), "sql: database is closed")
	require.True(t, isConnErr || isClosedErr, "Error should be either connection error or database closed error")

	if len(results) > 0 { // guard with len check in case no results were returned before the connection was closed
		x := <-results
		require.Greater(t, x, 0)
	}
}

func prepareConn(t *testing.T) drivers.Handle {
	conn, err := Driver{}.Open(t.Context(), "duckdb", "default", map[string]any{}, storage.MustNew(t.TempDir(), nil).WithPrefix("default", "duckdb"), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)

	olap, ok := conn.AsOLAP("")
	require.True(t, ok)

	_, err = olap.(*connection).createTableAsSelect(context.Background(), "foo", "SELECT * FROM (VALUES ('a', 1), ('a', 2), ('b', 3), ('c', 4)) AS t(bar, baz)", &createTableOptions{})
	require.NoError(t, err)

	_, err = olap.(*connection).createTableAsSelect(context.Background(), "bar", "SELECT * FROM (VALUES ('a', 1), ('a', 2), ('b', 3), ('c', 4)) AS t(bar, baz)", &createTableOptions{})
	require.NoError(t, err)

	return conn
}

func Test_safeSQLString(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "let's t@st \"weird\" dirs")
	err := os.Mkdir(path, fs.ModePerm)
	require.NoError(t, err)

	conn, err := Driver{}.Open(t.Context(), "duckdb", "default", map[string]any{"data_dir": path}, storage.MustNew(tempDir, nil).WithPrefix("default", "duckdb"), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	require.NotNil(t, conn)
	require.NoError(t, conn.Close())
}

func TestQueryLoggingRedactsSecrets(t *testing.T) {
	// Log like an instance does: to the runtime's logger and to the instance log buffer.
	observed, observedLogs := observer.New(zap.InfoLevel)
	buf := logbuffer.NewBuffer(100, 1<<20)
	logger := zap.New(zapcore.NewTee(observed, logutil.NewBufferedZapCore(buf)))

	conn, err := Driver{}.Open(t.Context(), "duckdb", "default", map[string]any{"log_queries": true}, storage.MustNew(t.TempDir(), nil).WithPrefix("default", "duckdb"), activity.NewNoopClient(), logger)
	require.NoError(t, err)
	defer conn.Close()
	olap, _ := conn.AsOLAP("")

	tests := []struct {
		name       string
		stmt       *drivers.Statement
		secret     string
		wantSQL    string
		wantMasked bool // whether the arguments are masked
	}{
		{
			// The shape of the SQL that exports a model to object storage, which creates the secret in the same statement.
			name:    "export with secret",
			stmt:    &drivers.Statement{Query: "CREATE OR REPLACE TEMPORARY SECRET m__s3__secret (TYPE S3, URL_STYLE path, KEY_ID 'AKIAKEYID', SECRET 'export-secret', SESSION_TOKEN 'export-token', REGION 'us-east-1'); SELECT 1; DROP SECRET IF EXISTS m__s3__secret"},
			secret:  "export-secret",
			wantSQL: sqlstring.OmittedQuery,
		},
		{
			name:    "escape string",
			stmt:    &drivers.Statement{Query: `CREATE OR REPLACE SECRET s (TYPE S3, KEY_ID 'id', SECRET E'head\'E_STRING_TAIL')`},
			secret:  "E_STRING_TAIL",
			wantSQL: sqlstring.OmittedQuery,
		},
		{
			name:    "dollar-quoted string",
			stmt:    &drivers.Statement{Query: "CREATE OR REPLACE SECRET s (TYPE S3, KEY_ID 'id', SECRET $$DOLLAR_SECRET$$)"},
			secret:  "DOLLAR_SECRET",
			wantSQL: sqlstring.OmittedQuery,
		},
		{
			name:    "dollar-quoted quote before the secret",
			stmt:    &drivers.Statement{Query: "SELECT $$'$$; CREATE OR REPLACE SECRET s (TYPE S3, KEY_ID 'id', SECRET 'PLAIN_SECRET')"},
			secret:  "PLAIN_SECRET",
			wantSQL: sqlstring.OmittedQuery,
		},
		{
			name:    "nested comment before the secret",
			stmt:    &drivers.Statement{Query: "/* outer /* inner */ ' */ CREATE OR REPLACE SECRET s (TYPE S3, KEY_ID 'id', SECRET 'NESTED_SECRET')"},
			secret:  "NESTED_SECRET",
			wantSQL: sqlstring.OmittedQuery,
		},
		{
			name:       "bound credential setting",
			stmt:       &drivers.Statement{Query: "SET s3_secret_access_key = ?", Args: []any{"BOUND_SECRET"}},
			secret:     "BOUND_SECRET",
			wantSQL:    sqlstring.OmittedQuery,
			wantMasked: true,
		},
		{
			name:       "bound credential in a query",
			stmt:       &drivers.Statement{Query: "SELECT ? AS secret_access_key", Args: []any{"QUERY_SECRET"}},
			secret:     "QUERY_SECRET",
			wantSQL:    "SELECT ? AS secret_access_key",
			wantMasked: true,
		},
		{
			name:    "quoted credential setting",
			stmt:    &drivers.Statement{Query: `SET "s3_secret_access_key" = 'QUOTED_SECRET'`},
			secret:  "QUOTED_SECRET",
			wantSQL: sqlstring.OmittedQuery,
		},
		{
			name:    "url with a password in a function",
			stmt:    &drivers.Statement{Query: "SELECT * FROM read_csv('https://u:URL_SECRET@localhost:1/f.csv')"},
			secret:  "URL_SECRET",
			wantSQL: "SELECT * FROM read_csv('***')",
		},
		{
			name:    "connection string with spaces around equals",
			stmt:    &drivers.Statement{Query: "SELECT 'host=h user=u password = SPACED_SECRET' AS dsn"},
			secret:  "SPACED_SECRET",
			wantSQL: "SELECT '***' AS dsn",
		},
		{
			name:    "url with a slash in the password",
			stmt:    &drivers.Statement{Query: "SELECT 'postgres://u:SLASHED/SECRET@h/db' AS dsn"},
			secret:  "SLASHED",
			wantSQL: "SELECT '***' AS dsn",
		},
		{
			name:    "other query",
			stmt:    &drivers.Statement{Query: "SELECT ? AS name", Args: []any{"visible"}},
			wantSQL: "SELECT ? AS name",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			observedLogs.TakeAll()

			// The query is logged before it runs, so its result does not matter here (creating an S3 secret needs the httpfs extension).
			_ = olap.Exec(t.Context(), tt.stmt)

			entries := observedLogs.FilterMessage("duckdb query").All()
			require.Len(t, entries, 1)
			fields := entries[0].ContextMap()
			require.Equal(t, tt.wantSQL, fields["sql"])
			wantArgs := tt.stmt.Args
			if tt.wantMasked {
				wantArgs = []any{"***"}
			}
			require.Equal(t, wantArgs, fields["args"])

			logs := buf.GetLogs(false, -1, runtimev1.LogLevel_LOG_LEVEL_DEBUG)
			require.Equal(t, "duckdb query", logs[0].Message)
			argsJSON, err := json.Marshal(wantArgs)
			require.NoError(t, err)
			require.Contains(t, logs[0].JsonPayload, fmt.Sprintf(`"args":%s`, argsJSON))
			if tt.secret != "" {
				require.NotContains(t, fmt.Sprint(fields), tt.secret)
				for _, l := range logs {
					require.NotContains(t, l.Message+l.JsonPayload, tt.secret)
				}
			}
		})
	}
}
