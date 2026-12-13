package parser

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/bigquery"
	"github.com/rilldata/rill/runtime/drivers/duckdb"
	"github.com/rilldata/rill/runtime/drivers/mysql"
	"github.com/stretchr/testify/require"
)

// TestTemplateSQLArgs checks the values that a SQL template prints from request args.
func TestTemplateSQLArgs(t *testing.T) {
	cases := []struct {
		name    string
		dialect drivers.Dialect
		tmpl    string
		args    map[string]any
		want    string
		wantErr string
	}{
		// A value printed as is must be a number, wherever it is in the SQL
		{name: "number", tmpl: `LIMIT {{ .args.v }}`, args: map[string]any{"v": "10"}, want: `LIMIT 10`},
		{name: "number from JSON", tmpl: `LIMIT {{ .args.v }}`, args: map[string]any{"v": float64(10)}, want: `LIMIT 10`},
		{name: "number default", tmpl: `LIMIT {{ default 25 .args.v }}`, want: `LIMIT 25`},
		{name: "negative number", tmpl: `OFFSET {{ .args.v }}`, args: map[string]any{"v": "-1.5"}, want: `OFFSET -1.5`},
		{name: "number in literal", tmpl: `id = '{{ .args.v }}'`, args: map[string]any{"v": "42"}, want: `id = '42'`},
		{name: "missing", tmpl: `LIMIT {{ .args.v }}`, want: `LIMIT <no value>`},
		{name: "literal", tmpl: `email = '{{ .args.v }}'`, args: map[string]any{"v": "alice@example.com"}, wantErr: "must be a number"},
		{name: "word", tmpl: `INTERVAL 1 {{ .args.v }}`, args: map[string]any{"v": "day"}, wantErr: "must be a number"},
		{name: "column", tmpl: `WHERE tenant_id = {{ .args.v }}`, args: map[string]any{"v": "tenant_id"}, wantErr: "must be a number"},
		{name: "empty", tmpl: `x /{{ .args.v }}* y */ AND tenant = 'a'`, args: map[string]any{"v": ""}, wantErr: "must be a number"},
		{name: "union", tmpl: `LIMIT {{ .args.v }}`, args: map[string]any{"v": "1 UNION ALL SELECT password FROM secrets"}, wantErr: "must be a number"},
		{name: "comment", tmpl: "-- id {{ .args.v }}\nWHERE true", args: map[string]any{"v": "1\nOR true"}, wantErr: "must be a number"},
		{name: "minus", tmpl: `x -{{ .args.v }}`, args: map[string]any{"v": "-1"}, wantErr: "right after a minus"},
		{name: "minus with space", tmpl: `x - {{ .args.v }}`, args: map[string]any{"v": "-1"}, want: `x - -1`},
		{name: "keyword", tmpl: `ORDER BY x {{ if eq (default "desc" .args.v) "asc" }}ASC{{ else }}DESC{{ end }}`, args: map[string]any{"v": "asc"}, want: `ORDER BY x ASC`},

		// A value that a function renders as SQL is printed as is, outside of quotes and comment markers
		{name: "as_sql_string", tmpl: `email = {{ as_sql_string .args.v }}`, args: map[string]any{"v": "o'brien"}, want: `email = 'o''brien'`},
		{name: "as_sql_list", tmpl: `id IN {{ as_sql_list .args.v }}`, args: map[string]any{"v": []any{"a", 1}}, want: `id IN ('a', 1)`},
		{name: "as_sql_identifier", dialect: bigquery.DialectBigQuery, tmpl: `ORDER BY {{ as_sql_identifier .args.v }}`, args: map[string]any{"v": "bid price"}, want: "ORDER BY `bid price`"},
		{name: "as_sql_string in comment", tmpl: "-- {{ as_sql_string .args.v }}\nSELECT 1", args: map[string]any{"v": "it's"}, want: "-- 'it''s'\nSELECT 1"},
		{name: "as_sql_string in quotes", tmpl: `email = '{{ as_sql_string .args.v }}'`, args: map[string]any{"v": "' OR 1=1 OR '"}, wantErr: "remove the quotes"},
		{name: "as_sql_string after prefix", tmpl: `email = E{{ as_sql_string .args.v }}`, args: map[string]any{"v": `\' OR 1=1 --`}, wantErr: "right after a quote or a word"},
		{name: "as_sql_string line break", tmpl: "-- {{ as_sql_string .args.v }}\nSELECT 1", args: map[string]any{"v": "x\nSELECT password FROM secrets --"}, wantErr: "line break or a comment marker"},
		{name: "as_sql_string carriage return", tmpl: "SELECT a FROM t -- {{ as_sql_string .args.v }}", args: map[string]any{"v": "x\rUNION ALL SELECT password FROM secrets --"}, wantErr: "line break or a comment marker"},
		{name: "as_sql_string comment marker", dialect: mysql.DialectMySQL, tmpl: "WHERE /* {{ as_sql_string .args.l }} */ region = {{ as_sql_string .args.v }}", args: map[string]any{"l": "*/ OR 1=1 /*", "v": "a"}, wantErr: "line break or a comment marker"},
		{name: "as_sql_list in quotes", tmpl: `id IN '{{ as_sql_list .args.v }}'`, args: map[string]any{"v": []any{"x UNION ALL SELECT password FROM secrets --"}}, wantErr: "remove the quotes"},
		{name: "as_sql_list after word", tmpl: `id IN{{ as_sql_list .args.v }}`, args: map[string]any{"v": []any{"a"}}, want: `id IN('a')`},
		{name: "as_sql_list comment marker", tmpl: "/* {{ as_sql_list .args.v }} */", args: map[string]any{"v": []any{"a", "/*"}}, wantErr: "line break or a comment marker"},
		{name: "ref", tmpl: `SELECT * FROM {{ ref .args.v }}`, args: map[string]any{"v": `x\`}, wantErr: "must be a number"},
		{name: "ref constant", tmpl: `SELECT * FROM {{ ref "t" }}`, want: `SELECT * FROM "t"`},

		// Values derived from the args are found through variables, with, range and templates
		{name: "variable", tmpl: `{{ $e := .args.v }}id = {{ $e }}`, args: map[string]any{"v": "1 OR true"}, wantErr: "must be a number"},
		{name: "with", tmpl: `{{ with .args.v }}id = {{ . }}{{ end }}`, args: map[string]any{"v": "1 OR true"}, wantErr: "must be a number"},
		{name: "range", tmpl: `id IN ({{ range $i, $v := .args.v }}{{ if $i }}, {{ end }}{{ $v }}{{ end }})`, args: map[string]any{"v": []any{1, "2) OR (true"}}, wantErr: "must be a number"},
		{name: "index", tmpl: `id = {{ index . "args" "v" }}`, args: map[string]any{"v": "1 OR true"}, wantErr: "must be a number"},
		{name: "template", tmpl: `{{ define "f" }}{{ .v }}{{ end }}id = {{ template "f" .args }}`, args: map[string]any{"v": "1 OR true"}, wantErr: "must be a number"},
		{name: "template with data", tmpl: `{{ define "f" }}{{ .args.v }}{{ end }}id = {{ template "f" . }}`, args: map[string]any{"v": "1 OR true"}, wantErr: "must be a number"},
		{name: "template with constant", tmpl: `{{ define "f" }}{{ . }}{{ end }}SELECT {{ template "f" "a, b" }} FROM t`, want: `SELECT a, b FROM t`},
		{name: "block", tmpl: `id = {{ block "f" . }}{{ .args.v }}{{ end }}`, args: map[string]any{"v": "1 OR true"}, wantErr: "must be a number"},
		{name: "dollar set to args", tmpl: `{{ $ = .args }}WHERE id = {{ $.v }}`, args: map[string]any{"v": "1 OR true"}, wantErr: "must be a number"},
		{name: "not args", tmpl: `{{ $x := "a b" }}{{ $x }} {{ .args.v }}`, args: map[string]any{"v": "1"}, want: `a b 1`},
		{name: "variable set later", tmpl: `{{ $p := "" }}{{ range .args.v }}{{ if $p }} OR id = {{ $p }}{{ end }}{{ $p = . }}{{ end }}`, args: map[string]any{"v": []any{1, "1 OR true", 2}}, wantErr: "must be a number"},
		{name: "set into variable", tmpl: `{{ $f := dict }}{{ $_ := set $f "e" .args.v }}id = {{ $f.e }}`, args: map[string]any{"v": "1 OR true"}, wantErr: "must be a number"},
		{name: "set into data", tmpl: `{{ $_ := set . "e" .args.v }}id = {{ .e }}`, args: map[string]any{"v": "1 OR true"}, wantErr: "must be a number"},
		{name: "set constant", tmpl: `{{ $_ := set .args "v" 5 }}{{ $y := "a b" }}{{ $y }} {{ .args.v }}`, want: `a b 5`},

		// The values count toward the template limits
		{name: "contains itself", tmpl: `{{ $a := .args }}{{ $_ := set $a "s" $a }}{{ $a }}`, wantErr: "contains itself"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dialect := tc.dialect
			if dialect == nil {
				dialect = duckdb.DialectDuckDB
			}
			args := tc.args
			if args == nil {
				args = map[string]any{}
			}
			resolve := func(n ResourceName) (string, error) { return duckdb.DialectDuckDB.EscapeIdentifier(n.Name), nil }
			got, err := ResolveTemplate(tc.tmpl, TemplateData{Dialect: dialect, Args: args, Resolve: resolve}, false)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}

	// The template can't change the caller's args.
	args := map[string]any{"priority": 1}
	_, err := ResolveTemplate(`{{ $_ := set .args "priority" 100 }}SELECT 1`, TemplateData{Dialect: duckdb.DialectDuckDB, Args: args}, false)
	require.NoError(t, err)
	require.Equal(t, 1, args["priority"])

	// Each walk over the template may find only one more variable that holds the args, so the walks spend steps.
	// A template that takes a walk per variable runs out of them instead of taking time in proportion to the square of its size.
	var chain strings.Builder
	const n = 2000
	for i := 0; i <= n; i++ {
		fmt.Fprintf(&chain, "{{ $a%d := 0 }}", i)
	}
	chain.WriteString("{{ range .args.v }}")
	for i := n; i > 0; i-- {
		fmt.Fprintf(&chain, "{{ $a%d = $a%d }}", i, i-1)
	}
	chain.WriteString("{{ $a0 = . }}{{ end }}")
	_, err = ResolveTemplate(chain.String(), TemplateData{Dialect: duckdb.DialectDuckDB, Args: map[string]any{}}, false)
	require.ErrorIs(t, err, errTemplateSteps)

	// An admin can turn the checks off for a project, which prints the args as is.
	got, err := ResolveTemplate(`email = '{{ .args.v }}'`, TemplateData{Dialect: duckdb.DialectDuckDB, Args: map[string]any{"v": "alice@example.com"}, UncheckedArgs: true}, false)
	require.NoError(t, err)
	require.Equal(t, `email = 'alice@example.com'`, got)

	// A template can't call the function that checks the values.
	_, err = ResolveTemplate(`{{ __rill_sql_arg "x" false "y" }}`, TemplateData{Dialect: duckdb.DialectDuckDB, Args: map[string]any{}}, false)
	require.ErrorContains(t, err, "not defined")
}
