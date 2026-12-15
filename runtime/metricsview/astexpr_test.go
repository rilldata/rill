package metricsview

import (
	"strings"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/clickhouse"
	"github.com/rilldata/rill/runtime/drivers/databricks"
	"github.com/rilldata/rill/runtime/drivers/duckdb"
	"github.com/rilldata/rill/runtime/drivers/snowflake"
	"github.com/stretchr/testify/require"
)

func TestArrayContainsCondition(t *testing.T) {
	mv := &runtimev1.MetricsViewSpec{
		Table:     "test_table",
		Database:  "",
		Connector: "",
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
			{Name: "id", Column: "id"},
			{Name: "tags", Column: "tags", Unnest: true},
			{Name: "city", Column: "city"},
		},
		Measures: []*runtimev1.MetricsViewSpec_Measure{
			{Name: "count", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
		},
	}
	sec := skipMetricsViewSecurity{}

	tests := []struct {
		name     string
		dialect  drivers.Dialect
		dims     []Dimension
		where    *Expression
		wantSQL  string
		wantArgs []any
	}{
		{
			name:    "duckdb: in on unnest dim uses list_has_any",
			dialect: duckdb.DialectDuckDB,
			where: &Expression{Condition: &Condition{
				Operator: OperatorIn,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{"a", "b", "c"}},
				},
			}},
			wantSQL:  `(list_has_any(("tags"), [?,?,?]))`,
			wantArgs: []any{"a", "b", "c"},
		},
		{
			name:    "duckdb: nin on unnest dim uses NOT list_has_any",
			dialect: duckdb.DialectDuckDB,
			where: &Expression{Condition: &Condition{
				Operator: OperatorNin,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{"a", "b"}},
				},
			}},
			wantSQL:  `(NOT list_has_any(("tags"), [?,?]))`,
			wantArgs: []any{"a", "b"},
		},
		{
			name:    "duckdb: in on unnest dim with empty list",
			dialect: duckdb.DialectDuckDB,
			where: &Expression{Condition: &Condition{
				Operator: OperatorIn,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{}},
				},
			}},
			wantSQL:  `FALSE`,
			wantArgs: nil,
		},
		{
			name:    "duckdb: nin on unnest dim with empty list",
			dialect: duckdb.DialectDuckDB,
			where: &Expression{Condition: &Condition{
				Operator: OperatorNin,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{}},
				},
			}},
			wantSQL:  `TRUE`,
			wantArgs: nil,
		},
		{
			name:    "duckdb: in on unnest dim with null value in list",
			dialect: duckdb.DialectDuckDB,
			where: &Expression{Condition: &Condition{
				Operator: OperatorIn,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{"a", nil, "b"}},
				},
			}},
			wantSQL:  `(list_has_any(("tags"), [?,?,?]))`,
			wantArgs: []any{"a", nil, "b"},
		},
		{
			name:    "clickhouse: in on unnest dim uses hasAny",
			dialect: clickhouse.DialectClickhouse,
			where: &Expression{Condition: &Condition{
				Operator: OperatorIn,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{"a", "b"}},
				},
			}},
			wantSQL:  `(hasAny(("tags"), [?,?]))`,
			wantArgs: []any{"a", "b"},
		},
		{
			name:    "clickhouse: nin on unnest dim uses NOT hasAny",
			dialect: clickhouse.DialectClickhouse,
			where: &Expression{Condition: &Condition{
				Operator: OperatorNin,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{"a", "b"}},
				},
			}},
			wantSQL:  `(NOT hasAny(("tags"), [?,?]))`,
			wantArgs: []any{"a", "b"},
		},
		{
			name:    "clickhouse: in on unnest dim with null values",
			dialect: clickhouse.DialectClickhouse,
			where: &Expression{Condition: &Condition{
				Operator: OperatorIn,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{nil, "a"}},
				},
			}},
			wantSQL:  `(hasAny(("tags"), [?,?]))`,
			wantArgs: []any{nil, "a"},
		},
		{
			name:    "databricks: in on unnest dim uses arrays_overlap",
			dialect: databricks.DialectDatabricks,
			where: &Expression{Condition: &Condition{
				Operator: OperatorIn,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{"a", "b"}},
				},
			}},
			wantSQL:  "(COALESCE(arrays_overlap((`tags`), array(?,?)), FALSE))",
			wantArgs: []any{"a", "b"},
		},
		{
			name:    "databricks: nin on unnest dim uses NOT arrays_overlap",
			dialect: databricks.DialectDatabricks,
			where: &Expression{Condition: &Condition{
				Operator: OperatorNin,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{"a", "b"}},
				},
			}},
			wantSQL:  "(NOT COALESCE(arrays_overlap((`tags`), array(?,?)), FALSE))",
			wantArgs: []any{"a", "b"},
		},
		{
			name:    "databricks: in on unnest dim already in select falls back to normal IN",
			dialect: databricks.DialectDatabricks,
			dims:    []Dimension{{Name: "tags"}},
			where: &Expression{Condition: &Condition{
				Operator: OperatorIn,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{"a", "b"}},
				},
			}},
			wantSQL:  "((`t0`.`tags`) IN (?,?))",
			wantArgs: []any{"a", "b"},
		},
		{
			name:    "snowflake: in on unnest dim uses FILTER",
			dialect: snowflake.DialectSnowflake,
			where: &Expression{Condition: &Condition{
				Operator: OperatorIn,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{"a", "b"}},
				},
			}},
			wantSQL:  "COALESCE(ARRAY_SIZE(FILTER(tags, t2 -> ((t2::VARCHAR) IN (?,?)))) > 0, FALSE)",
			wantArgs: []any{"a", "b"},
		},
		{
			name:    "duckdb: in on non-unnest dim uses normal IN",
			dialect: duckdb.DialectDuckDB,
			where: &Expression{Condition: &Condition{
				Operator: OperatorIn,
				Expressions: []*Expression{
					{Name: "city"},
					{Value: []any{"NYC", "LA"}},
				},
			}},
			wantSQL:  `(("city") IN (?,?))`,
			wantArgs: []any{"NYC", "LA"},
		},
		{
			name:    "duckdb: nin on non-unnest dim uses normal NOT IN",
			dialect: duckdb.DialectDuckDB,
			where: &Expression{Condition: &Condition{
				Operator: OperatorNin,
				Expressions: []*Expression{
					{Name: "city"},
					{Value: []any{"NYC"}},
				},
			}},
			wantSQL:  `(("city") NOT IN (?) OR ("city") IS NULL)`,
			wantArgs: []any{"NYC"},
		},
		{
			name:    "duckdb: in on unnest dim nested in AND",
			dialect: duckdb.DialectDuckDB,
			where: &Expression{Condition: &Condition{
				Operator: OperatorAnd,
				Expressions: []*Expression{
					{Condition: &Condition{
						Operator: OperatorIn,
						Expressions: []*Expression{
							{Name: "tags"},
							{Value: []any{"a", "b"}},
						},
					}},
					{Condition: &Condition{
						Operator: OperatorEq,
						Expressions: []*Expression{
							{Name: "city"},
							{Value: "NYC"},
						},
					}},
				},
			}},
			wantSQL:  `((list_has_any(("tags"), [?,?])) AND (("city") = ?))`,
			wantArgs: []any{"a", "b", "NYC"},
		},
		{
			name:    "duckdb: in on unnest dim already in select falls back to normal IN",
			dialect: duckdb.DialectDuckDB,
			dims:    []Dimension{{Name: "tags"}},
			where: &Expression{Condition: &Condition{
				Operator: OperatorIn,
				Expressions: []*Expression{
					{Name: "tags"},
					{Value: []any{"a", "b"}},
				},
			}},
			// When tags is in the query dimensions, it's already unnested via lateral join, so falls back to normal IN.
			// The AST qualifies the column with a table alias from the lateral unnest join.
			wantSQL:  `(("t0"."tags") IN (?,?))`,
			wantArgs: []any{"a", "b"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qry := &Query{
				MetricsView: "test",
				Dimensions:  tt.dims,
				Measures:    []Measure{{Name: "count"}},
				Where:       tt.where,
			}

			ast, err := NewAST(mv, sec, qry, tt.dialect)
			require.NoError(t, err)

			sql, args, err := ast.SQLForExpression(tt.where, nil, false, false)
			require.NoError(t, err)
			require.Equal(t, tt.wantSQL, sql)
			require.Equal(t, tt.wantArgs, args)
		})
	}
}

func TestLookupDimensionFilter(t *testing.T) {
	mv := &runtimev1.MetricsViewSpec{
		Table: "facts",
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
			{Name: "app_id", Column: "app_id"},
			{Name: "category", Column: "app_id", LookupTable: "app_dict", LookupKeyColumn: "app_id", LookupValueColumn: "category"},
			{Name: "category_or_unknown", Column: "app_id", LookupTable: "app_dict", LookupKeyColumn: "app_id", LookupValueColumn: "category", LookupDefaultExpression: "'Unknown'"},
		},
		Measures: []*runtimev1.MetricsViewSpec_Measure{
			{Name: "count", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
		},
	}
	sec := skipMetricsViewSecurity{}

	const lookupSQL = `dictGet('app_dict', 'category', "app_id")`
	const lookupWithDefaultSQL = `dictGetOrDefault('app_dict', 'category', "app_id", 'Unknown')`

	tests := []struct {
		name     string
		dims     []Dimension
		where    *Expression
		wantSQL  string
		wantArgs []any
	}{
		{
			name:     "in filters through the lookup table keys",
			where:    &Expression{Condition: &Condition{Operator: OperatorIn, Expressions: []*Expression{{Name: "category"}, {Value: []any{"Games"}}}}},
			wantSQL:  `"app_id" IN (SELECT "app_id" FROM "app_dict" WHERE ((category) IN (?)))`,
			wantArgs: []any{"Games"},
		},
		{
			name:     "ilike filters through the lookup table keys",
			where:    &Expression{Condition: &Condition{Operator: OperatorIlike, Expressions: []*Expression{{Name: "category"}, {Value: "%game%"}}}},
			wantSQL:  `"app_id" IN (SELECT "app_id" FROM "app_dict" WHERE ((category)::Nullable(TEXT) ILIKE ?::Nullable(TEXT)))`,
			wantArgs: []any{"%game%"},
		},
		{
			name:     "neq filters through the lookup table keys",
			where:    &Expression{Condition: &Condition{Operator: OperatorNeq, Expressions: []*Expression{{Name: "category"}, {Value: "Games"}}}},
			wantSQL:  `"app_id" IN (SELECT "app_id" FROM "app_dict" WHERE ((category) != ?))`,
			wantArgs: []any{"Games"},
		},
		{
			name:     "nin with null filters through the lookup table keys",
			where:    &Expression{Condition: &Condition{Operator: OperatorNin, Expressions: []*Expression{{Name: "category"}, {Value: []any{"Games", nil}}}}},
			wantSQL:  `"app_id" IN (SELECT "app_id" FROM "app_dict" WHERE ((category) NOT IN (?) AND (category) IS NOT NULL))`,
			wantArgs: []any{"Games"},
		},
		{
			name:     "in with null filters on the dimension expression",
			where:    &Expression{Condition: &Condition{Operator: OperatorIn, Expressions: []*Expression{{Name: "category"}, {Value: []any{nil}}}}},
			wantSQL:  `((` + lookupSQL + `) IS NULL)`,
			wantArgs: nil,
		},
		{
			name:     "in with null and values filters on the dimension expression",
			where:    &Expression{Condition: &Condition{Operator: OperatorIn, Expressions: []*Expression{{Name: "category"}, {Value: []any{"Games", nil}}}}},
			wantSQL:  `((` + lookupSQL + `) IN (?) OR (` + lookupSQL + `) IS NULL)`,
			wantArgs: []any{"Games"},
		},
		{
			name:     "eq null filters on the dimension expression",
			where:    &Expression{Condition: &Condition{Operator: OperatorEq, Expressions: []*Expression{{Name: "category"}, {Value: nil}}}},
			wantSQL:  `((` + lookupSQL + `) IS NULL)`,
			wantArgs: nil,
		},
		{
			name:     "nin filters on the dimension expression",
			where:    &Expression{Condition: &Condition{Operator: OperatorNin, Expressions: []*Expression{{Name: "category"}, {Value: []any{"Games"}}}}},
			wantSQL:  `((` + lookupSQL + `) NOT IN (?) OR (` + lookupSQL + `) IS NULL)`,
			wantArgs: []any{"Games"},
		},
		{
			name:     "nilike filters on the dimension expression",
			where:    &Expression{Condition: &Condition{Operator: OperatorNilike, Expressions: []*Expression{{Name: "category"}, {Value: "%game%"}}}},
			wantSQL:  `((` + lookupSQL + `)::Nullable(TEXT) NOT ILIKE ?::Nullable(TEXT) OR (` + lookupSQL + `) IS NULL)`,
			wantArgs: []any{"%game%"},
		},
		{
			name:     "nin on a selected dimension filters on the dimension expression",
			dims:     []Dimension{{Name: "category"}},
			where:    &Expression{Condition: &Condition{Operator: OperatorNin, Expressions: []*Expression{{Name: "category"}, {Value: []any{"Games"}}}}},
			wantSQL:  `((` + lookupSQL + `) NOT IN (?) OR (` + lookupSQL + `) IS NULL)`,
			wantArgs: []any{"Games"},
		},
		{
			name:     "in with default expression also checks the default",
			where:    &Expression{Condition: &Condition{Operator: OperatorIn, Expressions: []*Expression{{Name: "category_or_unknown"}, {Value: []any{"Games"}}}}},
			wantSQL:  `("app_id" IN (SELECT "app_id" FROM "app_dict" WHERE ((category) IN (?))) OR ((('Unknown') IN (?)) AND "app_id" NOT IN (SELECT "app_id" FROM "app_dict")))`,
			wantArgs: []any{"Games", "Games"},
		},
		{
			name:     "nin with default expression filters on the dimension expression",
			where:    &Expression{Condition: &Condition{Operator: OperatorNin, Expressions: []*Expression{{Name: "category_or_unknown"}, {Value: []any{"Games"}}}}},
			wantSQL:  `((` + lookupWithDefaultSQL + `) NOT IN (?) OR (` + lookupWithDefaultSQL + `) IS NULL)`,
			wantArgs: []any{"Games"},
		},
		{
			name:     "eq null with default expression filters on the dimension expression",
			where:    &Expression{Condition: &Condition{Operator: OperatorEq, Expressions: []*Expression{{Name: "category_or_unknown"}, {Value: nil}}}},
			wantSQL:  `((` + lookupWithDefaultSQL + `) IS NULL)`,
			wantArgs: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qry := &Query{
				MetricsView: "test",
				Dimensions:  tt.dims,
				Measures:    []Measure{{Name: "count"}},
				Where:       tt.where,
			}

			ast, err := NewAST(mv, sec, qry, clickhouse.DialectClickhouse)
			require.NoError(t, err)

			sql, args, err := ast.SQLForExpression(tt.where, nil, false, false)
			require.NoError(t, err)
			require.Equal(t, tt.wantSQL, sql)
			require.Equal(t, tt.wantArgs, args)
		})
	}
}

// A flattened IN or NIN with no values arrives as the left hand side alone.
// It is compiled like an empty list: IN matches nothing and NIN matches everything.
func TestInConditionWithoutValues(t *testing.T) {
	mv := &runtimev1.MetricsViewSpec{
		Table: "test_table",
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
			{Name: "city", Column: "city"},
			{Name: "tags", Column: "tags", Unnest: true},
		},
		Measures: []*runtimev1.MetricsViewSpec_Measure{
			{Name: "count", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
		},
	}
	sec := skipMetricsViewSecurity{}

	tests := []struct {
		name     string
		dialect  drivers.Dialect
		where    *Expression
		wantSQL  string
		wantArgs []any
	}{
		{
			name:    "in without values",
			dialect: duckdb.DialectDuckDB,
			where: &Expression{Condition: &Condition{
				Operator:    OperatorIn,
				Expressions: []*Expression{{Name: "city"}},
			}},
			wantSQL: `FALSE`,
		},
		{
			name:    "nin without values",
			dialect: duckdb.DialectDuckDB,
			where: &Expression{Condition: &Condition{
				Operator:    OperatorNin,
				Expressions: []*Expression{{Name: "city"}},
			}},
			wantSQL: `TRUE`,
		},
		{
			name:    "in without values on unnest dim",
			dialect: duckdb.DialectDuckDB,
			where: &Expression{Condition: &Condition{
				Operator:    OperatorIn,
				Expressions: []*Expression{{Name: "tags"}},
			}},
			wantSQL: `FALSE`,
		},
		{
			name:    "nin without values on unnest dim",
			dialect: clickhouse.DialectClickhouse,
			where: &Expression{Condition: &Condition{
				Operator:    OperatorNin,
				Expressions: []*Expression{{Name: "tags"}},
			}},
			wantSQL: `TRUE`,
		},
		{
			name:    "in without values nested in and",
			dialect: duckdb.DialectDuckDB,
			where: &Expression{Condition: &Condition{
				Operator: OperatorAnd,
				Expressions: []*Expression{
					{Condition: &Condition{
						Operator:    OperatorIn,
						Expressions: []*Expression{{Name: "city"}},
					}},
					{Condition: &Condition{
						Operator:    OperatorEq,
						Expressions: []*Expression{{Name: "city"}, {Value: "NYC"}},
					}},
				},
			}},
			wantSQL:  `(FALSE AND (("city") = ?))`,
			wantArgs: []any{"NYC"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qry := &Query{
				MetricsView: "test",
				Measures:    []Measure{{Name: "count"}},
				Where:       tt.where,
			}

			ast, err := NewAST(mv, sec, qry, tt.dialect)
			require.NoError(t, err)

			sql, args, err := ast.SQLForExpression(tt.where, nil, false, false)
			require.NoError(t, err)
			require.Equal(t, tt.wantSQL, sql)
			require.Equal(t, tt.wantArgs, args)
		})
	}
}

func TestExpressionErrors(t *testing.T) {
	mv := &runtimev1.MetricsViewSpec{
		Table: "test_table",
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
			{Name: "city", Column: "city"},
		},
		Measures: []*runtimev1.MetricsViewSpec_Measure{
			{Name: "count", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
		},
	}
	sec := skipMetricsViewSecurity{}

	tests := []struct {
		name    string
		where   *Expression
		wantErr string
	}{
		{
			name: "eq with a list value",
			where: &Expression{Condition: &Condition{
				Operator:    OperatorEq,
				Expressions: []*Expression{{Name: "city"}, {Value: []any{"NYC", "SF"}}},
			}},
			wantErr: `"eq" takes a single value, got a list; use "in" for a list of values`,
		},
		{
			name: "neq with a list value",
			where: &Expression{Condition: &Condition{
				Operator:    OperatorNeq,
				Expressions: []*Expression{{Name: "city"}, {Value: []any{"NYC"}}},
			}},
			wantErr: `"neq" takes a single value, got a list; use "nin" for a list of values`,
		},
		{
			name: "list value as an or operand",
			where: &Expression{Condition: &Condition{
				Operator:    OperatorOr,
				Expressions: []*Expression{{Name: "city"}, {Value: []any{"NYC"}}},
			}},
			wantErr: `invalid operand for "or": expected a condition, got a list value`,
		},
		{
			name: "binary condition with one expression",
			where: &Expression{Condition: &Condition{
				Operator:    OperatorEq,
				Expressions: []*Expression{{Name: "city"}},
			}},
			wantErr: `"eq" condition has 1`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qry := &Query{
				MetricsView: "test",
				Measures:    []Measure{{Name: "count"}},
				Where:       tt.where,
			}

			_, err := NewAST(mv, sec, qry, duckdb.DialectDuckDB)
			require.ErrorContains(t, err, tt.wantErr)
		})
	}

	t.Run("dimension used as measure", func(t *testing.T) {
		_, err := NewAST(mv, sec, &Query{MetricsView: "test", Measures: []Measure{{Name: "city"}}}, duckdb.DialectDuckDB)
		require.ErrorContains(t, err, `measure "city" not found: "city" is a dimension`)
	})

	t.Run("measure used as dimension", func(t *testing.T) {
		_, err := NewAST(mv, sec, &Query{MetricsView: "test", Dimensions: []Dimension{{Name: "count"}}, Measures: []Measure{{Name: "count"}}}, duckdb.DialectDuckDB)
		require.ErrorContains(t, err, `dimension "count" not found: "count" is a measure`)
	})
}

// TestExpressionSQLBudget checks that the SQL for a filter grows linearly with the filter.
// Conditions such as "x NOT IN (...)" write their left operand twice ("(x NOT IN (...) OR x IS NULL)"),
// so a condition nested as that operand would double the SQL, and the database's work, at every level.
func TestExpressionSQLBudget(t *testing.T) {
	mv := &runtimev1.MetricsViewSpec{
		Table: "test_table",
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
			{Name: "city", Column: "city"},
			{Name: "category", Column: "app_id", LookupTable: "app_dict", LookupKeyColumn: "app_id", LookupValueColumn: "category", LookupDefaultExpression: "'Unknown'"},
		},
		Measures: []*runtimev1.MetricsViewSpec_Measure{{Name: "count", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE}},
	}
	sqlFor := func(dialect drivers.Dialect, where *Expression) (string, []any, error) {
		ast, err := NewAST(mv, skipMetricsViewSecurity{}, &Query{MetricsView: "test", Measures: []Measure{{Name: "count"}}, Where: where}, dialect)
		if err != nil {
			return "", nil, err
		}
		return ast.SQLForExpression(where, nil, false, false)
	}
	cond := func(op Operator, left *Expression, right any) *Expression {
		return &Expression{Condition: &Condition{Operator: op, Expressions: []*Expression{left, {Value: right}}}}
	}
	nest := func(op Operator, right any, depth int) *Expression {
		e := &Expression{Name: "city"}
		for range depth {
			e = cond(op, e, right)
		}
		return e
	}
	castChain := func(depth int) *Expression {
		e := &Expression{Name: "city"}
		for range depth {
			e = &Expression{Condition: &Condition{Operator: OperatorCast, Expressions: []*Expression{e, {Value: runtimev1.Type{Code: runtimev1.Type_CODE_TIMESTAMP}}}}}
		}
		return e
	}

	tests := []struct {
		name    string
		dialect drivers.Dialect
		op      Operator
		right   any
	}{
		{"not in", duckdb.DialectDuckDB, OperatorNin, []any{"a"}},
		{"in with null", duckdb.DialectDuckDB, OperatorIn, []any{"a", nil}},
		{"in", duckdb.DialectDuckDB, OperatorIn, []any{"a"}},
		{"not ilike", duckdb.DialectDuckDB, OperatorNilike, "a%"},
		{"not ilike as regex match", clickhouse.DialectClickhouse, OperatorNilike, "a%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A dimension, a value or a cast of one is a valid operand.
			_, _, err := sqlFor(tt.dialect, nest(tt.op, tt.right, 1))
			require.NoError(t, err)
			_, _, err = sqlFor(tt.dialect, cond(tt.op, &Expression{Value: "a"}, tt.right))
			require.NoError(t, err)

			// A condition is not, from the first level of nesting.
			// 18 levels of NOT IN used to pass the SQL budget with 9 MB of SQL that took DuckDB about a minute to run.
			for _, depth := range []int{2, 18} {
				_, _, err = sqlFor(tt.dialect, nest(tt.op, tt.right, depth))
				require.ErrorContains(t, err, "the left side of an IN or LIKE condition must be")
			}

			// A cast is written twice, but doesn't compound: the SQL grows linearly with the depth of the cast.
			sql10, _, err := sqlFor(tt.dialect, cond(tt.op, castChain(10), tt.right))
			require.NoError(t, err)
			sql20, _, err := sqlFor(tt.dialect, cond(tt.op, castChain(20), tt.right))
			require.NoError(t, err)
			require.Less(t, len(sql20), 3*len(sql10))
		})
	}

	t.Run("lookup with a default expression", func(t *testing.T) {
		// The lookup rewrite writes its right side twice when the dimension has a default expression,
		// but only for a value: a nested condition on the right goes through the plain dimension expression once.
		where := &Expression{Value: "x"}
		for range 40 {
			where = &Expression{Condition: &Condition{Operator: OperatorEq, Expressions: []*Expression{{Name: "category"}, where}}}
		}
		sql, _, err := sqlFor(clickhouse.DialectClickhouse, where)
		require.NoError(t, err)
		require.Less(t, len(sql), 40*200)
	})

	t.Run("string arguments count against the budget", func(t *testing.T) {
		// Twenty 1 MiB strings are only a few bytes of SQL, but 20 MiB of arguments.
		vals := make([]any, 20)
		for i := range vals {
			vals[i] = strings.Repeat("a", 1<<20)
		}
		_, _, err := sqlFor(duckdb.DialectDuckDB, &Expression{Condition: &Condition{Operator: OperatorAnd, Expressions: []*Expression{
			cond(OperatorIn, &Expression{Name: "city"}, vals),
			cond(OperatorEq, &Expression{Name: "city"}, "b"),
		}}})
		require.ErrorContains(t, err, "the filter expression is too large")
	})

	t.Run("large flat IN list", func(t *testing.T) {
		// A large flat IN list is linear in the request and stays supported.
		vals := make([]any, 200_000)
		for i := range vals {
			vals[i] = i
		}
		_, args, err := sqlFor(duckdb.DialectDuckDB, cond(OperatorIn, &Expression{Name: "city"}, vals))
		require.NoError(t, err)
		require.Len(t, args, len(vals))
	})
}

// TestNestedSubqueryBudget checks filters that nest subqueries.
// A subquery is built by its own AST, and one that selects a comparison measure renders its where clause twice (base and comparison selects),
// so nesting such subqueries in each other's where clause doubled the SQL at every level, outside the expression budget.
func TestNestedSubqueryBudget(t *testing.T) {
	mv := &runtimev1.MetricsViewSpec{
		Table:         "test_table",
		TimeDimension: "ts",
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
			{Name: "ts", Column: "ts"},
			{Name: "publisher", Column: "publisher"},
		},
		Measures: []*runtimev1.MetricsViewSpec_Measure{{Name: "revenue", Expression: "sum(revenue)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE}},
	}
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	query := func(where *Expression) *Query {
		return &Query{
			MetricsView:         "test",
			Dimensions:          []Dimension{{Name: "publisher"}},
			Measures:            []Measure{{Name: "revenue"}},
			TimeRange:           &TimeRange{Start: start, End: start.AddDate(0, 1, 0)},
			ComparisonTimeRange: &TimeRange{Start: start.AddDate(0, -1, 0), End: start},
			Where:               where,
		}
	}
	// nestWith wraps where in depth subqueries: publisher IN (SELECT publisher, <measures> ... WHERE <where>).
	nestWith := func(measures []Measure, where *Expression, depth int) *Expression {
		for range depth {
			where = &Expression{Condition: &Condition{Operator: OperatorIn, Expressions: []*Expression{
				{Name: "publisher"},
				{Subquery: &Subquery{Dimension: Dimension{Name: "publisher"}, Measures: measures, Where: where}},
			}}}
		}
		return where
	}
	comparison := []Measure{{Name: "revenue"}, {Name: "revenue_prev", Compute: &MeasureCompute{ComparisonValue: &MeasureComputeComparisonValue{Measure: "revenue"}}}}
	nest := func(where *Expression, depth int) *Expression { return nestWith(comparison, where, depth) }
	leaf := &Expression{Condition: &Condition{Operator: OperatorEq, Expressions: []*Expression{{Name: "publisher"}, {Value: "x"}}}}

	// Up to maxSubqueryDepth levels of subqueries work.
	ast, err := NewAST(mv, skipMetricsViewSecurity{}, query(nest(leaf, maxSubqueryDepth)), duckdb.DialectDuckDB)
	require.NoError(t, err)
	_, _, err = ast.SQL()
	require.NoError(t, err)

	// Deeper nesting is rejected before its SQL is built; at 20 levels it would be about 600 MB.
	began := time.Now()
	_, err = NewAST(mv, skipMetricsViewSecurity{}, query(nest(leaf, 20)), duckdb.DialectDuckDB)
	require.ErrorContains(t, err, "subqueries nested more than")
	require.Less(t, time.Since(began), time.Second)

	// The budget is shared with subqueries, and counts what they write after the last check:
	// three IN lists of 400,000 values, the outer two each followed by a subquery holding the next, are within it on their own, but not together.
	vals := make([]any, 400_000)
	for i := range vals {
		vals[i] = i
	}
	in := func(inner *Expression) *Expression {
		list := &Expression{Condition: &Condition{Operator: OperatorIn, Expressions: []*Expression{{Name: "publisher"}, {Value: vals}}}}
		if inner == nil {
			return list
		}
		return &Expression{Condition: &Condition{Operator: OperatorAnd, Expressions: []*Expression{list, inner}}}
	}
	where := in(nil)
	_, err = NewAST(mv, skipMetricsViewSecurity{}, query(where), duckdb.DialectDuckDB)
	require.NoError(t, err)
	for range 2 {
		where = in(nestWith([]Measure{{Name: "revenue"}}, where, 1))
	}
	_, err = NewAST(mv, skipMetricsViewSecurity{}, query(where), duckdb.DialectDuckDB)
	require.ErrorContains(t, err, "the filter expression is too large")
}

func TestFilterScopeDoesNotChangeSecurityFilters(t *testing.T) {
	mv := &runtimev1.MetricsViewSpec{
		Table: "facts",
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
			{Name: "advertiser", Column: "advertiser"},
			{Name: "activity", Column: "activity", Unnest: true, FilterScope: "row_type = 'conversion'"},
		},
		Measures: []*runtimev1.MetricsViewSpec_Measure{{Name: "count", Expression: "count(*)"}},
	}
	leaf := &Expression{Condition: &Condition{Operator: OperatorIn, Expressions: []*Expression{{Name: "activity"}, {Value: []any{"one"}}}}}
	subquery := &Expression{Condition: &Condition{Operator: OperatorIn, Expressions: []*Expression{
		{Name: "advertiser"}, {Subquery: &Subquery{Dimension: Dimension{Name: "advertiser"}, Where: leaf}},
	}}}
	for _, where := range []*Expression{leaf, subquery} {
		ast, err := NewAST(mv, skipMetricsViewSecurity{}, &Query{Measures: []Measure{{Name: "count"}}}, duckdb.DialectDuckDB)
		require.NoError(t, err)
		sql, args, err := ast.SQLForExpression(where, nil, false, false)
		require.NoError(t, err)
		require.NotContains(t, sql, "CASE WHEN")
		require.Equal(t, []any{"one"}, args)
		sql, _, err = ast.SQLForExpression(where, nil, false, true)
		require.NoError(t, err)
		require.Contains(t, sql, "CASE WHEN COALESCE((row_type = 'conversion'), FALSE)")
	}
}
