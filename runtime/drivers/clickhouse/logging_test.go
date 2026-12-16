package clickhouse

import (
	"fmt"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/clickhouse/testclickhouse"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/logbuffer"
	"github.com/rilldata/rill/runtime/pkg/logutil"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestSanitizeQueryForLogging(t *testing.T) {
	t.Run("object store credentials", func(t *testing.T) {
		tests := []struct {
			driver string
			config map[string]any
		}{
			{"s3", map[string]any{"aws_access_key_id": "AKIAKEYID", "aws_secret_access_key": "s3-secret-key"}},
			{"gcs", map[string]any{"key_id": "GOOGKEYID", "secret": "gcs-secret-key"}},
		}
		for _, tt := range tests {
			t.Run(tt.driver, func(t *testing.T) {
				objectStore, err := drivers.Open(t.Context(), tt.driver, tt.driver, "default", tt.config, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
				require.NoError(t, err)
				defer objectStore.Close()

				e := &objectStoreToSelfExecutor{objectStore: objectStore}
				sql, err := e.genSQL("https://storage.example.com/bucket/data/*.parquet", "Parquet")
				require.NoError(t, err)
				sql = fmt.Sprintf("CREATE TABLE t ENGINE = MergeTree ORDER BY tuple() AS %s", sql)

				logged := DialectClickhouse.SanitizeQueryForLogging(sql)
				require.Contains(t, logged, "https://storage.example.com/bucket/data/*.parquet")
				for _, v := range tt.config {
					require.NotContains(t, logged, v)
				}
			})
		}
	})

	t.Run("comments and quoted names", func(t *testing.T) {
		tests := []struct {
			sql  string
			want string
		}{
			{
				"SELECT 1 # it's\nFROM s3('https://b/x', 'AKID', 'SK')",
				"SELECT 1 # it's\nFROM s3('https://b/x', '***', '***')",
			},
			{
				"CREATE TABLE k (a String) ENGINE = Kafka SETTINGS `kafka_sasl_password` = 'pw'",
				"CREATE TABLE k (a String) ENGINE = Kafka SETTINGS `kafka_sasl_password` = '***'",
			},
			{
				"SELECT * FROM odbc('DSN=x;UID=u;PWD=secret', 't')",
				"SELECT * FROM odbc('***', '***')",
			},
		}
		for _, tt := range tests {
			require.Equal(t, tt.want, DialectClickhouse.SanitizeQueryForLogging(tt.sql))
		}
	})

	t.Run("dictionary password", func(t *testing.T) {
		for _, pwd := range []string{"plain", `it's`, `back\slash`, `quote'and\back'slash`, "who?$1"} {
			sql := fmt.Sprintf("CREATE OR REPLACE DICTIONARY d (id UInt64) PRIMARY KEY id SOURCE(CLICKHOUSE(TABLE 'src' USER %s PASSWORD %s)) LAYOUT(HASHED()) LIFETIME(0)", safeSQLString("dict_user"), safeSQLString(pwd))
			logged := DialectClickhouse.SanitizeQueryForLogging(sql)
			require.Equal(t, "CREATE OR REPLACE DICTIONARY d (id UInt64) PRIMARY KEY id SOURCE(CLICKHOUSE(TABLE 'src' USER 'dict_user' PASSWORD '***')) LAYOUT(HASHED()) LIFETIME(0)", logged, "password %q", pwd)
		}
	})
}

func TestQueryLoggingRedactsArgs(t *testing.T) {
	dsn := testclickhouse.Start(t)

	// Log like an instance does: to the runtime's logger and to the instance log buffer.
	observed, observedLogs := observer.New(zap.InfoLevel)
	buf := logbuffer.NewBuffer(100, 1<<20)
	logger := zap.New(zapcore.NewTee(observed, logutil.NewBufferedZapCore(buf)))

	conn, err := driver{}.Open(t.Context(), "", "default", map[string]any{"dsn": dsn, "log_queries": true}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), logger)
	require.NoError(t, err)
	defer conn.Close()
	c := conn.(*Connection)

	tests := []struct {
		query    string
		args     []any
		wantArgs []any
	}{
		{"SELECT ? AS secret_access_key", []any{"BOUND_SECRET"}, []any{"***"}},
		{"SELECT ? AS name", []any{"visible"}, []any{"visible"}},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			observedLogs.TakeAll()

			// Each of these logs the query.
			require.NoError(t, c.Exec(t.Context(), &drivers.Statement{Query: tt.query, Args: tt.args}))
			res, err := c.Query(t.Context(), &drivers.Statement{Query: tt.query, Args: tt.args})
			require.NoError(t, err)
			require.NoError(t, res.Close())
			_, err = c.QuerySchema(t.Context(), tt.query, tt.args)
			require.NoError(t, err)

			entries := observedLogs.FilterMessage("clickhouse query").All()
			require.Len(t, entries, 3)
			for _, e := range entries {
				require.Contains(t, e.ContextMap()["sql"], tt.query)
				require.Equal(t, tt.wantArgs, e.ContextMap()["args"])
			}
		})
	}

	for _, l := range buf.GetLogs(true, -1, runtimev1.LogLevel_LOG_LEVEL_DEBUG) {
		require.NotContains(t, l.Message+l.JsonPayload, "BOUND_SECRET")
	}
}
