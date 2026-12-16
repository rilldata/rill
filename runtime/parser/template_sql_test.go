package parser

import (
	"testing"
	"time"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/bigquery"
	"github.com/rilldata/rill/runtime/drivers/clickhouse"
	"github.com/rilldata/rill/runtime/drivers/databricks"
	"github.com/rilldata/rill/runtime/drivers/druid"
	"github.com/rilldata/rill/runtime/drivers/duckdb"
	"github.com/rilldata/rill/runtime/drivers/mysql"
	"github.com/rilldata/rill/runtime/drivers/pinot"
	"github.com/rilldata/rill/runtime/drivers/postgres"
	"github.com/rilldata/rill/runtime/drivers/redshift"
	"github.com/rilldata/rill/runtime/drivers/snowflake"
	"github.com/rilldata/rill/runtime/drivers/starrocks"
	"github.com/stretchr/testify/require"
)

// TestTemplateSQLString checks that as_sql_string renders any value as a single string literal in each dialect.
// The value is one that ends the literal early if either the quote or the backslash is left unescaped.
func TestTemplateSQLString(t *testing.T) {
	const value = `a\' OR 1=1 --`
	cases := []struct {
		dialect drivers.Dialect
		want    string
	}{
		// ANSI SQL: the backslash is an ordinary character.
		{ExpressionDialect, `'a\'' OR 1=1 --'`},
		{duckdb.DialectDuckDB, `'a\'' OR 1=1 --'`},
		{druid.DialectDruid, `'a\'' OR 1=1 --'`},
		{pinot.DialectPinot, `'a\'' OR 1=1 --'`},
		{postgres.DialectPostgres, `'a\'' OR 1=1 --'`},
		// Dialects with backslash escapes
		{clickhouse.DialectClickhouse, `'a\\'' OR 1=1 --'`},
		{mysql.DialectMySQL, `'a\\'' OR 1=1 --'`},
		{starrocks.DialectStarRocks, `'a\\'' OR 1=1 --'`},
		{snowflake.DialectSnowflake, `'a\\'' OR 1=1 --'`},
		{redshift.DialectRedshift, `'a\\'' OR 1=1 --'`},
		// Dialects with backslash escapes where a doubled quote does not escape the quote
		{bigquery.DialectBigQuery, `'a\\\' OR 1=1 --'`},
		{databricks.DialectDatabricks, `'a\\\' OR 1=1 --'`},
	}
	for _, tc := range cases {
		t.Run(tc.dialect.String(), func(t *testing.T) {
			data := TemplateData{Dialect: tc.dialect, ExtraProps: map[string]any{"args": map[string]any{"v": value, "l": []any{value, 1}}}}

			got, err := ResolveTemplate(`{{ as_sql_string .args.v }}`, data, false)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)

			// as_sql_list escapes strings the same way
			got, err = ResolveTemplate(`{{ as_sql_list .args.l }}`, data, false)
			require.NoError(t, err)
			require.Equal(t, "("+tc.want+", 1)", got)
		})
	}

	// Other characters that are special in some dialects
	got, err := ResolveTemplate(`{{ as_sql_string "a\nb" }}`, TemplateData{Dialect: bigquery.DialectBigQuery}, false)
	require.NoError(t, err)
	require.Equal(t, `'a\nb'`, got)
	got, err = ResolveTemplate(`{{ as_sql_string "a?b$1" }}`, TemplateData{Dialect: clickhouse.DialectClickhouse}, false)
	require.NoError(t, err)
	require.Equal(t, `'a\x3Fb\x241'`, got)
}

// TestTemplateSQLStringTypes checks how as_sql_string renders values that aren't strings.
func TestTemplateSQLStringTypes(t *testing.T) {
	data := TemplateData{Dialect: duckdb.DialectDuckDB, ExtraProps: map[string]any{"args": map[string]any{
		"str":   "it's",
		"empty": "",
		"int":   42,
		"float": 2024.0,
		"frac":  1.5,
		"bool":  true,
		"nil":   nil,
		"time":  time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC),
		"list":  []any{"a"},
		"map":   map[string]any{"a": "b"},
	}}}

	cases := map[string]string{
		`{{ as_sql_string .args.str }}`:                   `'it''s'`,
		`{{ as_sql_string .args.empty }}`:                 `''`,
		`{{ as_sql_string .args.int }}`:                   `'42'`,
		`{{ as_sql_string .args.float }}`:                 `'2024'`,
		`{{ as_sql_string .args.frac }}`:                  `'1.5'`,
		`{{ as_sql_string .args.bool }}`:                  `'true'`,
		`{{ as_sql_string .args.nil }}`:                   `NULL`,
		`{{ as_sql_string .args.missing }}`:               `NULL`,
		`{{ as_sql_string .args.time }}`:                  `'2024-01-02T03:04:05Z'`,
		`{{ .args.str | as_sql_string }}`:                 `'it''s'`,
		`{{ .args.str | upper | as_sql_string }}`:         `'IT''S'`,
		`{{ default "x" .args.missing | as_sql_string }}`: `'x'`,
	}
	for tmpl, want := range cases {
		got, err := ResolveTemplate(tmpl, data, false)
		require.NoError(t, err, tmpl)
		require.Equal(t, want, got, tmpl)
	}

	for _, tmpl := range []string{`{{ as_sql_string .args.list }}`, `{{ as_sql_string .args.map }}`} {
		_, err := ResolveTemplate(tmpl, data, false)
		require.ErrorContains(t, err, "as_sql_string", tmpl)
	}

	// The function is also available when a project is parsed.
	_, err := AnalyzeTemplate(`SELECT * FROM t WHERE a = {{ as_sql_string .args.a }} AND b IN {{ as_sql_list .args.b }} ORDER BY {{ as_sql_identifier "c" }}`)
	require.NoError(t, err)
}

// TestTemplateSQLIdentifier checks that as_sql_identifier renders any name as a single quoted identifier in each dialect.
func TestTemplateSQLIdentifier(t *testing.T) {
	cases := []struct {
		dialect drivers.Dialect
		name    string
		want    string
	}{
		{duckdb.DialectDuckDB, `revenue`, `"revenue"`},
		{duckdb.DialectDuckDB, `a"; DROP TABLE t; --`, `"a""; DROP TABLE t; --"`},
		{duckdb.DialectDuckDB, `my.table`, `"my.table"`},
		{clickhouse.DialectClickhouse, `a"b`, `"a""b"`},
		{mysql.DialectMySQL, "a`b", "`a``b`"},
		{starrocks.DialectStarRocks, "a`b", "`a``b`"},
		// Backslash escapes
		{clickhouse.DialectClickhouse, `a\" OR 1=1 --`, `"a\\"" OR 1=1 --"`},
		{bigquery.DialectBigQuery, "a\\` OR 1=1 --", "`a\\\\\\` OR 1=1 --`"},
		{bigquery.DialectBigQuery, "a\nb", "`a\\nb`"},
		// Snowflake quotes a plain name in uppercase, which is what it means unquoted, so it can't be read as a keyword or function
		{snowflake.DialectSnowflake, `current_user`, `"CURRENT_USER"`},
		{snowflake.DialectSnowflake, `Revenue_2`, `"REVENUE_2"`},
		{snowflake.DialectSnowflake, `a"b`, `"a""b"`},
		{snowflake.DialectSnowflake, `2a`, `"2a"`},
	}
	for _, tc := range cases {
		data := TemplateData{Dialect: tc.dialect, ExtraProps: map[string]any{"args": map[string]any{"name": tc.name}}}
		got, err := ResolveTemplate(`{{ as_sql_identifier .args.name }}`, data, false)
		require.NoError(t, err)
		require.Equal(t, tc.want, got)
	}

	// BigQuery reads a quoted name with dots as a path, which could point to another dataset.
	for _, name := range []string{"a.b", "other_dataset.secrets", "my-project.dataset.table"} {
		data := TemplateData{Dialect: bigquery.DialectBigQuery, ExtraProps: map[string]any{"args": map[string]any{"name": name}}}
		_, err := ResolveTemplate(`{{ as_sql_identifier .args.name }}`, data, false)
		require.ErrorContains(t, err, "contains a dot", name)
	}

	// An empty or missing name would render as nothing, which changes the meaning of the SQL around it.
	data := TemplateData{Dialect: duckdb.DialectDuckDB, ExtraProps: map[string]any{"args": map[string]any{"empty": "", "number": 1}}}
	for _, tmpl := range []string{`{{ as_sql_identifier .args.empty }}`, `{{ as_sql_identifier .args.missing }}`, `{{ as_sql_identifier .args.number }}`} {
		_, err := ResolveTemplate(tmpl, data, false)
		require.ErrorContains(t, err, "as_sql_identifier", tmpl)
	}

	// The name is usually not known when a project is parsed.
	meta, err := AnalyzeTemplate(`SELECT {{ as_sql_identifier .args.column }} FROM t`)
	require.NoError(t, err)
	require.Equal(t, `SELECT <no value> FROM t`, meta.ResolvedWithPlaceholders)
}

// TestTemplateSQLNoDialect checks that as_sql_string and as_sql_identifier fail in a template that isn't known to render SQL for a dialect,
// instead of quoting values for a dialect that may not be the one the text is used in.
// as_sql_list keeps working there, since existing templates use it without a dialect, such as in a canvas component.
func TestTemplateSQLNoDialect(t *testing.T) {
	data := TemplateData{ExtraProps: map[string]any{"args": map[string]any{"v": "x", "list": []any{"a'b", 1}}}}
	for _, fn := range []string{"as_sql_string", "as_sql_identifier"} {
		_, err := ResolveTemplate(`{{ `+fn+` .args.v }}`, data, false)
		require.ErrorContains(t, err, fn+" can only be used in SQL whose dialect is known")
	}
	got, err := ResolveTemplate(`{{ as_sql_list .args.list }}`, data, false)
	require.NoError(t, err)
	require.Equal(t, `('a''b', 1)`, got)
}

// TestTemplateEscapedDelimiters checks the escaping that the generators of templated files (the UI when it creates a model for a table,
// the CLI when it counts a table's rows) apply to text that isn't theirs, such as the name of a table in a connected database:
// they replace each opening delimiter with an action that prints it. The text must then resolve to itself, and not be evaluated.
func TestTemplateEscapedDelimiters(t *testing.T) {
	// Generated for tables named `{{ .env.secret }}` and `{{{{ env "secret" }}}}`
	sql := `select * from public.{{ "{{" }} .env.secret }} join {{ "{{" }}{{ "{{" }} env "secret" }}}}`
	want := `select * from public.{{ .env.secret }} join {{{{ env "secret" }}}}`

	meta, err := AnalyzeTemplate(sql)
	require.NoError(t, err)
	require.Empty(t, meta.Variables)
	require.Equal(t, want, meta.ResolvedWithPlaceholders)
	require.False(t, TemplateReferencesVariables(sql))

	got, err := ResolveTemplate(sql, TemplateData{Variables: map[string]string{"secret": "hunter2"}}, true)
	require.NoError(t, err)
	require.Equal(t, want, got)
	require.NotContains(t, got, "hunter2")
}
