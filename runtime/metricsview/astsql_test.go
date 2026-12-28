package metricsview

import (
	"strings"
	"testing"
	"unicode"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/bigquery"
	"github.com/rilldata/rill/runtime/drivers/clickhouse"
	"github.com/rilldata/rill/runtime/drivers/databricks"
	"github.com/rilldata/rill/runtime/drivers/druid"
	"github.com/rilldata/rill/runtime/drivers/duckdb"
	"github.com/rilldata/rill/runtime/drivers/pinot"
	"github.com/rilldata/rill/runtime/drivers/snowflake"
	"github.com/rilldata/rill/runtime/drivers/starrocks"
	"github.com/stretchr/testify/require"
)

// TestDerivedTableAliases verifies that every FROM (...) / JOIN (...) derived table
// emitted by AST.SQL() has a table alias. MySQL-protocol engines such as StarRocks
// reject unaliased derived tables with Error 1064: "Every derived table must have its own alias".
func TestDerivedTableAliases(t *testing.T) {
	mv := &runtimev1.MetricsViewSpec{
		Table: "events",
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
			{Name: "publisher", Column: "publisher", DisplayName: "Publisher Name"},
			{Name: "domain", Column: "domain", DisplayName: "Domain Name"},
		},
		Measures: []*runtimev1.MetricsViewSpec_Measure{
			{Name: "count", Expression: "count(*)", DisplayName: "Total Count", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
		},
	}
	sec := skipMetricsViewSecurity{}

	limit := int64(100)
	subqueryWhere := &Expression{
		Condition: &Condition{
			Operator: OperatorIn,
			Expressions: []*Expression{
				{Name: "publisher"},
				{Subquery: &Subquery{
					Dimension: Dimension{Name: "publisher"},
					Measures:  []Measure{{Name: "count"}},
					Having: &Expression{
						Condition: &Condition{
							Operator: OperatorGt,
							Expressions: []*Expression{
								{Name: "count"},
								{Value: 10},
							},
						},
					},
				}},
			},
		},
	}

	queries := []struct {
		name string
		qry  *Query
	}{
		{
			name: "display_names_export",
			qry: &Query{
				MetricsView:     "mv",
				Dimensions:      []Dimension{{Name: "publisher"}},
				Measures:        []Measure{{Name: "count"}},
				Sort:            []Sort{{Name: "count", Desc: true}},
				Limit:           &limit,
				UseDisplayNames: true,
			},
		},
		{
			name: "subquery_filter",
			qry: &Query{
				MetricsView: "mv",
				Dimensions:  []Dimension{{Name: "publisher"}, {Name: "domain"}},
				Measures:    []Measure{{Name: "count"}},
				Where:       subqueryWhere,
			},
		},
		{
			name: "display_names_with_subquery_and_having",
			qry: &Query{
				MetricsView: "mv",
				Dimensions:  []Dimension{{Name: "publisher"}},
				Measures:    []Measure{{Name: "count"}},
				Where:       subqueryWhere,
				Having: &Expression{
					Condition: &Condition{
						Operator: OperatorGt,
						Expressions: []*Expression{
							{Name: "count"},
							{Value: 5},
						},
					},
				},
				Sort:            []Sort{{Name: "count", Desc: true}},
				Limit:           &limit,
				UseDisplayNames: true,
			},
		},
	}

	dialects := []drivers.Dialect{
		bigquery.DialectBigQuery,
		clickhouse.DialectClickhouse,
		databricks.DialectDatabricks,
		druid.DialectDruid,
		duckdb.DialectDuckDB,
		pinot.DialectPinot,
		snowflake.DialectSnowflake,
		starrocks.DialectStarRocks,
	}

	for _, dialect := range dialects {
		t.Run(dialect.String(), func(t *testing.T) {
			for _, tc := range queries {
				t.Run(tc.name, func(t *testing.T) {
					ast, err := NewAST(mv, sec, tc.qry, dialect)
					require.NoError(t, err)

					sql1, args1, err := ast.SQL()
					require.NoError(t, err)
					requireAllDerivedTablesAliased(t, sql1)

					// AST.SQL() must be idempotent across repeated calls.
					sql2, args2, err := ast.SQL()
					require.NoError(t, err)
					require.Equal(t, sql1, sql2)
					require.Equal(t, args1, args2)
				})
			}
		})
	}
}

func TestWriteSelectWithDisplayNamesFallbackAlias(t *testing.T) {
	tbl := "`events`"
	ast := &AST{
		Query:   &Query{UseDisplayNames: true},
		Dialect: starrocks.DialectStarRocks,
		Root: &SelectNode{
			// Explicitly empty Alias to exercise fallback.
			DimFields:     []FieldNode{{Name: "publisher", DisplayName: "Publisher", Expr: "`publisher`"}},
			MeasureFields: []FieldNode{{Name: "count", DisplayName: "Count", Expr: "count(*)"}},
			FromTable:     &tbl,
			Group:         true,
		},
	}

	sql, _, err := ast.SQL()
	require.NoError(t, err)
	require.Equal(t, "SELECT `publisher` AS `Publisher`, `count` AS `Count` FROM (SELECT (`publisher`) AS `publisher`, (count(*)) AS `count` FROM `events` GROUP BY 1) t", sql)
	requireAllDerivedTablesAliased(t, sql)
}

// requireAllDerivedTablesAliased parses sql at a lexical level and asserts that every
// FROM (...) or JOIN (...) derived table has a non-keyword alias following its closing ')'.
func requireAllDerivedTablesAliased(t *testing.T, sql string) {
	t.Helper()

	upper := strings.ToUpper(sql)
	derivedCount := 0
	var quote byte
	for i := 0; i < len(sql); i++ {
		ch := sql[i]
		if quote != 0 {
			if ch == quote {
				if i+1 < len(sql) && sql[i+1] == quote {
					i++ // escaped quote
					continue
				}
				quote = 0
			}
			continue
		}
		if ch == '\'' || ch == '"' || ch == '`' {
			quote = ch
			continue
		}

		var kwLen int
		switch {
		case hasKeywordAt(upper, i, "FROM"):
			kwLen = 4
		case hasKeywordAt(upper, i, "JOIN"):
			kwLen = 4
		default:
			continue
		}

		j := skipSpaces(sql, i+kwLen)
		if j >= len(sql) || sql[j] != '(' {
			continue
		}
		derivedCount++

		closeIdx := findMatchingParen(t, sql, j)
		k := skipSpaces(sql, closeIdx+1)
		require.Less(t, k, len(sql), "derived table at offset %d has no alias in SQL: %s", j, sql)

		token, next := readToken(sql, k)
		if strings.EqualFold(token, "AS") {
			k = skipSpaces(sql, next)
			require.Less(t, k, len(sql), "derived table AS at offset %d has no alias in SQL: %s", j, sql)
			token, _ = readToken(sql, k)
		}
		require.NotEmpty(t, token, "derived table at offset %d has no alias in SQL: %s", j, sql)
		require.False(t, isClauseKeyword(token), "derived table at offset %d followed by keyword %q instead of alias in SQL: %s", j, token, sql)
	}
	require.Positive(t, derivedCount, "expected at least one derived table in SQL: %s", sql)
}

func hasKeywordAt(upper string, i int, kw string) bool {
	if i+len(kw) > len(upper) || upper[i:i+len(kw)] != kw {
		return false
	}
	if i > 0 && isIdentChar(upper[i-1]) {
		return false
	}
	if i+len(kw) < len(upper) && isIdentChar(upper[i+len(kw)]) {
		return false
	}
	return true
}

func isIdentChar(b byte) bool {
	return b == '_' || unicode.IsLetter(rune(b)) || unicode.IsDigit(rune(b))
}

func skipSpaces(s string, i int) int {
	for i < len(s) && unicode.IsSpace(rune(s[i])) {
		i++
	}
	return i
}

func findMatchingParen(t *testing.T, sql string, openIdx int) int {
	t.Helper()
	depth := 0
	var quote byte
	for i := openIdx; i < len(sql); i++ {
		ch := sql[i]
		if quote != 0 {
			if ch == quote {
				if i+1 < len(sql) && sql[i+1] == quote {
					i++
					continue
				}
				quote = 0
			}
			continue
		}
		switch ch {
		case '\'', '"', '`':
			quote = ch
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	t.Fatalf("unbalanced parenthesis at offset %d in SQL: %s", openIdx, sql)
	return -1
}

func readToken(sql string, i int) (string, int) {
	if i >= len(sql) {
		return "", i
	}
	if sql[i] == '"' || sql[i] == '`' {
		q := sql[i]
		j := i + 1
		for j < len(sql) {
			if sql[j] == q {
				if j+1 < len(sql) && sql[j+1] == q {
					j += 2
					continue
				}
				return sql[i : j+1], j + 1
			}
			j++
		}
		return sql[i:], len(sql)
	}
	j := i
	for j < len(sql) && isIdentChar(sql[j]) {
		j++
	}
	return sql[i:j], j
}

func isClauseKeyword(tok string) bool {
	switch strings.ToUpper(tok) {
	case "WHERE", "GROUP", "ORDER", "LIMIT", "OFFSET", "HAVING", "UNION", "INTERSECT", "EXCEPT",
		"ON", "USING", "LEFT", "RIGHT", "INNER", "OUTER", "FULL", "CROSS", "JOIN", "SET", "VALUES":
		return true
	default:
		return false
	}
}
