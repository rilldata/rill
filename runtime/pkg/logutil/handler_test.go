package logutil

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/pkg/logbuffer"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestBufferedZapCoreRedactsSecrets(t *testing.T) {
	buf := logbuffer.NewBuffer(100, 1<<20)
	logger := zap.New(NewBufferedZapCore(buf))

	// DSNs and connection strings
	logger.Debug("billing.events table does not exist", zap.String("clickhouse_host", ""), zap.String("clickhouse_dsn", "clickhouse://default:dsn-password@ch.example.com:9440/db?secure=true"))
	logger.Info("connecting", zap.String("dsn", "https://ch.example.com:8443?username=default&password=query-password&secure=true"))
	logger.With(zap.String("dsn", "postgres://user:with-password@pg.example.com:5432/db")).Info("opened")
	logger.Info("connecting with host=pg.example.com user=u password=keyword-password dbname=d")
	logger.Info("azure", zap.String("azure_dsn", "DefaultEndpointsProtocol=https;AccountName=acc;AccountKey=account-key==;EndpointSuffix=core.windows.net"))
	logger.Info("presigned", zap.String("url", "https://bucket.s3.amazonaws.com/x?X-Amz-Security-Token=amz-token&X-Amz-Signature=amz-signature"))
	logger.Info("connecting", zap.String("dsn", "host=pg.example.com user=u password = spaced-password dbname=d"))
	logger.Info("connecting", zap.String("dsn", "postgres://user:slashed/password@pg.example.com:5432/db?owner=a@example.com"))

	// SQL in errors and fields
	logger.Warn("failed", zap.Error(errors.New(`failed to create dictionary: SOURCE(CLICKHOUSE(TABLE 'src' USER 'u' PASSWORD 'it''s-sql-password'))`)))
	logger.Info("query", zap.String("sql", `SET s3_secret_access_key = 'setting-secret'`))

	// Fields that cannot be redacted are kept as they are
	var nilErr *testError
	logger.Info("typed nil error", zap.Error(nilErr))

	logs := buf.GetLogs(true, -1, runtimev1.LogLevel_LOG_LEVEL_DEBUG)
	require.Len(t, logs, 11)

	secrets := []string{"dsn-password", "query-password", "with-password", "keyword-password", "account-key", "amz-token", "amz-signature", "spaced-password", "slashed", "sql-password", "setting-secret"}
	for _, l := range logs {
		for _, s := range secrets {
			require.NotContains(t, l.Message, s)
			require.NotContains(t, l.JsonPayload, s)
		}
	}

	// The rest of the text is kept
	require.Contains(t, logs[0].JsonPayload, `"clickhouse_dsn":"clickhouse://default:***@ch.example.com:9440/db?secure=true"`)
	require.Contains(t, logs[1].JsonPayload, `"dsn":"https://ch.example.com:8443?username=default&password=***&secure=true"`)
	require.Contains(t, logs[2].JsonPayload, `"dsn":"postgres://user:***@pg.example.com:5432/db"`)
	require.Equal(t, "connecting with host=pg.example.com user=u password=*** dbname=d", logs[3].Message)
	require.Contains(t, logs[4].JsonPayload, "AccountName=acc;AccountKey=***;EndpointSuffix=core.windows.net")
	require.Contains(t, logs[6].JsonPayload, `"dsn":"host=pg.example.com user=u password = *** dbname=d"`)
	require.Contains(t, logs[7].JsonPayload, `"dsn":"postgres://user:***@pg.example.com:5432/db?owner=a@example.com"`)
	require.Contains(t, logs[8].JsonPayload, `USER 'u' PASSWORD '***'))`)
	require.Contains(t, logs[9].JsonPayload, `SET s3_secret_access_key = '***'`)
	require.Contains(t, logs[10].JsonPayload, `"error":"<nil>"`)
}

func TestBufferedZapCoreKeepsJSONValid(t *testing.T) {
	buf := logbuffer.NewBuffer(100, 1<<20)
	logger := zap.New(NewBufferedZapCore(buf))

	// Values that end inside a JSON escape sequence or string must not break the payload.
	logger.Info("tricky",
		zap.String("quote_in_param", `password=a"b-secret c`),
		zap.String("unterminated_literal", `PASSWORD 'unterminated-secret`),
		zap.String("escaped_quote_literal", `PASSWORD 'a\'escaped-secret' AND x`),
		zap.String("backslash_ends_literal", `PASSWORD 'backslash-secret\`),
		zap.String("newline_before_literal", "PASSWORD\n'newline-secret'"),
		zap.String("url_with_escape", `https://u:pw\"x@host/`),
		zap.String("after", "visible"),
	)

	logs := buf.GetLogs(true, -1, runtimev1.LogLevel_LOG_LEVEL_DEBUG)
	require.Len(t, logs, 1)
	payload := logs[0].JsonPayload
	require.True(t, json.Valid([]byte(payload)), payload)
	for _, s := range []string{"unterminated-secret", "escaped-secret", "backslash-secret", "newline-secret"} {
		require.NotContains(t, payload, s)
	}
	require.Contains(t, payload, `"after":"visible"`)
}

func TestRedactSecretsFormats(t *testing.T) {
	tests := []struct {
		in     string
		inJSON bool
		want   string
	}{
		// Userinfo without a scheme
		{in: "dial user:my-pass@tcp(db.example.com:3306)/app", want: "dial user:***@tcp(db.example.com:3306)/app"},
		{in: "open user:sf-pass@account/db/schema?warehouse=wh", want: "open user:***@account/db/schema?warehouse=wh"},
		{in: "clone git@github.com:org/repo.git for a@example.com: done", want: "clone git@github.com:org/repo.git for a@example.com: done"},
		// Slack webhooks and bearer tokens
		{in: `Post "https://hooks.slack.com/services/T0/B0/XYZ": timeout`, want: `Post "https://hooks.slack.com/services/***": timeout`},
		{in: "Authorization: Bearer abc.def ok", want: "Authorization: Bearer *** ok"},
		{in: "sent Bearer abc.def", want: "sent Bearer ***"},
		// Go formatting, YAML and .env files
		{in: "map[host:pg password:go-pass]", want: "map[host:pg password:***]"},
		{in: "&{Host:pg Password:go-pass}", want: "&{Host:pg Password:***}"},
		{in: "password: yaml-pass\nhost: x", want: "password: ***\nhost: x"},
		{in: `DB_PASSWORD="env-pass" HOST=x`, want: `DB_PASSWORD="***" HOST=x`},
		{in: `{"contents":"DB_PASSWORD=\"env-pass\"\nHOST=x"}`, inJSON: true, want: `{"contents":"DB_PASSWORD=\"***\"\nHOST=x"}`},
		// JSON in text, and JSON embedded in a JSON string
		{in: `config {"api_key":"k1","host":"h"}`, want: `config {"api_key":"***","host":"h"}`},
		{in: `{"args":"{\"password\":\"esc-pass\",\"a\":\"b\"}"}`, inJSON: true, want: `{"args":"{\"password\":\"***\",\"a\":\"b\"}"}`},
		{in: `{"args":"{\"token\": \"a\\\"b\",\"a\":\"b\"}"}`, inJSON: true, want: `{"args":"{\"token\": \"***\",\"a\":\"b\"}"}`},
		// Camel case and hyphenated names, and URL parameters
		{in: `{"accessToken":"t1","clientSecret":"s1","pageSize":2}`, inJSON: true, want: `{"accessToken":"***","clientSecret":"***","pageSize":2}`},
		{in: "x-api-key=k2 https://h/x?api-key=k3", want: "x-api-key=*** https://h/x?api-key=***"},
		{in: "https://maps.example.com/x?key=AIza&code=c1&state=s", want: "https://maps.example.com/x?key=***&code=***&state=s"},
		// Text that is kept
		{in: "exit code=1, partition key=2024, token_count=5, max_tokens: 100, secret::text", want: "exit code=1, partition key=2024, token_count=5, max_tokens: 100, secret::text"},
		{in: `{"key":"partition-1","name":"token","has_password":true}`, inJSON: true, want: `{"key":"partition-1","name":"token","has_password":true}`},
	}
	for _, tt := range tests {
		got := redactSecrets(tt.in, tt.inJSON)
		require.Equal(t, tt.want, got, tt.in)
		if tt.inJSON {
			require.True(t, json.Valid([]byte(got)), got)
		}
	}
}

type testStringer string

func (s testStringer) String() string {
	return string(s)
}

type testError struct{}

func (e *testError) Error() string {
	panic("not implemented")
}

func TestBufferedZapCoreRedactsNonStringFields(t *testing.T) {
	buf := logbuffer.NewBuffer(100, 1<<20)
	logger := zap.New(NewBufferedZapCore(buf))

	args := []any{"clickhouse://default:array-password@ch.example.com:9440", 42}
	attrs := map[string]any{"password": "map-password", "host": "pg.example.com", "nested": map[string]any{"aws_secret_access_key": "nested-secret"}}
	logger.Info("values",
		zap.Any("args", args),
		zap.Any("attrs", attrs),
		zap.Strings("dsns", []string{"postgres://user:strings-password@pg.example.com/db"}),
		zap.Any("plain", []any{"visible", 1}),
		zap.Stringer("stringer", testStringer("https://user:stringer-password@host.example.com/x")),
		zap.ByteString("bytes", []byte("host=pg user=u password=bytes-password")),
	)

	logs := buf.GetLogs(true, -1, runtimev1.LogLevel_LOG_LEVEL_DEBUG)
	require.Len(t, logs, 1)
	payload := logs[0].JsonPayload
	for _, s := range []string{"array-password", "map-password", "nested-secret", "strings-password", "stringer-password", "bytes-password"} {
		require.NotContains(t, payload, s)
	}
	require.Contains(t, payload, `"args":["clickhouse://default:***@ch.example.com:9440",42]`)
	require.Contains(t, payload, `"attrs":{"host":"pg.example.com","nested":{"aws_secret_access_key":"***"},"password":"***"}`)
	require.Contains(t, payload, `"dsns":["postgres://user:***@pg.example.com/db"]`)
	require.Contains(t, payload, `"plain":["visible",1]`)
	require.Contains(t, payload, `"stringer":"https://user:***@host.example.com/x"`)
	require.Contains(t, payload, `"bytes":"host=pg user=u password=***"`)

	// The caller's values are not changed.
	require.Equal(t, "clickhouse://default:array-password@ch.example.com:9440", args[0])
	require.Equal(t, "map-password", attrs["password"])
}

func BenchmarkBufferedZapCore(b *testing.B) {
	// A typical metrics query of about 2 KB, which has quotes and equals signs but no credentials.
	var sb strings.Builder
	for sb.Len() < 2000 {
		sb.WriteString(`SELECT "publisher", SUM("bid_price") AS "total_bids" FROM "ad_bids" WHERE "domain" = 'news.example.com' AND "timestamp" >= '2026-01-01T00:00:00Z' GROUP BY 1 ORDER BY 2 DESC LIMIT 250; `)
	}
	sql := sb.String()

	logger := zap.New(NewBufferedZapCore(logbuffer.NewBuffer(1000, 1<<24)))
	b.Run("sql", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			logger.Info("query", zap.String("sql", sql))
		}
	})
	b.Run("any", func(b *testing.B) {
		b.ReportAllocs()
		args := []any{"news.example.com", 250}
		for b.Loop() {
			logger.Info("query", zap.Any("args", args))
		}
	})
}
