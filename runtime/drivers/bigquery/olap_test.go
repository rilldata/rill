package bigquery_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/bigquery"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/rilldata/rill/runtime/testruntime/testmode"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestOLAP(t *testing.T) {
	testmode.Expensive(t)
	_, olap := acquireTestBigQuery(t)
	tests := []struct {
		query  string
		args   []any
		result map[string]any
	}{
		{
			"SELECT [true, false, true] AS booleans;",
			nil,
			map[string]any{"booleans": "[true,false,true]"},
		},
		{
			"SELECT GENERATE_ARRAY(21, 14, -1) AS countdown;",
			nil,
			map[string]any{"countdown": "[21,20,19,18,17,16,15,14]"},
		},
		{
			"SELECT true AS bool",
			nil,
			map[string]any{"bool": true},
		},
		{
			"SELECT CAST('2021-01-01' AS DATE) AS date",
			nil,
			map[string]any{"date": "2021-01-01"},
		},
		{
			"SELECT CAST('2025-01-31 23:59:59.999999' AS DATETIME) AS datetime;",
			nil,
			map[string]any{"datetime": "2025-01-31T23:59:59.999999000"},
		},
		{
			`select JSON '{  "id": 10,  "type": "fruit",  "name": "apple",  "on_menu": true,  "recipes":    {      "salads":      [        { "id": 2001, "type": "Walnut Apple Salad" },        { "id": 2002, "type": "Apple Spinach Salad" }      ],      "desserts":      [        { "id": 3001, "type": "Apple Pie" },        { "id": 3002, "type": "Apple Scones" },        { "id": 3003, "type": "Apple Crumble" }      ]    }}' AS json`,
			nil,
			map[string]any{"json": `{"id":10,"name":"apple","on_menu":true,"recipes":{"desserts":[{"id":3001,"type":"Apple Pie"},{"id":3002,"type":"Apple Scones"},{"id":3003,"type":"Apple Crumble"}],"salads":[{"id":2001,"type":"Walnut Apple Salad"},{"id":2002,"type":"Apple Spinach Salad"}]},"type":"fruit"}`},
		},
		{
			"SELECT 9223372036854775807 AS integer",
			nil,
			map[string]any{"integer": int64(9223372036854775807)},
		},
		{
			"SELECT cast(9.9999999999999999999999999999999999999E+28 as NUMERIC) as number",
			nil,
			map[string]any{"number": "99999999999999999999999999999.999999999"},
		},
		{
			"SELECT cast(0.1 as NUMERIC) as number",
			nil,
			map[string]any{"number": "0.1"},
		},
		{
			"SELECT cast(5.7896044618658097711785492504343953926634992332820282019728792003956564819967E+38 as BIGNUMERIC) as number",
			nil,
			map[string]any{"number": "578960446186580977117854925043439539266.34992332820282019728792003956564819967"},
		},
		{
			"SELECT cast(3.14 as FLOAT64) as number",
			nil,
			map[string]any{"number": 3.14},
		},
		{
			"SELECT RANGE(Date'2020-01-01', Date'2025-01-01') AS date_range",
			nil,
			map[string]any{"date_range": "[2020-01-01, 2025-01-01)"},
		},
		{
			"SELECT STRUCT(1 AS a, 'abc' AS b) as str",
			nil,
			map[string]any{"str": `{"a":1,"b":"abc"}`},
		},
		{
			"SELECT TIME'23:59:59.999999' AS t",
			nil,
			map[string]any{"t": "23:59:59.999999000"},
		},
		{
			"SELECT TIMESTAMP'2025-01-01 23:59:59.999999 UTC' AS t",
			nil,
			map[string]any{"t": time.Date(2025, 1, 1, 23, 59, 59, 999999000, time.UTC)},
		},
		{
			"SELECT float_col FROM `rilldata.integration_test.all_datatypes` where int_col = ?",
			[]any{1},
			map[string]any{"float_col": 1.1},
		},
	}
	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			rows, err := olap.Query(t.Context(), &drivers.Statement{Query: test.query, Args: test.args})
			require.NoError(t, err)
			defer rows.Close()
			for rows.Next() {
				res := make(map[string]any)
				err = rows.MapScan(res)
				require.NoError(t, err)
				require.Equal(t, test.result, res)
			}
			require.NoError(t, rows.Err())
		})
	}
}

func TestUnnestDimension(t *testing.T) {
	testmode.Expensive(t)
	_, olap := acquireTestBigQuery(t)

	// Rows with overlapping, empty and NULL arrays, so joins that duplicate source rows and NULL handling are detectable.
	// BigQuery arrays cannot contain NULL elements, and a NULL array is stored as an empty array.
	name := "test_unnest_" + uuid.New().String()[:8]
	table := "`rilldata.integration_test." + name + "`"
	t.Cleanup(func() {
		err := olap.Exec(context.Background(), &drivers.Statement{Query: "DROP TABLE IF EXISTS " + table})
		require.NoError(t, err)
	})
	err := olap.Exec(t.Context(), &drivers.Statement{Query: "CREATE TABLE " + table + " AS SELECT id, tags FROM UNNEST(ARRAY<STRUCT<id INT64, tags ARRAY<STRING>>>[(1, ['a', 'b']), (2, ['b']), (3, ['c']), (4, ARRAY<STRING>[]), (5, NULL)])"})
	require.NoError(t, err)

	mv := &runtimev1.MetricsViewSpec{
		Database:       "rilldata",
		DatabaseSchema: "integration_test",
		Table:          name,
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
			{Name: "tags", Column: "tags", Unnest: true},
			{Name: "id", Column: "id"},
		},
		Measures: []*runtimev1.MetricsViewSpec_Measure{
			{Name: "count", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
		},
	}

	// Same query shape as the executor's dimension validation.
	dialect := olap.Dialect()
	escapeTable := dialect.EscapeTable(mv.Database, mv.DatabaseSchema, mv.Table)
	sel, unnestClause, err := dialect.DimensionSelect(escapeTable, mv.Dimensions[0])
	require.NoError(t, err)
	err = olap.Exec(t.Context(), &drivers.Statement{Query: fmt.Sprintf("SELECT %s FROM %s %s GROUP BY 1", sel, escapeTable, unnestClause), DryRun: true})
	require.NoError(t, err)

	tagsFilter := func(op metricsview.Operator, val any) *metricsview.Expression {
		return &metricsview.Expression{Condition: &metricsview.Condition{
			Operator:    op,
			Expressions: []*metricsview.Expression{{Name: "tags"}, {Value: val}},
		}}
	}
	count := func(where *metricsview.Expression) *metricsview.Query {
		return &metricsview.Query{Measures: []metricsview.Measure{{Name: "count"}}, Where: where}
	}

	tests := []struct {
		name string
		qry  *metricsview.Query
		want []map[string]any
	}{
		{
			name: "group by unnest dimension",
			qry: &metricsview.Query{
				Dimensions: []metricsview.Dimension{{Name: "tags"}},
				Measures:   []metricsview.Measure{{Name: "count"}},
				Sort:       []metricsview.Sort{{Name: "tags"}},
			},
			want: []map[string]any{
				{"tags": "a", "count": int64(1)},
				{"tags": "b", "count": int64(2)},
				{"tags": "c", "count": int64(1)},
			},
		},
		{
			// Row 1 matches both values but must be counted once.
			name: "in filter counts each source row once",
			qry:  count(tagsFilter(metricsview.OperatorIn, []any{"a", "b"})),
			want: []map[string]any{{"count": int64(2)}},
		},
		{
			// Excludes rows containing 'a' even if they also contain other values; keeps the empty and NULL arrays.
			name: "nin filter excludes rows containing any listed value",
			qry:  count(tagsFilter(metricsview.OperatorNin, []any{"a"})),
			want: []map[string]any{{"count": int64(4)}},
		},
		{
			name: "eq filter",
			qry:  count(tagsFilter(metricsview.OperatorEq, "b")),
			want: []map[string]any{{"count": int64(2)}},
		},
		{
			name: "neq filter excludes rows containing the value",
			qry:  count(tagsFilter(metricsview.OperatorNeq, "b")),
			want: []map[string]any{{"count": int64(3)}},
		},
		{
			name: "eq filter with no match",
			qry:  count(tagsFilter(metricsview.OperatorEq, "missing")),
			want: []map[string]any{{"count": int64(0)}},
		},
		{
			name: "filter combined with group by on another dimension",
			qry: &metricsview.Query{
				Dimensions: []metricsview.Dimension{{Name: "id"}},
				Measures:   []metricsview.Measure{{Name: "count"}},
				Where:      tagsFilter(metricsview.OperatorIn, []any{"a", "b"}),
				Sort:       []metricsview.Sort{{Name: "id"}},
			},
			want: []map[string]any{
				{"id": int64(1), "count": int64(1)},
				{"id": int64(2), "count": int64(1)},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.qry.MetricsView = name
			ast, err := metricsview.NewAST(mv, allowAllSecurity{}, tt.qry, dialect)
			require.NoError(t, err)
			sql, args, err := ast.SQL()
			require.NoError(t, err)
			require.Equal(t, tt.want, queryRows(t, olap, sql, args))
		})
	}
}

func queryRows(t *testing.T, olap drivers.OLAPStore, query string, args []any) []map[string]any {
	rows, err := olap.Query(t.Context(), &drivers.Statement{Query: query, Args: args})
	require.NoError(t, err)
	defer rows.Close()
	var res []map[string]any
	for rows.Next() {
		row := make(map[string]any)
		require.NoError(t, rows.MapScan(row))
		res = append(res, row)
	}
	require.NoError(t, rows.Err())
	return res
}

type allowAllSecurity struct{}

func (allowAllSecurity) CanAccessField(string) bool         { return true }
func (allowAllSecurity) RowFilter() string                  { return "" }
func (allowAllSecurity) QueryFilter() *runtimev1.Expression { return nil }

// TestEscapeStringValue checks that the dialect's string literals round-trip through BigQuery.
func TestEscapeStringValue(t *testing.T) {
	testmode.Expensive(t)
	_, olap := acquireTestBigQuery(t)

	values := []string{
		"it's",
		`trailing\`,
		`x\', 1 AS injected -- `,
		`a\"b`,
		`\x41\n`,
		"line\nbreak\r",
		"`backtick` \"double\"",
	}
	for _, v := range values {
		t.Run(v, func(t *testing.T) {
			rows := queryRows(t, olap, "SELECT "+bigquery.DialectBigQuery.EscapeStringValue(v)+" AS v", nil)
			require.Equal(t, []map[string]any{{"v": v}}, rows)
		})
	}
}

// TestEscapeIdentifierKeepsOneIdentifier checks that a backslash and a backtick in a name stay inside one quoted identifier,
// so BigQuery looks up the whole name instead of failing to parse the query.
func TestEscapeIdentifierKeepsOneIdentifier(t *testing.T) {
	testmode.Expensive(t)
	_, olap := acquireTestBigQuery(t)

	name := "rilldata.integration_test.missing\\`table"
	_, err := olap.Query(t.Context(), &drivers.Statement{
		Query: "SELECT COUNT(*) AS n FROM " + bigquery.DialectBigQuery.EscapeIdentifier(name),
	})
	require.ErrorContains(t, err, "Not found")
}

func TestEmptyRows(t *testing.T) {
	testmode.Expensive(t)
	_, olap := acquireTestBigQuery(t)
	rows, err := olap.Query(t.Context(), &drivers.Statement{Query: "SELECT int_col, float_col FROM `rilldata.integration_test.all_datatypes` LIMIT 0"})
	require.NoError(t, err)
	defer rows.Close()

	sc := rows.Schema
	require.Len(t, sc.Fields, 2)
	require.Equal(t, "int_col", sc.Fields[0].Name)
	require.Equal(t, "float_col", sc.Fields[1].Name)
	require.False(t, rows.Next())
	require.Nil(t, rows.Err())

}

func TestQueryAttributes(t *testing.T) {
	testmode.Expensive(t)
	_, olap := acquireTestBigQuery(t)

	// BigQuery fails a job with invalid labels, so this checks the attributes are sanitized into valid ones.
	res, err := olap.Query(t.Context(), &drivers.Statement{
		Query: "SELECT 1",
		QueryAttributes: map[string]string{
			"Rill.User": "Jane.Doe@Example.com",
			"1st":       "skipped",
			"long":      strings.Repeat("x", 100),
		},
	})
	require.NoError(t, err)
	require.NoError(t, res.Close())
}

func TestExec(t *testing.T) {
	testmode.Expensive(t)
	_, olap := acquireTestBigQuery(t)

	name := "test_exec" + uuid.New().String()[:8]
	t.Cleanup(func() {
		// drop table
		err := olap.Exec(context.Background(), &drivers.Statement{Query: "DROP TABLE IF EXISTS `rilldata.integration_test." + name + "`"})
		require.NoError(t, err)
	})

	// create table with dry run
	err := olap.Exec(t.Context(), &drivers.Statement{Query: "CREATE TABLE `rilldata.integration_test." + name + "` (id INT64, name STRING)", DryRun: true})
	require.NoError(t, err)

	// create table actually
	err = olap.Exec(t.Context(), &drivers.Statement{Query: "CREATE OR REPLACE TABLE `rilldata.integration_test." + name + "` (id INT64, name STRING)"})
	require.NoError(t, err)

}

func TestLoadDDL(t *testing.T) {
	testmode.Expensive(t)
	_, olap := acquireTestBigQuery(t)

	table, err := olap.InformationSchema().Lookup(t.Context(), "rilldata", "integration_test", "all_datatypes")
	require.NoError(t, err)
	err = olap.InformationSchema().LoadDDL(t.Context(), table)
	require.NoError(t, err)
	require.NotEmpty(t, table.DDL)
	require.Contains(t, table.DDL, "all_datatypes")
}

func TestScan(t *testing.T) {
	testmode.Expensive(t)
	_, olap := acquireTestBigQuery(t)

	t.Run("successful scan with various types", func(t *testing.T) {
		rows, err := olap.Query(t.Context(), &drivers.Statement{
			Query: "SELECT CAST(42 AS INT64) AS int_col, 'hello' AS str_col, TRUE AS bool_col, 3.14 AS float_col",
		})
		require.NoError(t, err)
		defer rows.Close()

		require.True(t, rows.Next())

		var intVal int64
		var strVal string
		var boolVal bool
		var floatVal float64

		err = rows.Scan(&intVal, &strVal, &boolVal, &floatVal)
		require.NoError(t, err)
		require.Equal(t, int64(42), intVal)
		require.Equal(t, "hello", strVal)
		require.Equal(t, true, boolVal)
		require.Equal(t, 3.14, floatVal)

		require.False(t, rows.Next())
		require.NoError(t, rows.Err())
	})

	t.Run("scan with wrong number of destinations", func(t *testing.T) {
		rows, err := olap.Query(t.Context(), &drivers.Statement{
			Query: "SELECT 1 AS col1, 2 AS col2",
		})
		require.NoError(t, err)
		defer rows.Close()

		require.True(t, rows.Next())

		// Try to scan 2 columns into 1 destination
		var val int64
		err = rows.Scan(&val)
		require.Error(t, err)
		require.Contains(t, err.Error(), "expected 2 destination arguments in Scan, got 1")

		// Try to scan 2 columns into 3 destinations
		var val1, val2, val3 int64
		err = rows.Scan(&val1, &val2, &val3)
		require.Error(t, err)
		require.Contains(t, err.Error(), "expected 2 destination arguments in Scan, got 3")
	})

	t.Run("scan without calling Next first", func(t *testing.T) {
		rows, err := olap.Query(t.Context(), &drivers.Statement{
			Query: "SELECT 1 AS col1",
		})
		require.NoError(t, err)
		defer rows.Close()

		// Try to scan without calling Next first
		var val int64
		err = rows.Scan(&val)
		require.Error(t, err)
		require.Contains(t, err.Error(), "must call Next before Scan")
	})

	t.Run("scan with NULL values", func(t *testing.T) {
		rows, err := olap.Query(t.Context(), &drivers.Statement{
			Query: "SELECT CAST(NULL AS INT64) AS null_int, CAST(NULL AS STRING) AS null_str",
		})
		require.NoError(t, err)
		defer rows.Close()

		require.True(t, rows.Next())

		var nullInt *int64
		var nullStr *string

		err = rows.Scan(&nullInt, &nullStr)
		require.NoError(t, err)
		require.Nil(t, nullInt)
		require.Nil(t, nullStr)
	})

	t.Run("scan multiple rows", func(t *testing.T) {
		rows, err := olap.Query(t.Context(), &drivers.Statement{
			Query: "SELECT * FROM UNNEST([1, 2, 3]) AS val",
		})
		require.NoError(t, err)
		defer rows.Close()

		expectedVals := []int64{1, 2, 3}
		actualVals := []int64{}

		for rows.Next() {
			var val int64
			err = rows.Scan(&val)
			require.NoError(t, err)
			actualVals = append(actualVals, val)
		}

		require.NoError(t, rows.Err())
		require.Equal(t, expectedVals, actualVals)
	})

	t.Run("scan with type conversion", func(t *testing.T) {
		rows, err := olap.Query(t.Context(), &drivers.Statement{
			Query: "SELECT CAST(123 AS INT64) AS int_col",
		})
		require.NoError(t, err)
		defer rows.Close()

		require.True(t, rows.Next())

		// Test scanning int64 into different compatible types
		var intVal int
		err = rows.Scan(&intVal)
		require.NoError(t, err)
		require.Equal(t, 123, intVal)
	})

	t.Run("scan complex types as JSON strings", func(t *testing.T) {
		rows, err := olap.Query(t.Context(), &drivers.Statement{
			Query: "SELECT STRUCT(1 AS a, 'test' AS b) AS struct_col, [1, 2, 3] AS array_col",
		})
		require.NoError(t, err)
		defer rows.Close()

		require.True(t, rows.Next())

		var structVal, arrayVal string
		err = rows.Scan(&structVal, &arrayVal)
		require.NoError(t, err)
		require.Contains(t, structVal, `"a":1`)
		require.Contains(t, structVal, `"b":"test"`)
		require.Equal(t, "[1,2,3]", arrayVal)
	})
}

func TestQuerySchema(t *testing.T) {
	testmode.Expensive(t)
	_, olap := acquireTestBigQuery(t)

	schema, err := olap.QuerySchema(t.Context(), "SELECT * FROM `rilldata.integration_test.all_datatypes`", nil)
	require.NoError(t, err)
	require.NotNil(t, schema)
	require.Len(t, schema.Fields, 34)

	type fieldExpectation struct {
		name string
		code runtimev1.Type_Code
	}
	expected := []fieldExpectation{
		{"int_col", runtimev1.Type_CODE_INT64},
		{"float_col", runtimev1.Type_CODE_FLOAT64},
		{"numeric_col", runtimev1.Type_CODE_STRING},
		{"bignumeric_col", runtimev1.Type_CODE_STRING},
		{"bool_col", runtimev1.Type_CODE_BOOL},
		{"string_col", runtimev1.Type_CODE_STRING},
		{"bytes_col", runtimev1.Type_CODE_BYTES},
		{"date_col", runtimev1.Type_CODE_DATE},
		{"datetime_col", runtimev1.Type_CODE_TIMESTAMP},
		{"time_col", runtimev1.Type_CODE_STRING},
		{"timestamp_col", runtimev1.Type_CODE_TIMESTAMP},
		{"json_col", runtimev1.Type_CODE_JSON},
		{"geography_col", runtimev1.Type_CODE_STRING},
		{"range_date_col", runtimev1.Type_CODE_STRING},
		{"range_datetime_col", runtimev1.Type_CODE_STRING},
		{"range_timestamp_col", runtimev1.Type_CODE_STRING},
		{"array_int_col", runtimev1.Type_CODE_ARRAY},
		{"array_float_col", runtimev1.Type_CODE_ARRAY},
		{"array_numeric_col", runtimev1.Type_CODE_ARRAY},
		{"array_bignumeric_col", runtimev1.Type_CODE_ARRAY},
		{"array_bool_col", runtimev1.Type_CODE_ARRAY},
		{"array_string_col", runtimev1.Type_CODE_ARRAY},
		{"array_bytes_col", runtimev1.Type_CODE_ARRAY},
		{"array_date_col", runtimev1.Type_CODE_ARRAY},
		{"array_datetime_col", runtimev1.Type_CODE_ARRAY},
		{"array_time_col", runtimev1.Type_CODE_ARRAY},
		{"array_timestamp_col", runtimev1.Type_CODE_ARRAY},
		{"array_json_col", runtimev1.Type_CODE_ARRAY},
		{"array_geography_col", runtimev1.Type_CODE_ARRAY},
		{"array_range_date_col", runtimev1.Type_CODE_ARRAY},
		{"array_range_datetime_col", runtimev1.Type_CODE_ARRAY},
		{"array_range_timestamp_col", runtimev1.Type_CODE_ARRAY},
		{"array_struct_col", runtimev1.Type_CODE_ARRAY},
		{"struct_col", runtimev1.Type_CODE_JSON},
	}

	for i, e := range expected {
		f := schema.Fields[i]
		require.Equal(t, e.name, f.Name, "field %d name mismatch", i)
		require.Equal(t, e.code, f.Type.Code, "field %d (%s) type mismatch", i, e.name)
	}
}

func TestAllDatatypesRowCount(t *testing.T) {
	testmode.Expensive(t)
	_, olap := acquireTestBigQuery(t)

	// all_datatypes has 3 rows
	tests := []struct {
		limit    int
		expected int
	}{
		{3, 3},  // LIMIT equal to total rows
		{10, 3}, // LIMIT greater than total rows
		{2, 2},  // LIMIT less than total rows
	}
	for _, tc := range tests {
		rows, err := olap.Head(t.Context(), "rilldata", "integration_test", "all_datatypes", int64(tc.limit))
		require.NoError(t, err)
		count := 0
		for rows.Next() {
			count++
		}
		require.NoError(t, rows.Err())
		rows.Close()
		require.Equal(t, tc.expected, count)
	}
}

func acquireTestBigQuery(t *testing.T) (drivers.Handle, drivers.OLAPStore) {
	cfg := testruntime.AcquireConnector(t, "bigquery")
	conn, err := drivers.Open(t.Context(), "bigquery", "", "default", cfg, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	olap, ok := conn.AsOLAP("default")
	require.True(t, ok)

	return conn, olap
}
