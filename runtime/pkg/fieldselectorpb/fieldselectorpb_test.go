package fieldselectorpb

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
)

func TestResolve(t *testing.T) {
	tests := []struct {
		name     string
		selector *runtimev1.FieldSelector
		all      []string
		want     []string
		wantErr  bool
	}{
		{
			name:     "nil selector",
			selector: nil,
			all:      []string{"a", "b", "c"},
			wantErr:  true,
		},
		{
			name:     "all selector",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}},
			all:      []string{"a", "b", "c"},
			want:     []string{"a", "b", "c"},
		},
		{
			name:     "empty selector",
			selector: &runtimev1.FieldSelector{},
			all:      []string{"a", "b", "c"},
			wantErr:  true,
		},
		{
			name:     "fields selector",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_Fields{Fields: &runtimev1.StringListValue{Values: []string{"a", "b"}}}},
			all:      []string{"a", "b", "c"},
			want:     []string{"a", "b"},
		},
		{
			name:     "fields selector not found",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_Fields{Fields: &runtimev1.StringListValue{Values: []string{"a", "d"}}}},
			all:      []string{"a", "b", "c"},
			wantErr:  true,
		},
		{
			name:     "fields selector invert",
			selector: &runtimev1.FieldSelector{Invert: true, Selector: &runtimev1.FieldSelector_Fields{Fields: &runtimev1.StringListValue{Values: []string{"a", "b"}}}},
			all:      []string{"a", "b", "c"},
			want:     []string{"c"},
		},
		{
			name:     "fields selector invert all",
			selector: &runtimev1.FieldSelector{Invert: true, Selector: &runtimev1.FieldSelector_Fields{Fields: &runtimev1.StringListValue{Values: []string{"a", "b", "c"}}}},
			all:      []string{"a", "b", "c"},
			want:     nil,
		},
		{
			name:     "regex selector",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_Regex{Regex: "a|b"}},
			all:      []string{"a", "b", "c"},
			want:     []string{"a", "b"},
		},
		{
			name:     "regex selector invert",
			selector: &runtimev1.FieldSelector{Invert: true, Selector: &runtimev1.FieldSelector_Regex{Regex: "a|b"}},
			all:      []string{"a", "b", "c"},
			want:     []string{"c"},
		},
		{
			name:     "regex selector invert all",
			selector: &runtimev1.FieldSelector{Invert: true, Selector: &runtimev1.FieldSelector_Regex{Regex: ".*"}},
			all:      []string{"a", "b", "c"},
			want:     nil,
		},
		{
			name:     "invalid regex",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_Regex{Regex: "a|b|("}},
			all:      []string{"a", "b", "c"},
			wantErr:  true,
		},
		{
			name:     "duckdb selector",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "a, b"}},
			all:      []string{"a", "b", "c"},
			want:     []string{"a", "b"},
		},
		{
			name:     "duckdb selector invert",
			selector: &runtimev1.FieldSelector{Invert: true, Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "a, b"}},
			all:      []string{"a", "b", "c"},
			want:     []string{"c"},
		},
		{
			name:     "duckdb selector not found",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "a, d"}},
			all:      []string{"a", "b", "c"},
			wantErr:  true,
		},
		{
			name:     "duckdb columns regex",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "COLUMNS('a|b')"}},
			all:      []string{"a", "b", "c"},
			want:     []string{"a", "b"},
		},
		{
			name:     "duckdb columns regex invert",
			selector: &runtimev1.FieldSelector{Invert: true, Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "COLUMNS('a|b')"}},
			all:      []string{"a", "b", "c"},
			want:     []string{"c"},
		},
		{
			name:     "duckdb columns wildcard except",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "* EXCLUDE (c)"}},
			all:      []string{"a", "b", "c"},
			want:     []string{"a", "b"},
		},
		{
			name:     "duckdb columns lambda",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "COLUMNS(lambda c: c LIKE 'total_%')"}},
			all:      []string{"total_a", "b", "total_c"},
			want:     []string{"total_a", "total_c"},
		},
		{
			name:     "duckdb case insensitive and quoted names",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: `A, "b ""quoted"""`}},
			all:      []string{"a", `b "quoted"`, "c"},
			want:     []string{"a", `b "quoted"`},
		},
		{
			name:     "duckdb renamed field",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "a AS d"}},
			all:      []string{"a", "b", "c"},
			wantErr:  true,
		},
		{
			name:     "duckdb computed column",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "a, 1"}},
			all:      []string{"a", "b", "c"},
			wantErr:  true,
		},
		{
			name:     "duckdb subquery",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "COLUMNS(lambda c: c IN (SELECT 'a'))"}},
			all:      []string{"a", "b", "c"},
			wantErr:  true,
		},
		{
			name:     "duckdb other table",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "* FROM range(3) --"}},
			all:      []string{"a", "b", "c"},
			wantErr:  true,
		},
		{
			name:     "duckdb multiple statements",
			selector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "1 AS a; SELECT a"}},
			all:      []string{"a", "b", "c"},
			wantErr:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Resolve(tt.selector, tt.all)
			if (err != nil) != tt.wantErr {
				t.Errorf("Resolve() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Resolve() got = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestResolveDuckDBExpressionSandbox checks that a DuckDB selector expression from a project file
// cannot reach the runtime host, run statements other than the select, or leak data through errors.
func TestResolveDuckDBExpressionSandbox(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("s3cr3t-value"), 0o600))
	written := filepath.Join(dir, "written.csv")

	exprs := []string{
		// Extra statements around the select
		"1 AS a; COPY (SELECT 1) TO '" + written + "' (FORMAT CSV); SELECT a",
		"1 AS a; COPY (SELECT 1) TO '" + written + "' (FORMAT CSV);",
		// Reading files from the select list, surfacing the contents in a cast error
		"CAST((SELECT content FROM read_text('" + secret + "')) AS INTEGER)",
		// Reading files by replacing the FROM clause
		"CAST(content AS INTEGER) FROM read_text('" + secret + "') --",
		"* FROM read_text('" + secret + "') --",
		// Changing the database configuration
		"1 AS a; SET enable_external_access = true; SELECT a",
	}
	for _, expr := range exprs {
		t.Run(expr, func(t *testing.T) {
			fs := &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: expr}}
			res, err := Resolve(fs, []string{"a", "b"})
			require.Error(t, err, "resolved to %v", res)
			require.NotContains(t, err.Error(), "s3cr3t-value")
			require.NoFileExists(t, written)
		})
	}

	// The helper is still usable after the rejected expressions.
	res, err := Resolve(&runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_DuckdbExpression{DuckdbExpression: "* EXCLUDE (b)"}}, []string{"a", "b"})
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, res)
}

// TestResolveDuckDBExpressionStartsClean checks that state created by one expression is gone in the next.
func TestResolveDuckDBExpressionStartsClean(t *testing.T) {
	all := []string{"a", "b"}
	res, err := resolveDuckDBExpression("a FROM t; CREATE TABLE junk AS SELECT 1 AS b; SELECT 1 AS a --", all)
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, res)

	_, err = resolveDuckDBExpression("* FROM junk --", all)
	require.ErrorContains(t, err, "junk does not exist")
}
