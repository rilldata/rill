package duckdbsql

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEvaluateBool(t *testing.T) {
	cases := []struct {
		expr    string
		want    bool
		wantErr bool
	}{
		{
			expr: "true",
			want: true,
		},
		{
			expr: "false",
			want: false,
		},
		{
			expr: "1 = 1",
			want: true,
		},
		{
			expr: "1 < 0",
			want: false,
		},
		{
			expr: "true = 'true'",
			want: true,
		},
		{
			expr: "'hello' = 'world'",
			want: false,
		},
		{
			expr: "CASE WHEN 1 = 1 THEN true ELSE false END",
			want: true,
		},
		{
			expr:    "0 + 0",
			wantErr: true,
		},
		{
			expr:    "1 + 1",
			wantErr: true,
		},
		{
			expr:    "CURRENT_TIMESTAMP",
			wantErr: true,
		},
		{
			expr:    "10 * 'foo'",
			wantErr: true,
		},
		{
			expr:    "syntax 'error",
			wantErr: true,
		},
		{
			expr:    "NULL = 'example.com'",
			wantErr: true,
		},
		{
			expr:    "",
			wantErr: true,
		},
	}
	for i, tc := range cases {
		t.Run(fmt.Sprintf("Case%d", i), func(t *testing.T) {
			got, err := EvaluateBool(tc.expr)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.want, got)
			}
		})
	}
}

func TestValidateBool(t *testing.T) {
	require.NoError(t, ValidateBool("1 = 1"))
	require.NoError(t, ValidateBool("NULL = 'example.com'"))
	require.NoError(t, ValidateBool("false OR NULL != 'example.com'"))
	require.Error(t, ValidateBool("1 + 1"))
	require.Error(t, ValidateBool("syntax 'error"))
}

// TestEvaluateBoolStatements checks that an expression can't end the query and run statements of its own in the database that every caller shares.
func TestEvaluateBoolStatements(t *testing.T) {
	// A macro that replaces the function that Format calls would rewrite the SQL of every model that the process formats afterwards.
	_, err := EvaluateBool("true) AS v); CREATE OR REPLACE MACRO json_deserialize_sql(x) AS 'SELECT 1'; SELECT true AS b, true AS is_bool FROM (SELECT (true")
	require.ErrorContains(t, err, "invalid expression")
	_, err = EvaluateBool("true) AS v); SELECT true AS b, true AS is_bool FROM (SELECT (true")
	require.ErrorContains(t, err, "invalid expression")

	ast, err := Parse("SELECT 2")
	require.NoError(t, err)
	sql, err := ast.Format()
	require.NoError(t, err)
	require.Equal(t, "SELECT 2", sql)
}
