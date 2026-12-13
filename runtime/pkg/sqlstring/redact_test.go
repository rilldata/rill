package sqlstring

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRedactSecrets(t *testing.T) {
	tests := []struct {
		name  string
		sql   string
		lexer Lexer
		want  string
	}{
		// ClickHouse table functions and engines with positional credentials
		{
			name:  "s3 table function",
			sql:   `SELECT * FROM s3('https://bucket.s3.amazonaws.com/data/*.parquet', 'AKIAEXAMPLE', 'wJalrXUtnFEMI', Parquet)`,
			lexer: LexerClickHouse,
			want:  `SELECT * FROM s3('https://bucket.s3.amazonaws.com/data/*.parquet', '***', '***', Parquet)`,
		},
		{
			name:  "gcs table function",
			sql:   `SELECT * FROM gcs('https://storage.googleapis.com/bucket/x.csv', 'GOOGHMACID', 'hmacsecret', CSV)`,
			lexer: LexerClickHouse,
			want:  `SELECT * FROM gcs('https://storage.googleapis.com/bucket/x.csv', '***', '***', CSV)`,
		},
		{
			name:  "s3 with session token and headers",
			sql:   `SELECT * FROM S3('https://b/x', 'id', 'secret', 'session', 'Parquet', headers('Authorization'='Bearer abc'))`,
			lexer: LexerClickHouse,
			want:  `SELECT * FROM S3('https://b/x', '***', '***', '***', '***', headers('***'='***'))`,
		},
		{
			name:  "s3Cluster",
			sql:   `SELECT * FROM s3Cluster('default', 'https://b/x.csv', 'id', 'secret')`,
			lexer: LexerClickHouse,
			want:  `SELECT * FROM s3Cluster('default', '***', '***', '***')`,
		},
		{
			name:  "named collection overrides",
			sql:   `SELECT * FROM s3(my_collection, url='https://b/x', access_key_id='id', secret_access_key='secret')`,
			lexer: LexerClickHouse,
			want:  `SELECT * FROM s3(my_collection, url='***', access_key_id='***', secret_access_key='***')`,
		},
		{
			name:  "table engine",
			sql:   `CREATE TABLE t (a String) ENGINE = S3('https://b/x.csv', 'id', 'secret', 'CSV')`,
			lexer: LexerClickHouse,
			want:  `CREATE TABLE t (a String) ENGINE = S3('https://b/x.csv', '***', '***', '***')`,
		},
		{
			name:  "first argument with a connection string",
			sql:   `SELECT * FROM azureBlobStorage('DefaultEndpointsProtocol=https;AccountName=acc;AccountKey=key==;', 'container', 'x.csv')`,
			lexer: LexerClickHouse,
			want:  `SELECT * FROM azureBlobStorage('***', '***', '***')`,
		},
		{
			name:  "first argument with user info",
			sql:   `SELECT * FROM url('https://user:pass@host/x.csv', CSV)`,
			lexer: LexerClickHouse,
			want:  `SELECT * FROM url('***', CSV)`,
		},
		{
			name:  "first argument with query parameters",
			sql:   `SELECT * FROM url('https://host/x.csv?api_key=abc', CSV)`,
			lexer: LexerClickHouse,
			want:  `SELECT * FROM url('***', CSV)`,
		},
		{
			name:  "database table function",
			sql:   `SELECT * FROM mysql('host:3306', 'db', 'tbl', 'user', 'pass')`,
			lexer: LexerClickHouse,
			want:  `SELECT * FROM mysql('host:3306', '***', '***', '***', '***')`,
		},
		{
			name:  "nested call in the first argument",
			sql:   `SELECT * FROM s3(concat('https://b/', 'x.csv'), 'id', 'secret')`,
			lexer: LexerClickHouse,
			want:  `SELECT * FROM s3(concat('https://b/', 'x.csv'), '***', '***')`,
		},

		// Literals after names that denote secrets
		{
			name:  "dictionary password",
			sql:   `CREATE DICTIONARY d (id UInt64) PRIMARY KEY id SOURCE(CLICKHOUSE(TABLE 'src' USER 'u' PASSWORD 'pw')) LAYOUT(HASHED()) LIFETIME(0)`,
			lexer: LexerClickHouse,
			want:  `CREATE DICTIONARY d (id UInt64) PRIMARY KEY id SOURCE(CLICKHOUSE(TABLE 'src' USER 'u' PASSWORD '***')) LAYOUT(HASHED()) LIFETIME(0)`,
		},
		{
			name:  "dictionary password with escapes",
			sql:   `SOURCE(CLICKHOUSE(TABLE 'src' USER 'u' PASSWORD 'p''w\\d\x3F\'x')) LIFETIME(0)`,
			lexer: LexerClickHouse,
			want:  `SOURCE(CLICKHOUSE(TABLE 'src' USER 'u' PASSWORD '***')) LIFETIME(0)`,
		},
		{
			name:  "dictionary password with a trailing backslash",
			sql:   `SOURCE(CLICKHOUSE(TABLE 'src' USER 'u' PASSWORD 'trailing\\')) LIFETIME(0)`,
			lexer: LexerClickHouse,
			want:  `SOURCE(CLICKHOUSE(TABLE 'src' USER 'u' PASSWORD '***')) LIFETIME(0)`,
		},
		{
			name:  "lowercase keyword",
			sql:   `SOURCE(MYSQL(port 3306 user 'u' password 'pw' db 'd' table 't'))`,
			lexer: LexerClickHouse,
			want:  `SOURCE(MYSQL(port 3306 user 'u' password '***' db 'd' table 't'))`,
		},
		{
			name:  "setting",
			sql:   `CREATE TABLE k (a String) ENGINE = Kafka SETTINGS kafka_broker_list = 'b:9092', kafka_sasl_password = 'pw'`,
			lexer: LexerClickHouse,
			want:  `CREATE TABLE k (a String) ENGINE = Kafka SETTINGS kafka_broker_list = 'b:9092', kafka_sasl_password = '***'`,
		},
		{
			name:  "comment between name and literal",
			sql:   "PASSWORD /* the password */ 'pw' -- trailing",
			lexer: LexerClickHouse,
			want:  "PASSWORD /* the password */ '***' -- trailing",
		},

		// Queries that set up credentials are not logged at all
		{
			name: "duckdb create secret with copy",
			sql:  "CREATE OR REPLACE TEMPORARY SECRET m__s3__secret (TYPE S3, URL_STYLE path, KEY_ID 'AKIA', SECRET 'shh', SESSION_TOKEN 'tok', REGION 'us-east-1'); COPY (SELECT 'a'\n) TO 's3://bucket/out.parquet'; DROP SECRET IF EXISTS m__s3__secret",
			want: OmittedQuery,
		},
		{
			name: "duckdb persistent secret",
			sql:  "create persistent secret if not exists a (type azure, connection_string 'AccountKey=k')",
			want: OmittedQuery,
		},
		{
			name: "duckdb create secret with an escape string",
			sql:  `CREATE OR REPLACE SECRET s (TYPE S3, KEY_ID 'id', SECRET E'head\'tail')`,
			want: OmittedQuery,
		},
		{
			name: "duckdb create secret with a dollar-quoted string",
			sql:  "CREATE OR REPLACE SECRET s (TYPE S3, KEY_ID 'id', SECRET $$dollar$$)",
			want: OmittedQuery,
		},
		{
			name: "duckdb credential setting",
			sql:  `SET s3_secret_access_key = 'abc\'; SET s3_access_key_id = 'AKIA'`,
			want: OmittedQuery,
		},
		{
			name: "motherduck token setting",
			sql:  "SET motherduck_token = 'tok'",
			want: OmittedQuery,
		},
		{
			name: "duckdb credential setting with a bound argument",
			sql:  "set global s3_session_token = ?",
			want: OmittedQuery,
		},

		// Forms that the raw text check misses are masked by the scanner
		{
			name: "create secret with a comment between the keywords",
			sql:  "CREATE /* c */ SECRET h (TYPE HTTP, EXTRA_HTTP_HEADERS MAP { 'Authorization' : 'Bearer abc' } )",
			want: "CREATE /* c */ SECRET h (TYPE HTTP, EXTRA_HTTP_HEADERS MAP { '***' : '***' } )",
		},
		{
			name: "setting with a comment and an escape string",
			sql:  `SET /* c */ s3_secret_access_key = E'a\'b'; SELECT 'visible'`,
			want: `SET /* c */ s3_secret_access_key = '***'; SELECT 'visible'`,
		},
		{
			name: "escape and dollar-quoted strings in a credential call",
			sql:  `SELECT * FROM s3('https://b/x', E'k\'ey', $tag$sec'ret$tag$, $$x$$)`,
			want: `SELECT * FROM s3('https://b/x', '***', '***', '***')`,
		},
		{
			name: "dollar-quoted string with a quote before a secret",
			sql:  "SELECT $$'$$ AS a FROM t WHERE password = 'pw'",
			want: "SELECT $$'$$ AS a FROM t WHERE password = '***'",
		},
		{
			name: "nested block comment with a quote before a secret",
			sql:  "/* outer /* inner */ ' */ SELECT * FROM t WHERE password = 'pw'",
			want: "/* outer /* inner */ ' */ SELECT * FROM t WHERE password = '***'",
		},
		{
			name: "positional parameters are not dollar quotes",
			sql:  "SELECT * FROM t WHERE password = $1 AND name = 'x' AND id = $2",
			want: "SELECT * FROM t WHERE password = $1 AND name = 'x' AND id = $2",
		},

		// Forms from review
		{
			name:  "clickhouse hash comment with a quote",
			sql:   "SELECT 1 # it's\nFROM s3('https://b/x', 'AKID', 'SK')",
			lexer: LexerClickHouse,
			want:  "SELECT 1 # it's\nFROM s3('https://b/x', '***', '***')",
		},
		{
			name: "duckdb quoted setting name",
			sql:  `SET "s3_secret_access_key" = 'SK'`,
			want: OmittedQuery,
		},
		{
			name:  "clickhouse quoted setting name",
			sql:   "CREATE TABLE k (a String) ENGINE = Kafka SETTINGS `kafka_sasl_password` = 'pw', kafka_topic_list = 't'",
			lexer: LexerClickHouse,
			want:  "CREATE TABLE k (a String) ENGINE = Kafka SETTINGS `kafka_sasl_password` = '***', kafka_topic_list = 't'",
		},
		{
			name: "url with a password in any function",
			sql:  "SELECT * FROM read_csv('https://u:pw@host/f.csv'), read_csv('https://host/f.csv')",
			want: "SELECT * FROM read_csv('***'), read_csv('https://host/f.csv')",
		},
		{
			name:  "odbc connection string",
			sql:   "SELECT * FROM odbc('DSN=x;UID=u;PWD=secret', 't')",
			lexer: LexerClickHouse,
			want:  "SELECT * FROM odbc('***', '***')",
		},
		{
			name: "connection string in any function",
			sql:  "SELECT * FROM postgres_scan('host=h user=u password=secret', 'public', 't')",
			want: "SELECT * FROM postgres_scan('***', 'public', 't')",
		},
		{
			name: "connection string with spaces around equals",
			sql:  "ATTACH 'host=h user=u password = secret' AS pg (TYPE postgres)",
			want: "ATTACH '***' AS pg (TYPE postgres)",
		},
		{
			name: "motherduck token in an attach path",
			sql:  "ATTACH 'md:my_db?motherduck_token=tok' AS md",
			want: "ATTACH '***' AS md",
		},
		{
			name: "url with a slash in the password",
			sql:  "SELECT * FROM read_csv('https://u:pa/ss@host/f.csv')",
			want: "SELECT * FROM read_csv('***')",
		},

		// Unchanged
		{
			name:  "literals that are not secrets",
			sql:   `SELECT 'password' AS a, concat('x', 'y') AS b, "it's" AS c FROM file('data.csv', 'CSV') -- don't`,
			lexer: LexerClickHouse,
			want:  `SELECT 'password' AS a, concat('x', 'y') AS b, "it's" AS c FROM file('data.csv', 'CSV') -- don't`,
		},
		{
			name:  "password set with identified by",
			sql:   `CREATE USER u IDENTIFIED WITH sha256_password BY 'user-pw'; ALTER USER v IDENTIFIED BY 'other-pw'; SELECT 'visible'`,
			lexer: LexerClickHouse,
			want:  `CREATE USER u IDENTIFIED WITH sha256_password BY '***'; ALTER USER v IDENTIFIED BY '***'; SELECT 'visible'`,
		},
		{
			name:  "credential call families",
			sql:   `SELECT * FROM paimonS3('https://b/x', 'id', 'secret'), deltaLakeAzure('conn', 'container', 'path', 'account', 'key'), arrowFlight('h:1', 'ds', 'u', 'pw')`,
			lexer: LexerClickHouse,
			want:  `SELECT * FROM paimonS3('https://b/x', '***', '***'), deltaLakeAzure('conn', '***', '***', '***', '***'), arrowFlight('h:1', '***', '***', '***')`,
		},
		{
			name: "bearer token in http headers",
			sql:  `SELECT * FROM http_get('https://api.example.com', headers => MAP {'Authorization': 'Bearer abc', 'Accept': 'json'})`,
			want: `SELECT * FROM http_get('https://api.example.com', headers => MAP {'Authorization': '***', 'Accept': 'json'})`,
		},
		{
			name: "camel case and hyphenated names",
			sql:  `SELECT 1 WHERE accessToken = 'camel-token' AND "api-key" = 'hyphen-key' AND gcpPrivateKey = 'pk' AND token_count = 'visible'`,
			want: `SELECT 1 WHERE accessToken = '***' AND "api-key" = '***' AND gcpPrivateKey = '***' AND token_count = 'visible'`,
		},
		{
			name: "create table",
			sql:  "CREATE TABLE secret_stuff AS SELECT 'x' AS token_count",
			want: "CREATE TABLE secret_stuff AS SELECT 'x' AS token_count",
		},
		{
			name: "urls with an @ after the host",
			sql:  "SELECT * FROM read_csv('https://host:8443/f.csv?owner=a@example.com'), read_csv('https://host/users/a:b@example.com/f.csv')",
			want: "SELECT * FROM read_csv('https://host:8443/f.csv?owner=a@example.com'), read_csv('https://host/users/a:b@example.com/f.csv')",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, RedactSecrets(tt.sql, tt.lexer))
		})
	}
}

func TestMayHoldCredentials(t *testing.T) {
	tests := []struct {
		sql  string
		want bool
	}{
		{"SET s3_secret_access_key = ?", true},
		{"SELECT * FROM t WHERE token = ?", true},
		{"CREATE SECRET s (TYPE S3, KEY_ID ?, SECRET ?)", true},
		{"SELECT * FROM S3Cluster ('default', ?, ?, ?)", true},
		{"SELECT * FROM s3(?, ?, ?)", true},
		{"SELECT ? AS secret_access_key", true},
		{"SELECT * FROM t WHERE id = ?", false},
		{"SELECT password_hash, token_count FROM my_s3 WHERE id = ?", false},
		{"SELECT s3 FROM t", false},
		{"SELECT * FROM odbc (?, 't')", true},
		{"SELECT * FROM t WHERE x = ? -- PASSWORD", true},
		{"CREATE USER u IDENTIFIED BY ?", true},
		{"SELECT * FROM icebergS3(?, ?, ?)", true},
		{"SELECT accessToken FROM t WHERE id = ?", true},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, MayHoldCredentials(tt.sql), tt.sql)
	}
}

func BenchmarkRedactSecrets(b *testing.B) {
	for _, size := range []int{2_000, 50_000} {
		// A typical metrics query, repeated to the size, which has no credentials.
		var sb strings.Builder
		for sb.Len() < size {
			sb.WriteString(`SELECT "publisher", SUM("bid_price") AS "total_bids" FROM "ad_bids" WHERE "domain" = 'news.example.com' AND "timestamp" >= '2026-01-01T00:00:00Z' GROUP BY 1 ORDER BY 2 DESC LIMIT 250; `)
		}
		sql := sb.String()
		b.Run(fmt.Sprintf("RedactSecrets/%d", size), func(b *testing.B) {
			b.SetBytes(int64(len(sql)))
			b.ReportAllocs()
			for b.Loop() {
				RedactSecrets(sql, LexerClickHouse)
			}
		})
		b.Run(fmt.Sprintf("MayHoldCredentials/%d", size), func(b *testing.B) {
			b.SetBytes(int64(len(sql)))
			b.ReportAllocs()
			for b.Loop() {
				MayHoldCredentials(sql)
			}
		})
	}
}
