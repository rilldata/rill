package executor_test

import (
	"context"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/metricsview/executor"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

func TestValidateMetricsView(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")
	mv := &runtimev1.MetricsViewSpec{
		Connector:     "duckdb",
		Table:         "ad_bids",
		DisplayName:   "Ad Bids",
		TimeDimension: "timestamp",
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
			{Name: "publisher", Column: "publisher"},
			// Lookups are not supported on DuckDB.
			{Name: "publisher_name", Column: "publisher", LookupTable: "publishers", LookupKeyColumn: "id", LookupValueColumn: "name"},
		},
		Measures: []*runtimev1.MetricsViewSpec_Measure{
			{Name: "records", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
			{Name: "invalid_nested_aggregation", Expression: "MAX(COUNT(DISTINCT publisher))", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
			{Name: "invalid_partition", Expression: "AVG(bid_price) OVER (PARTITION BY publisher)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
		},
	}

	e, err := executor.New(context.Background(), rt, instanceID, mv, false, runtime.ResolvedSecurityOpen, 0, nil)
	require.NoError(t, err)

	res, err := e.ValidateAndNormalizeMetricsView(context.Background())
	require.NoError(t, err)
	require.Empty(t, res.TimeDimensionErr)
	require.Empty(t, res.OtherErrs)

	require.Len(t, res.DimensionErrs, 1)
	require.Equal(t, 1, res.DimensionErrs[0].Idx)
	require.ErrorContains(t, res.DimensionErrs[0].Err, "lookup tables are not supported for duckdb dialect")

	require.Len(t, res.MeasureErrs, 2)
	require.Equal(t, 1, res.MeasureErrs[0].Idx)
	require.Equal(t, 2, res.MeasureErrs[1].Idx)
}

// ClickHouse does not support expression aliases that collide with column names.
// Check that such metrics views are rejected.
func TestValidateMetricsViewClickHouseNames(t *testing.T) {
	// Start a test runtime with a simple ClickHouse model.
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		TestConnectors: []string{"clickhouse"},
		Files: map[string]string{
			"rill.yaml": "olap_connector: clickhouse",
			"model.sql": `
-- @connector: clickhouse
select parseDateTimeBestEffort('2024-01-01T00:00:00Z') as time, 'DK' as country, 1 as val union all
select parseDateTimeBestEffort('2024-01-02T00:00:00Z') as time, 'US' as country, 2 as val union all
select parseDateTimeBestEffort('2024-01-03T00:00:00Z') as time, 'US' as country, 3 as val union all
select parseDateTimeBestEffort('2024-01-04T00:00:00Z') as time, 'US' as country, 4 as val union all
select parseDateTimeBestEffort('2024-01-05T00:00:00Z') as time, 'DK' as country, 5 as val
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 2, 0, 0)

	// Test cases of metrics view YAML partials defining dimensions and measures.
	cases := []struct {
		name          string
		partial       string
		errorContains string
	}{
		{
			name: "simple",
			partial: `
dimensions:
  - name: country
    expression: country
measures:
  - name: val_sum
    expression: sum(val)
`,
		},
		{
			name: "measure collides with column",
			partial: `
dimensions:
  - name: country
    expression: country
measures:
  - name: val
    expression: sum(val)
`,
			errorContains: `invalid measure "val": measures cannot have the same name as a column`,
		},
		{
			name: "dimension expression collides with column",
			partial: `
dimensions:
  - name: country
    expression: UPPER(country)
measures:
  - name: val_sum
    expression: sum(val)
		`,
			errorContains: `invalid dimension "country": dimensions that use`,
		},
		{
			name: "dimension expression collides with case insensitive column",
			partial: `
dimensions:
  - name: Country
    expression: UPPER(country)
measures:
  - name: val_sum
    expression: sum(val)
		`,
			errorContains: `invalid dimension "Country": dimensions that use`,
		},
		{
			name: "dimension column is allowed",
			partial: `
dimensions:
  - name: country
    column: country
measures:
  - name: val_sum
    expression: sum(val)
		`,
		},
		{
			name: "dimension expression matching the name is allowed",
			partial: `
dimensions:
  - name: country
    expression: country
measures:
  - name: val_sum
    expression: sum(val)
		`,
		},
	}

	// Execute the test cases
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			metricsView := `
version: 1
type: metrics_view
model: model
timeseries: time
` + c.partial

			testruntime.PutFiles(t, rt, instanceID, map[string]string{"metrics_view.yaml": metricsView})
			testruntime.ReconcileParserAndWait(t, rt, instanceID)
			testruntime.RequireReconcileState(t, rt, instanceID, 3, -1, 0)

			r := testruntime.GetResource(t, rt, instanceID, runtime.ResourceKindMetricsView, "metrics_view")
			if c.errorContains != "" {
				require.Contains(t, r.Meta.ReconcileError, c.errorContains)
			} else {
				require.Empty(t, r.Meta.ReconcileError)
			}
		})
	}
}

func TestValidateAndNormalizeMetricsViewSmallestTimeGrain(t *testing.T) {
	rt, id := testruntime.NewInstance(t)
	testruntime.PutFiles(t, rt, id, map[string]string{
		"model.sql": `
SELECT '2025-05-01T00:00:00Z'::TIMESTAMP AS t_timestamp, '2025-05-01'::DATE AS t_date
		`,
		`ok_none.yaml`: `
version: 1
type: metrics_view
model: model
measures:
- expression: count(*)
`,
		`ok_timestamp_default.yaml`: `
version: 1
type: metrics_view
model: model
timeseries: t_timestamp
measures:
- expression: count(*)
`,
		`ok_date_default.yaml`: `
version: 1
type: metrics_view
model: model
timeseries: t_date
measures:
- expression: count(*)
`,
		`ok_timestamp_month.yaml`: `
version: 1
type: metrics_view
model: model
timeseries: t_timestamp
smallest_time_grain: month
measures:
- expression: count(*)
`,
		`ok_date_month.yaml`: `
version: 1
type: metrics_view
model: model
timeseries: t_date
smallest_time_grain: month
measures:
- expression: count(*)
`,
		`ok_dimension_date_default.yaml`: `
version: 1
type: metrics_view
model: model
dimensions:
- column: t_date
measures:
- expression: count(*)
`,
		`ok_dimension_date.yaml`: `
version: 1
type: metrics_view
model: model
dimensions:
- column: t_date
  smallest_time_grain: month
measures:
- expression: count(*)
`,
		`fail_date_hour.yaml`: `
version: 1
type: metrics_view
model: model
timeseries: t_date
smallest_time_grain: hour
measures:
- expression: count(*)
`,
	})

	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 10, 1, 0)

	mv := testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "ok_none")
	require.Equal(t, runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED, mv.GetMetricsView().State.ValidSpec.SmallestTimeGrain)

	mv = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "ok_timestamp_default")
	require.Equal(t, runtimev1.TimeGrain_TIME_GRAIN_SECOND, mv.GetMetricsView().State.ValidSpec.SmallestTimeGrain)

	mv = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "ok_date_default")
	require.Equal(t, runtimev1.TimeGrain_TIME_GRAIN_DAY, mv.GetMetricsView().State.ValidSpec.SmallestTimeGrain)

	mv = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "ok_timestamp_month")
	require.Equal(t, runtimev1.TimeGrain_TIME_GRAIN_MONTH, mv.GetMetricsView().State.ValidSpec.SmallestTimeGrain)

	mv = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "ok_date_month")
	require.Equal(t, runtimev1.TimeGrain_TIME_GRAIN_MONTH, mv.GetMetricsView().State.ValidSpec.SmallestTimeGrain)

	mv = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "ok_dimension_date_default")
	require.Equal(t, runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED, mv.GetMetricsView().State.ValidSpec.SmallestTimeGrain)
	require.Equal(t, runtimev1.TimeGrain_TIME_GRAIN_DAY, mv.GetMetricsView().State.ValidSpec.Dimensions[0].SmallestTimeGrain)

	mv = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "ok_dimension_date")
	require.Equal(t, runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED, mv.GetMetricsView().State.ValidSpec.SmallestTimeGrain)
	require.Equal(t, runtimev1.TimeGrain_TIME_GRAIN_MONTH, mv.GetMetricsView().State.ValidSpec.Dimensions[0].SmallestTimeGrain)

	mv = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "fail_date_hour")
	require.NotEmpty(t, mv.Meta.ReconcileError)
	require.Contains(t, mv.Meta.ReconcileError, "smaller than the smallest possible grain")
}

func TestValidateAnnotations(t *testing.T) {
	// Start a test runtime with a simple ClickHouse model.
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"simple_model.sql": `
select 'DK' as country, 1 as val union all
select 'US' as country, 2 as val union all
select 'US' as country, 3 as val union all
select 'US' as country, 4 as val union all
select 'DK' as country, 5 as val
`,
			"model.sql": `
select '2024-01-01T00:00:00Z'::TIMESTAMP as time, 'DK' as country, 1 as val union all
select '2024-01-02T00:00:00Z'::TIMESTAMP as time, 'US' as country, 2 as val union all
select '2024-01-03T00:00:00Z'::TIMESTAMP as time, 'US' as country, 3 as val union all
select '2024-01-04T00:00:00Z'::TIMESTAMP as time, 'US' as country, 4 as val union all
select '2024-01-05T00:00:00Z'::TIMESTAMP as time, 'DK' as country, 5 as val`,
			"simple_annotation.sql": `
select '2022-01-05T00:00:00Z' as time, '1st event' as description
union all
select '2022-02-16T00:00:00Z' as time, '2nd event' as description
union all
select '2022-03-27T00:00:00Z' as time, '3rd event' as description`,
			"time_end_annotation.sql": `
select '2022-01-05T00:00:00Z' as time, '2022-01-09T00:00:00Z' as time_end, '1st event' as description
union all
select '2022-02-16T00:00:00Z' as time, '2022-02-20T00:00:00Z' as time_end, '2nd event' as description
union all
select '2022-03-27T00:00:00Z' as time, '2022-04-11T00:00:00Z' as time_end, '3rd event' as description`,
			"grain_annotation.sql": `
select '2022-01-05T00:00:00Z' as time, 'day' as duration, '1st event' as description
union all
select '2022-02-16T00:00:00Z' as time, 'month' as duration, '2nd event' as description
union all
select '2022-03-27T00:00:00Z' as time, 'hour' as duration, '3rd event' as description`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 6, 0, 0)

	cases := []struct {
		name          string
		partial       string
		annotation    []*runtimev1.MetricsViewSpec_Annotation
		errorContains string
	}{
		{
			name: "simple model annotation",
			partial: `
annotations:
  - model: simple_annotation`,
			annotation: []*runtimev1.MetricsViewSpec_Annotation{
				{
					Name:      "simple_annotation",
					Connector: "duckdb",
					Table:     "simple_annotation",
					Model:     "simple_annotation",
					Measures:  []string{"val_sum"},
				},
			},
			errorContains: "",
		},
		{
			name: "simple talbe annotation",
			partial: `
annotations:
  - table: simple_annotation`,
			annotation: []*runtimev1.MetricsViewSpec_Annotation{
				{
					Name:     "simple_annotation",
					Table:    "simple_annotation",
					Measures: []string{"val_sum"},
				},
			},
			errorContains: "",
		},
		{
			name: "with time_end",
			partial: `
annotations:
  - model: time_end_annotation`,
			annotation: []*runtimev1.MetricsViewSpec_Annotation{
				{
					Name:       "time_end_annotation",
					Connector:  "duckdb",
					Table:      "time_end_annotation",
					Model:      "time_end_annotation",
					Measures:   []string{"val_sum"},
					HasTimeEnd: true,
				},
			},
			errorContains: "",
		},
		{
			name: "with grain",
			partial: `
annotations:
  - model: grain_annotation`,
			annotation: []*runtimev1.MetricsViewSpec_Annotation{
				{
					Name:        "grain_annotation",
					Connector:   "duckdb",
					Table:       "grain_annotation",
					Model:       "grain_annotation",
					Measures:    []string{"val_sum"},
					HasDuration: true,
				},
			},
			errorContains: "",
		},
		{
			name: "missing model",
			partial: `
annotations:
  - model: missing_model`,
			errorContains: `failed to get table details "missing_model" for annotation "missing_model"`,
		},
		{
			name: "model without time",
			partial: `
annotations:
  - model: simple_model`,
			errorContains: `table "simple_model" for annotation "simple_model" does not have the required "time" column`,
		},
		{
			name: "model without description",
			partial: `
annotations:
  - model: model`,
			errorContains: `table "model" for annotation "model" does not have the required "description" column`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			metricsView := `
version: 1
type: metrics_view
model: model
timeseries: time
dimensions:
  - name: country
    expression: country
measures:
  - name: val_sum
    expression: sum(val)
` + c.partial

			testruntime.PutFiles(t, rt, instanceID, map[string]string{"metrics_view.yaml": metricsView})
			testruntime.ReconcileParserAndWait(t, rt, instanceID)
			testruntime.RequireReconcileState(t, rt, instanceID, 7, -1, 0)

			r := testruntime.GetResource(t, rt, instanceID, runtime.ResourceKindMetricsView, "metrics_view")
			if c.errorContains != "" {
				require.Contains(t, r.Meta.ReconcileError, c.errorContains)
			} else {
				require.Empty(t, r.Meta.ReconcileError)
				require.Equal(t, c.annotation, r.GetMetricsView().State.ValidSpec.Annotations)
			}
		})
	}
}

// Dimensions with lookup_group_by_key are validated against the two-level query shape,
// which rejects a lookup_default_expression that references anything but constants and the key column.
func TestValidateMetricsViewLookupGroupByKey(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		TestConnectors: []string{"clickhouse"},
		Files: map[string]string{
			"rill.yaml": "olap_connector: clickhouse",
			"model.sql": `
-- @connector: clickhouse
select parseDateTimeBestEffort('2024-01-01T00:00:00Z') as time, 'DK' as country_code, 1 as val union all
select parseDateTimeBestEffort('2024-01-02T00:00:00Z') as time, 'US' as country_code, 2 as val
`,
			"country_dict.yaml": `
type: model
connector: clickhouse
sql: select 'DK' as code, 'Denmark' as name union all select 'US' as code, 'United States' as name
output:
  connector: clickhouse
  type: DICTIONARY
  primary_key: code
  dictionary_source_user: default
  dictionary_source_password: default
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 3, 0, 0)

	cases := []struct {
		name          string
		partial       string
		errorContains string
	}{
		{
			name: "constant default expression",
			partial: `
dimensions:
  - name: country
    column: country_code
    lookup_table: country_dict
    lookup_key_column: code
    lookup_value_column: name
    lookup_default_expression: "'Unknown'"
    lookup_group_by_key: true
`,
		},
		{
			name: "default expression referencing the key column",
			partial: `
dimensions:
  - name: country
    column: country_code
    lookup_table: country_dict
    lookup_key_column: code
    lookup_value_column: name
    lookup_default_expression: concat('unknown-', country_code)
    lookup_group_by_key: true
`,
		},
		{
			name: "expression key with a constant default expression",
			partial: `
dimensions:
  - name: country
    expression: upper(country_code)
    lookup_table: country_dict
    lookup_key_column: code
    lookup_value_column: name
    lookup_default_expression: "'Unknown'"
    lookup_group_by_key: true
`,
		},
		{
			name: "default expression referencing another column",
			partial: `
dimensions:
  - name: country
    column: country_code
    lookup_table: country_dict
    lookup_key_column: code
    lookup_value_column: name
    lookup_default_expression: concat('unknown-', toString(val))
    lookup_group_by_key: true
`,
			errorContains: `failed to validate dimension "country" with lookup_group_by_key`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			metricsView := `
version: 1
type: metrics_view
model: model
timeseries: time
measures:
  - name: val_sum
    expression: sum(val)
` + c.partial

			testruntime.PutFiles(t, rt, instanceID, map[string]string{"metrics_view.yaml": metricsView})
			testruntime.ReconcileParserAndWait(t, rt, instanceID)
			testruntime.RequireReconcileState(t, rt, instanceID, 4, -1, 0)

			r := testruntime.GetResource(t, rt, instanceID, runtime.ResourceKindMetricsView, "metrics_view")
			if c.errorContains != "" {
				require.Contains(t, r.Meta.ReconcileError, c.errorContains)
			} else {
				require.Empty(t, r.Meta.ReconcileError)
			}
		})
	}
}

func TestValidateMetricsViewExactExpression(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")

	newMetricsView := func(measures ...*runtimev1.MetricsViewSpec_Measure) *runtimev1.MetricsViewSpec {
		return &runtimev1.MetricsViewSpec{
			Connector:     "duckdb",
			Table:         "ad_bids",
			DisplayName:   "Ad Bids",
			TimeDimension: "timestamp",
			Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
				{Name: "publisher", Column: "publisher"},
			},
			Measures: measures,
		}
	}

	validate := func(t *testing.T, mv *runtimev1.MetricsViewSpec) *executor.ValidateMetricsViewResult {
		e, err := executor.New(context.Background(), rt, instanceID, mv, false, runtime.ResolvedSecurityOpen, 0, nil)
		require.NoError(t, err)
		res, err := e.ValidateAndNormalizeMetricsView(context.Background())
		require.NoError(t, err)
		require.Empty(t, res.TimeDimensionErr)
		require.Empty(t, res.DimensionErrs)
		require.Empty(t, res.OtherErrs)
		return res
	}

	t.Run("valid exact expression", func(t *testing.T) {
		mv := newMetricsView(
			&runtimev1.MetricsViewSpec_Measure{Name: "publishers", Expression: "approx_count_distinct(publisher)", ExactExpression: "count(DISTINCT publisher)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
		)
		res := validate(t, mv)
		require.Empty(t, res.MeasureErrs)
		// The data type comes from the default expression.
		require.NotNil(t, mv.Measures[0].DataType)
	})

	t.Run("invalid exact expression", func(t *testing.T) {
		res := validate(t, newMetricsView(
			&runtimev1.MetricsViewSpec_Measure{Name: "records", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
			&runtimev1.MetricsViewSpec_Measure{Name: "publishers", Expression: "approx_count_distinct(publisher)", ExactExpression: "MAX(COUNT(DISTINCT publisher))", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
		))
		require.Len(t, res.MeasureErrs, 1)
		require.Equal(t, 1, res.MeasureErrs[0].Idx)
		require.ErrorContains(t, res.MeasureErrs[0].Err, `invalid exact_expression for measure "publishers"`)
	})

	t.Run("non-numeric exact expression", func(t *testing.T) {
		res := validate(t, newMetricsView(
			&runtimev1.MetricsViewSpec_Measure{Name: "records", Expression: "count(*)", ExactExpression: "max(publisher)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
		))
		require.Len(t, res.MeasureErrs, 1)
		require.Equal(t, 0, res.MeasureErrs[0].Idx)
		require.ErrorContains(t, res.MeasureErrs[0].Err, "must be a numeric type")
		require.ErrorContains(t, res.MeasureErrs[0].Err, "exact_expression")
	})
}

func TestValidateAndNormalizeMetricsViewTagOrder(t *testing.T) {
	rt, id := testruntime.NewInstance(t)
	testruntime.PutFiles(t, rt, id, map[string]string{
		"model.sql": `SELECT 'DK' AS country, 1 AS val`,
		`parent.yaml`: `
version: 1
type: metrics_view
model: model
dimensions:
- column: country
  tags: [geo]
measures:
- name: total
  expression: count(*)
  tags: [core, revenue]
- name: average
  expression: avg(val)
  tags: [usage]
tag_order: [usage, geo, revenue]
`,
		// Inherits the parent's tag order without "usage", which none of its measures have.
		`derived_inherited.yaml`: `
version: 1
type: metrics_view
parent: parent
parent_measures: [total]
`,
		`derived_own.yaml`: `
version: 1
type: metrics_view
parent: parent
tag_order: [core]
`,
		`fail_unknown_tag.yaml`: `
version: 1
type: metrics_view
parent: parent
parent_measures: [total]
tag_order: [usage]
`,
	})

	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 6, 1, 0)

	mv := testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "parent")
	require.Equal(t, []string{"usage", "geo", "revenue"}, mv.GetMetricsView().State.ValidSpec.TagOrder)

	mv = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "derived_inherited")
	require.Equal(t, []string{"geo", "revenue"}, mv.GetMetricsView().State.ValidSpec.TagOrder)

	mv = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "derived_own")
	require.Equal(t, []string{"core"}, mv.GetMetricsView().State.ValidSpec.TagOrder)

	mv = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "fail_unknown_tag")
	require.Contains(t, mv.Meta.ReconcileError, `tag "usage" referenced in 'tag_order' is not set on any dimension or measure`)
}

func TestValidateAndNormalizeMetricsViewOverrides(t *testing.T) {
	rt, id := testruntime.NewInstance(t)
	testruntime.PutFiles(t, rt, id, map[string]string{
		"model.sql": `SELECT '2025-01-01T00:00:00Z'::TIMESTAMP AS ts, 'DK' AS country, 'Copenhagen' AS city, 10 AS val`,
		`parent.yaml`: `
version: 1
type: metrics_view
model: model
timeseries: ts
smallest_time_grain: hour
ai_instructions: Amounts are in US dollars.
dimensions:
- column: country
  description: ISO country code
  tags: [geo]
- column: city
measures:
- name: total
  expression: sum(val)
  format_preset: currency_usd
  tags: [revenue]
- name: average
  expression: avg(val)
  format_d3: ",.2f"
  format_d3_locale:
    currency: ["", " kr"]
- name: share
  expression: sum(val) / 100
  format_d3: ".1%"
  lower_is_better: true
tag_order: [revenue, geo]
`,
		`child.yaml`: `
version: 1
type: metrics_view
parent: parent
parent_dimensions: [country]
smallest_time_grain: day
dimensions:
# The time dimension is always selected, so it can be overridden too.
- name: ts
  display_name: Order date
# Names match the parent's fields case-insensitively.
- name: Country
  display_name: Market
  tags: [market]
measures:
- name: total
  display_name: Net revenue
  format_d3: ",.0f"
- name: average
  format_preset: humanize
- name: share
  format_d3_locale:
    decimal: ","
  valid_percent_of_total: true
`,
		`fail_unknown.yaml`: `
version: 1
type: metrics_view
parent: parent
dimensions:
- name: region
  display_name: Region
`,
		`fail_unselected.yaml`: `
version: 1
type: metrics_view
parent: parent
parent_measures: [total]
measures:
- name: average
  display_name: Mean
`,
		`fail_locale.yaml`: `
version: 1
type: metrics_view
parent: parent
measures:
- name: total
  format_d3_locale:
    currency: ["€", ""]
`,
		`fail_tag_order.yaml`: `
version: 1
type: metrics_view
parent: parent
dimensions:
- name: country
  tags: [market]
tag_order: [geo]
`,
	})

	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 8, 4, 0)

	child := testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "child").GetMetricsView().State.ValidSpec
	require.Len(t, child.Dimensions, 2)
	ts, country := child.Dimensions[0], child.Dimensions[1]
	require.Equal(t, "ts", ts.Name)
	require.Equal(t, "Order date", ts.DisplayName)
	require.Equal(t, runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME, ts.Type)
	require.Equal(t, "country", country.Name)
	require.Equal(t, "Market", country.DisplayName)
	require.Equal(t, "ISO country code", country.Description)
	require.Equal(t, []string{"market"}, country.Tags)
	require.Equal(t, "country", country.Column)

	require.Len(t, child.Measures, 3)
	total, average, share := child.Measures[0], child.Measures[1], child.Measures[2]
	// A d3 format replaces the parent's preset.
	require.Equal(t, "Net revenue", total.DisplayName)
	require.Equal(t, "sum(val)", total.Expression)
	require.Equal(t, []string{"revenue"}, total.Tags)
	require.Empty(t, total.FormatPreset)
	require.Equal(t, ",.0f", total.FormatD3)
	// A preset replaces the parent's d3 format and its locale.
	require.Equal(t, "humanize", average.FormatPreset)
	require.Empty(t, average.FormatD3)
	require.Nil(t, average.FormatD3Locale)
	// A locale keeps the parent's d3 format; unset keys keep the parent's values.
	require.Equal(t, ".1%", share.FormatD3)
	require.Equal(t, map[string]any{"decimal": ","}, share.FormatD3Locale.AsMap())
	require.True(t, share.LowerIsBetter)
	require.True(t, share.ValidPercentOfTotal)

	// The inherited tag order only keeps the tags set after the overrides.
	require.Equal(t, []string{"revenue"}, child.TagOrder)

	// Time settings and AI instructions are inherited or set as before.
	require.Equal(t, "ts", child.TimeDimension)
	require.Equal(t, runtimev1.TimeGrain_TIME_GRAIN_DAY, child.SmallestTimeGrain)
	require.Equal(t, "Amounts are in US dollars.", child.AiInstructions)

	// The parent's own fields are left as they were.
	parent := testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "parent").GetMetricsView().State.ValidSpec
	require.Equal(t, "Country", parent.Dimensions[1].DisplayName)
	require.Equal(t, []string{"geo"}, parent.Dimensions[1].Tags)
	require.Equal(t, "currency_usd", parent.Measures[0].FormatPreset)
	require.Empty(t, parent.Measures[0].FormatD3)
	require.False(t, parent.Measures[2].ValidPercentOfTotal)

	errs := map[string]string{
		"fail_unknown":    `dimension "region" is overridden, but parent metrics view "parent" has no dimension with that name`,
		"fail_unselected": `measure "average" is overridden, but "parent_measures" does not select it`,
		"fail_locale":     `measure "total": "format_d3_locale" can only be overridden on a measure that has a "format_d3"`,
		"fail_tag_order":  `tag "geo" referenced in 'tag_order' is not set on any dimension or measure`,
	}
	for name, wantErr := range errs {
		mv := testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, name)
		require.Contains(t, mv.Meta.ReconcileError, wantErr, name)
		require.Nil(t, mv.GetMetricsView().State.ValidSpec, name)
	}
}

func TestValidateDimensionFilterScope(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithModel(t, "facts", "SELECT 'conversion' AS row_type, 'one' AS activity")
	for _, tt := range []struct {
		name, scope, errorContains string
		rollups                    bool
	}{
		{name: "valid", scope: "row_type = 'conversion'"},
		{name: "null scope", scope: "NULL"},
		{name: "missing column", scope: "missing = 'conversion'", errorContains: "failed to validate filter_scope"},
		{name: "rollup", scope: "row_type = 'conversion'", rollups: true, errorContains: "filter_scope is not supported with rollups"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mv := &runtimev1.MetricsViewSpec{
				Connector: "duckdb", Table: "facts",
				Dimensions: []*runtimev1.MetricsViewSpec_Dimension{{Name: "activity", Column: "activity", FilterScope: tt.scope}},
				Measures:   []*runtimev1.MetricsViewSpec_Measure{{Name: "count", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE}},
			}
			if tt.rollups {
				mv.Rollups = []*runtimev1.MetricsViewSpec_Rollup{{Table: "rollup"}}
			}
			e, err := executor.New(t.Context(), rt, instanceID, mv, false, runtime.ResolvedSecurityOpen, 0, nil)
			require.NoError(t, err)
			defer e.Close()
			result, err := e.ValidateAndNormalizeMetricsView(t.Context())
			require.NoError(t, err)
			if tt.errorContains == "" {
				require.Empty(t, result.DimensionErrs)
			} else {
				require.NotEmpty(t, result.DimensionErrs)
				require.ErrorContains(t, result.DimensionErrs[0].Err, tt.errorContains)
			}
		})
	}
}
