package ossie

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

var update = flag.Bool("update", false, "update the golden files of exports")

// TestExportMetricsViews checks the mapping and both versions against golden files.
// The specs are written by hand to reach the cases that are hard to set up through a project:
// names that collide with columns, measures that depend on hidden fields, derived measures over derived measures,
// metrics views of two engines, and foreign extensions from a source document.
// Exports of specs that a runtime validated are checked in runtime/server.
func TestExportMetricsViews(t *testing.T) {
	views := exportTestViews()
	for _, version := range []string{SpecVersion, Version011} {
		t.Run(version, func(t *testing.T) {
			data, issues, err := ExportMetricsViews(views, ExportOptions{ModelName: "sales", WriteOptions: WriteOptions{Version: version}})
			require.NoError(t, err)

			suffix := ""
			if version == Version011 {
				suffix = ".v011"
			}
			requireGolden(t, "testdata/write/sales"+suffix+".yaml", string(data))
			requireGolden(t, "testdata/write/sales"+suffix+".issues.txt", formatIssues(issues))

			// Every element of the input is accounted for, and the document is valid for its version.
			for _, is := range issues {
				require.NotEqual(t, CodeSchemaViolation, is.Code, is.Message)
			}

			// JSON encodes the same document.
			js, _, err := ExportMetricsViews(views, ExportOptions{ModelName: "sales", WriteOptions: WriteOptions{Version: version, Format: FormatJSON}})
			require.NoError(t, err)
			var fromYAML, fromJSON any
			require.NoError(t, yaml.Unmarshal(data, &fromYAML))
			require.NoError(t, json.Unmarshal(js, &fromJSON))
			require.Equal(t, normalizeJSON(t, fromYAML), normalizeJSON(t, fromJSON))
		})
	}
}

// TestExportRoundTrip checks that Parse reads exports back: a 0.3.0.dev0 export unchanged, and a 0.1.1 export without errors.
func TestExportRoundTrip(t *testing.T) {
	m, _ := ModelFromMetricsViews("sales", exportTestViews())

	data, _, err := Write(m, WriteOptions{})
	require.NoError(t, err)
	doc := Parse(data, nil)
	for _, is := range doc.Issues {
		// The source document's DBT extension makes Parse detect the dbt converter, which is only reported.
		require.Equal(t, SeverityInfo, is.Severity, is.Message)
	}
	require.Equal(t, normalizeJSON(t, m), normalizeJSON(t, doc.Model))

	data, _, err = Write(m, WriteOptions{Version: Version011})
	require.NoError(t, err)
	doc = Parse(data, nil)
	require.NotNil(t, doc.Model)
	for _, is := range doc.Issues {
		require.NotEqual(t, SeverityError, is.Severity, is.Message)
	}
}

func TestExportStrict(t *testing.T) {
	views := exportTestViews()
	_, lenient, err := ExportMetricsViews(views, ExportOptions{ModelName: "sales"})
	require.NoError(t, err)
	_, strict, err := ExportMetricsViews(views, ExportOptions{ModelName: "sales", Strict: true})
	require.NoError(t, err)

	require.Len(t, strict, len(lenient))
	var warnings int
	for i := range lenient {
		if lenient[i].Severity == SeverityWarning {
			warnings++
			require.Equal(t, SeverityError, strict[i].Severity)
		} else {
			require.Equal(t, lenient[i].Severity, strict[i].Severity)
		}
	}
	require.Positive(t, warnings)
}

// TestExportNameConflicts checks that renamed metrics never take the name of another metric,
// both when derived measures move to the model and when 0.1.1 flattens dataset metrics.
func TestExportNameConflicts(t *testing.T) {
	simple := runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE
	derived := runtimev1.MetricsViewSpec_MEASURE_TYPE_DERIVED
	view := func(name string, measures ...*runtimev1.MetricsViewSpec_Measure) *MetricsViewExport {
		return &MetricsViewExport{
			Name:             name,
			Spec:             &runtimev1.MetricsViewSpec{Connector: "snowflake", Table: name, Measures: measures},
			Dialect:          DialectSnowflake,
			DefaultConnector: "duckdb",
			Columns:          []string{"amount"},
		}
	}
	views := []*MetricsViewExport{
		view("shipments",
			&runtimev1.MetricsViewSpec_Measure{Name: "Orders__Total", Expression: "SUM(amount)", Type: simple},
			&runtimev1.MetricsViewSpec_Measure{Name: "orders__rate", Expression: "Orders__Total * 2", Type: derived, ReferencedMeasures: []string{"Orders__Total"}},
		),
		view("orders",
			&runtimev1.MetricsViewSpec_Measure{Name: "total", Expression: "SUM(amount)", Type: simple},
			&runtimev1.MetricsViewSpec_Measure{Name: "n", Expression: "COUNT(*)", Type: simple},
			&runtimev1.MetricsViewSpec_Measure{Name: "rate", Expression: "total / n", Type: derived, ReferencedMeasures: []string{"total", "n"}},
		),
		view("returns",
			&runtimev1.MetricsViewSpec_Measure{Name: "n", Expression: "COUNT(*)", Type: simple},
			&runtimev1.MetricsViewSpec_Measure{Name: "rate", Expression: "n / 2", Type: derived, ReferencedMeasures: []string{"n"}},
			&runtimev1.MetricsViewSpec_Measure{Name: "TOTAL", Expression: "n * 2", Type: derived, ReferencedMeasures: []string{"n"}},
		),
	}

	m, issues := ModelFromMetricsViews("sales", views)
	for _, is := range issues {
		require.NotEqual(t, SeverityError, is.Severity, is.Message)
	}
	var names []string
	for _, mt := range m.Metrics {
		names = append(names, mt.Name)
	}
	require.Equal(t, []string{"orders__rate", "orders__rate_2", "returns__rate", "TOTAL"}, names)

	doc, issues := toV011(m)
	for _, is := range issues {
		require.NotEqual(t, SeverityError, is.Severity, is.Message)
	}
	names = nil
	for _, mt := range doc.SemanticModel[0].Metrics {
		names = append(names, mt.Name)
	}
	require.Equal(t, []string{"orders__rate", "orders__rate_2", "returns__rate", "TOTAL", "Orders__Total", "orders__total_2", "n", "returns__n"}, names)
}

func TestIsReference(t *testing.T) {
	cases := []struct {
		expr string
		refs []string
	}{
		{`SUM(amount)`, []string{"amount"}},
		{`sum("Gross Amount") / count(*)`, []string{`"Gross Amount"`}},
		{`SUM(t.amount) + other.x`, nil},
		{`COUNT(DISTINCT user_id) FILTER (WHERE status = 'paid')`, []string{"user_id", "status"}},
		{`SUM(CASE WHEN created_at > DATE '2024-01-01' THEN 1 END)`, []string{"created_at"}},
		{`CAST(amount AS DECIMAL)`, []string{"amount"}},
		{`uniqUpTo(100)(user_id) -- per user_id`, []string{"user_id"}},
		{`SUM(amount) /* amount */`, []string{"amount"}},
	}
	for _, c := range cases {
		toks, err := Tokenize(c.expr)
		require.NoError(t, err)
		var refs []string
		for i := range toks {
			if isReference(toks, i) {
				refs = append(refs, toks[i].Text)
			}
		}
		require.Equal(t, c.refs, refs, c.expr)
	}
}

// formatIssues writes issues one per line, for golden files.
func formatIssues(issues []Issue) string {
	var b strings.Builder
	for _, is := range issues {
		fmt.Fprintf(&b, "%s %s %s %s: %s\n", is.Severity, is.Code, is.Path, is.Action, is.Message)
	}
	return b.String()
}

func requireGolden(t *testing.T, path, got string) {
	t.Helper()
	if *update {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(got), 0o644))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "run the test with -update to create the golden file")
	require.Equal(t, string(want), got)
}

func normalizeJSON(t *testing.T, v any) any {
	data, err := json.Marshal(v)
	require.NoError(t, err)
	var res any
	require.NoError(t, json.Unmarshal(data, &res))
	return res
}

// exportTestViews returns a Snowflake metrics view that was imported from an Ossie document, and a DuckDB metrics view.
func exportTestViews() []*MetricsViewExport {
	timestamp := &runtimev1.Type{Code: runtimev1.Type_CODE_TIMESTAMP, RawType: "TIMESTAMP_NTZ"}
	str := &runtimev1.Type{Code: runtimev1.Type_CODE_STRING}
	decimal := &runtimev1.Type{Code: runtimev1.Type_CODE_DECIMAL}
	integer := &runtimev1.Type{Code: runtimev1.Type_CODE_INT64}
	simple := runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE
	derived := runtimev1.MetricsViewSpec_MEASURE_TYPE_DERIVED

	orders := &runtimev1.MetricsViewSpec{
		Connector:         "snowflake",
		Database:          "ANALYTICS",
		DatabaseSchema:    "PUBLIC",
		Table:             "ORDERS",
		DisplayName:       "Orders",
		Description:       "One row per order.",
		AiInstructions:    "Revenue excludes refunds.",
		TimeDimension:     "order_date",
		SmallestTimeGrain: runtimev1.TimeGrain_TIME_GRAIN_DAY,
		FirstDayOfWeek:    7,
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
			{Name: "order_date", DisplayName: "Order date", Column: "ORDER_DATE", Type: runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME, DataType: timestamp, SmallestTimeGrain: runtimev1.TimeGrain_TIME_GRAIN_SECOND},
			{Name: "ship_date", DisplayName: "Ship date", Column: "SHIP_DATE", Type: runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL, DataType: &runtimev1.Type{Code: runtimev1.Type_CODE_DATE}},
			{Name: "country", DisplayName: "Country", Column: "COUNTRY", Type: runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL, DataType: str, Tags: []string{"Geography"}},
			{Name: "region", DisplayName: "Region", Expression: "UPPER(REGION_CODE)", Type: runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL, DataType: str, Uri: "https://example.com/{{ value }}"},
			// A dimension named like a column it does not pass through: measures must read the column as source.AMOUNT.
			{Name: "amount", DisplayName: "Amount bucket", Expression: "FLOOR(AMOUNT / 100) * 100", Type: runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL, DataType: decimal},
			{Name: "tag", DisplayName: "Tag", Column: "TAGS", Unnest: true, Type: runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL, DataType: str},
		},
		Measures: []*runtimev1.MetricsViewSpec_Measure{
			// Reads column REVENUE, whose name the metric takes.
			{Name: "revenue", DisplayName: "Revenue", Expression: "SUM(REVENUE)", Type: simple, DataType: decimal, FormatPreset: "currency_usd"},
			{Name: "total_amount", DisplayName: "Total amount", Expression: "SUM(AMOUNT)", Type: simple, DataType: decimal},
			{Name: "orders", DisplayName: "Orders", Expression: "COUNT(DISTINCT ORDER_ID)", Type: simple, DataType: integer},
			{Name: "refunds", DisplayName: "Refunds", Expression: "SUM(CASE WHEN STATUS = 'refunded' THEN REVENUE END)", Type: simple, DataType: decimal, LowerIsBetter: true, Tags: []string{"Finance"}},
			{Name: "aov", DisplayName: "Average order value", Expression: "revenue / NULLIF(orders, 0)", Type: derived, ReferencedMeasures: []string{"revenue", "orders"}, DataType: decimal},
			{Name: "net_aov", DisplayName: "Net AOV", Expression: "aov - refunds / NULLIF(orders, 0)", Type: derived, ReferencedMeasures: []string{"aov", "refunds", "orders"}, DataType: decimal},
			{
				Name: "revenue_7d", DisplayName: "Revenue (7 days)", Expression: "SUM(revenue)", Type: derived, ReferencedMeasures: []string{"revenue"},
				RequiredDimensions: []*runtimev1.MetricsViewSpec_DimensionSelector{{Name: "order_date", TimeGrain: runtimev1.TimeGrain_TIME_GRAIN_DAY}},
				Window: &runtimev1.MetricsViewSpec_MeasureWindow{
					Partition:       true,
					OrderBy:         []*runtimev1.MetricsViewSpec_DimensionSelector{{Name: "order_date", TimeGrain: runtimev1.TimeGrain_TIME_GRAIN_DAY}},
					FrameExpression: "RANGE BETWEEN INTERVAL 6 DAY PRECEDING AND CURRENT ROW",
				},
			},
			{Name: "revenue_share_7d", DisplayName: "Share of 7-day revenue", Expression: "revenue / revenue_7d", Type: derived, ReferencedMeasures: []string{"revenue", "revenue_7d"}},
			// Computed per country whatever the query groups by, which Ossie cannot express.
			{Name: "country_revenue", DisplayName: "Country revenue", Expression: "revenue", Type: derived, ReferencedMeasures: []string{"revenue"}, PerDimensions: []*runtimev1.MetricsViewSpec_DimensionSelector{{Name: "country"}}},
			// References a measure that a security policy hides, so it is left out without naming it.
			{Name: "margin", DisplayName: "Margin", Expression: "revenue - cost", Type: derived, ReferencedMeasures: []string{"revenue", "cost"}},
		},
		SecurityRules:   []*runtimev1.SecurityRule{{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{Allow: true}}}},
		QueryAttributes: map[string]string{"tenant": "{{ .user.tenant }}"},
	}

	source := &Model{
		Version: SpecVersion,
		Name:    "sales",
		NonportableExtensions: []NonportableExtension{
			{VendorName: VendorSnowflake, Data: map[string]any{"warehouse": "REPORTING"}},
		},
		Datasets: []Dataset{{
			Name:   "orders",
			Source: "ANALYTICS.PUBLIC.ORDERS",
			Fields: []Field{{
				Name:                  "country",
				Expression:            Expression{SQL: "COUNTRY"},
				NonportableExtensions: []NonportableExtension{{VendorName: VendorDBT, Data: map[string]any{"meta": map[string]any{"owner": "finance"}}}},
			}},
			NonportableExtensions: []NonportableExtension{
				{VendorName: VendorRill, Data: map[string]any{"_v": 1, "display_name": "Orders"}},
				{VendorName: VendorSnowflake, Data: map[string]any{"synonyms": []any{"sales orders"}}},
			},
		}},
	}

	returns := &runtimev1.MetricsViewSpec{
		Connector:   "duckdb",
		Table:       "returns",
		DisplayName: "Returns",
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
			{Name: "reason", DisplayName: "Reason", Column: "reason", Type: runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL, DataType: str},
		},
		Measures: []*runtimev1.MetricsViewSpec_Measure{
			{Name: "returns", DisplayName: "Returns", Expression: "COUNT(*)", Type: simple, DataType: integer},
			{Name: "refund_total", DisplayName: "Refund total", Expression: "SUM(refund)", Type: simple, DataType: decimal},
			{Name: "aov", DisplayName: "Average refund", Expression: "refund_total / NULLIF(returns, 0)", Type: derived, ReferencedMeasures: []string{"refund_total", "returns"}, DataType: decimal},
		},
	}

	return []*MetricsViewExport{
		{
			Name:             "orders",
			Spec:             orders,
			Dialect:          DialectSnowflake,
			DefaultConnector: "duckdb",
			Columns:          []string{"ORDER_DATE", "SHIP_DATE", "COUNTRY", "REGION_CODE", "AMOUNT", "REVENUE", "ORDER_ID", "STATUS", "TAGS"},
			Source:           &ExportSource{Model: source, Dataset: "orders"},
		},
		{
			Name:             "returns",
			Spec:             returns,
			Dialect:          DialectDuckDB,
			DefaultConnector: "duckdb",
			Columns:          []string{"reason", "refund", "returned_at"},
		},
	}
}
