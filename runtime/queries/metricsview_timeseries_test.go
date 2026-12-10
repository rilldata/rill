package queries_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers/clickhouse/testclickhouse"
	"github.com/rilldata/rill/runtime/pkg/expressionpb"
	"github.com/rilldata/rill/runtime/queries"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/rilldata/rill/runtime/testruntime/testmode"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestMetricsViewsTimeseriesAgainstClickHouse(t *testing.T) {
	testmode.Expensive(t)
	// Create a test ClickHouse cluster
	dsn := testclickhouse.Start(t)
	t.Setenv("RILL_RUNTIME_TEST_OLAP_DRIVER", "clickhouse")
	t.Setenv("RILL_RUNTIME_TEST_OLAP_DSN", dsn)
	rt, instanceID := testruntime.NewInstanceForProject(t, "timeseries_clickhouse")
	t.Run("testMetricsViewsTimeseries_month_grain", func(t *testing.T) { testMetricsViewsTimeseries_month_grain(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_month_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_month_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_quarter_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_quarter_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_year_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_year_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Weekly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Weekly(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_WeeklyOnSaturday", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_WeeklyOnSaturday(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Daily", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Daily(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Daily", func(t *testing.T) { testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Daily(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Second", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Second(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Minute", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Minute(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Weekly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Weekly(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Daily", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Daily(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Daily", func(t *testing.T) { testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Daily(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Hourly(t, true, rt, instanceID)
	})
	testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Hourly(t, true, rt, instanceID)
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_2Hour", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_2Hour(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_having_clause", func(t *testing.T) { testMetricsViewTimeSeries_having_clause(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_empty_time_range", func(t *testing.T) { testMetricsViewTimeSeries_empty_time_range(t, rt, instanceID) })
}

func TestMetricsViewsTimeseriesAgainstDuckdb(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "timeseries")
	t.Run("testMetricsViewsTimeseries_month_grain", func(t *testing.T) { testMetricsViewsTimeseries_month_grain(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_month_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_month_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_quarter_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_quarter_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_year_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_year_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Weekly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Weekly(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_WeeklyOnSaturday", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_WeeklyOnSaturday(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Daily", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Daily(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Daily", func(t *testing.T) { testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Daily(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Second", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Second(t, false, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Minute", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Minute(t, false, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Hourly(t, false, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Hourly(t, false, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_6Hour", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_6Hour(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Weekly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Weekly(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Daily", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Daily(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Daily", func(t *testing.T) { testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Daily(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Hourly(t, false, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Hourly(t, false, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_2Hour", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_2Hour(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_having_clause", func(t *testing.T) { testMetricsViewTimeSeries_having_clause(t, rt, instanceID) })
}

// TestMetricsViewsTimeseriesLegacyNullFilling covers the Go null filling used when the time spine is not pushed down.
func TestMetricsViewsTimeseriesLegacyNullFilling(t *testing.T) {
	for _, impl := range []string{"", "new"} {
		t.Run(fmt.Sprintf("implementation=%q", impl), func(t *testing.T) {
			rt, instanceID := testruntime.NewInstanceForProjectWithConfigs(t, "timeseries", map[string]string{
				"rill.metrics.timeseries_null_filling_implementation": impl,
			})
			testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_6Hour(t, rt, instanceID)
			testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_2Hour(t, rt, instanceID)
		})
	}
}

func TestMetricsViewsTimeseriesAgainstBigQuery(t *testing.T) {
	testmode.Expensive(t)
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		TestConnectors: []string{"bigquery"},
		Files: map[string]string{
			"rill.yaml": "olap_connector: bigquery",
			"metrics/timeseries_dst_backwards.yaml": `version: 1
type: metrics_view

display_name: timeseries_dst
table: timeseries_dst_backwards
database: rilldata
database_schema: integration_test
timeseries: timestamp
first_day_of_week: 7

measures:
  - display_name: Total records
    expression: count(*)
    name: total_records
    description: Total number of records present
    valid_percent_of_total: true

dimensions:
  - name: label
    column: label
`,
			"metrics/timeseries_dst_backwards_fdow6.yaml": `version: 1
type: metrics_view

display_name: timeseries_dst
table: timeseries_dst_backwards
database: rilldata
database_schema: integration_test
timeseries: timestamp
first_day_of_week: 6

measures:
  - display_name: Total records
    expression: count(*)
    name: total_records
    description: Total number of records present
    valid_percent_of_total: true

dimensions:
  - name: label
    column: label
`,
			"metrics/timeseries_dst_forwards.yaml": `version: 1
type: metrics_view

display_name: timeseries_dst
table: timeseries_dst_forwards
database: rilldata
database_schema: integration_test
timeseries: timestamp
first_day_of_week: 7

measures:
  - display_name: Total records
    expression: count(*)
    name: total_records
    description: Total number of records present
    valid_percent_of_total: true

dimensions:
  - name: label
    column: label
`,
			"metrics/timeseries_gaps.yaml": `version: 1
type: metrics_view

display_name: Time series gaps
table: timeseries_gaps
database: rilldata
database_schema: integration_test
timeseries: time

dimensions:
  - name: device
    column: device
  - name: publisher
    column: publisher
  - name: domain
    column: domain
  - name: latitude
    column: latitude
  - name: country
    column: country

measures:
  - name: max_clicks
    expression: "max(clicks)"
  - name: count
    expression: "count(*)"
  - name: sum_imps
    expression: "sum(imps)"
  - name: sum_clicks
    expression: "sum(clicks)"
`,
			"metrics/timeseries_year.yaml": `version: 1
type: metrics_view

display_name: Year time series
table: timeseries_year
database: rilldata
database_schema: integration_test
timeseries: timestamp

dimensions:
  - name: device
    column: device
  - name: publisher
    column: publisher
  - name: country
    column: country

measures:
  - name: max_clicks
    expression: "max(clicks)"
  - name: count
    expression: "count(*)"
  - name: sum_clicks
    expression: "sum(clicks)"
`,
		},
	})
	t.Run("testMetricsViewsTimeseries_month_grain", func(t *testing.T) { testMetricsViewsTimeseries_month_grain(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_month_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_month_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_quarter_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_quarter_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_year_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_year_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Weekly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Weekly(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_WeeklyOnSaturday", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_WeeklyOnSaturday(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Daily", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Daily(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Daily", func(t *testing.T) { testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Daily(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Second", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Second(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Minute", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Minute(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Weekly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Weekly(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Daily", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Daily(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Daily", func(t *testing.T) { testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Daily(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_having_clause", func(t *testing.T) { testMetricsViewTimeSeries_having_clause(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_empty_time_range", func(t *testing.T) { testMetricsViewTimeSeries_empty_time_range(t, rt, instanceID) })
}

func TestMetricsViewsTimeseriesAgainstDatabricks(t *testing.T) {
	t.Skip("Skipping Databricks due to disabled test instance")
	testmode.Expensive(t)
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		TestConnectors: []string{"databricks"},
		Files: map[string]string{
			"rill.yaml": "olap_connector: databricks",
			"metrics/timeseries_dst_backwards.yaml": `version: 1
type: metrics_view

display_name: timeseries_dst
table: timeseries_dst_backwards
database_schema: integration_test
timeseries: timestamp
first_day_of_week: 7

measures:
  - display_name: Total records
    expression: count(*)
    name: total_records
    description: Total number of records present
    valid_percent_of_total: true

dimensions:
  - name: label
    column: label
`,
			"metrics/timeseries_dst_backwards_fdow6.yaml": `version: 1
type: metrics_view

display_name: timeseries_dst
table: timeseries_dst_backwards
database_schema: integration_test
timeseries: timestamp
first_day_of_week: 6

measures:
  - display_name: Total records
    expression: count(*)
    name: total_records
    description: Total number of records present
    valid_percent_of_total: true

dimensions:
  - name: label
    column: label
`,
			"metrics/timeseries_dst_forwards.yaml": `version: 1
type: metrics_view

display_name: timeseries_dst
table: timeseries_dst_forwards
database_schema: integration_test
timeseries: timestamp
first_day_of_week: 7

measures:
  - display_name: Total records
    expression: count(*)
    name: total_records
    description: Total number of records present
    valid_percent_of_total: true

dimensions:
  - name: label
    column: label
`,
			"metrics/timeseries_gaps.yaml": `version: 1
type: metrics_view

display_name: Time series gaps
table: timeseries_gaps
database_schema: integration_test
timeseries: time

dimensions:
  - name: device
    column: device
  - name: publisher
    column: publisher
  - name: domain
    column: domain
  - name: latitude
    column: latitude
  - name: country
    column: country

measures:
  - name: max_clicks
    expression: "max(clicks)"
  - name: count
    expression: "count(*)"
  - name: sum_imps
    expression: "sum(imps)"
  - name: sum_clicks
    expression: "sum(clicks)"
`,
			"metrics/timeseries_year.yaml": `version: 1
type: metrics_view

display_name: Year time series
table: timeseries_year
database_schema: integration_test
timeseries: timestamp

dimensions:
  - name: device
    column: device
  - name: publisher
    column: publisher
  - name: country
    column: country

measures:
  - name: max_clicks
    expression: "max(clicks)"
  - name: count
    expression: "count(*)"
  - name: sum_clicks
    expression: "sum(clicks)"
`,
		},
	})
	t.Run("testMetricsViewsTimeseries_month_grain", func(t *testing.T) { testMetricsViewsTimeseries_month_grain(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_month_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_month_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_quarter_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_quarter_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_year_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_year_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Weekly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Weekly(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_WeeklyOnSaturday", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_WeeklyOnSaturday(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Daily", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Daily(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Daily", func(t *testing.T) { testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Daily(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Second", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Second(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Minute", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Minute(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Weekly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Weekly(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Daily", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Daily(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Daily", func(t *testing.T) { testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Daily(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_having_clause", func(t *testing.T) { testMetricsViewTimeSeries_having_clause(t, rt, instanceID) })
}

func TestMetricsViewsTimeseriesAgainstSnowflake(t *testing.T) {
	t.Skip("Skipping Snowflake due to disabled test instance")
	testmode.Expensive(t)
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		TestConnectors: []string{"snowflake"},
		Files: map[string]string{
			"rill.yaml": "olap_connector: snowflake",
			"metrics/timeseries_dst_backwards.yaml": `version: 1
type: metrics_view

display_name: timeseries_dst
table: timeseries_dst_backwards
database: integration_test
database_schema: public
timeseries: timestamp
first_day_of_week: 7

measures:
  - display_name: Total records
    expression: count(*)
    name: total_records
    description: Total number of records present
    valid_percent_of_total: true

dimensions:
  - name: label
    column: label
`,
			"metrics/timeseries_dst_backwards_fdow6.yaml": `version: 1
type: metrics_view

display_name: timeseries_dst
table: timeseries_dst_backwards
database: integration_test
database_schema: public
timeseries: timestamp
first_day_of_week: 6

measures:
  - display_name: Total records
    expression: count(*)
    name: total_records
    description: Total number of records present
    valid_percent_of_total: true

dimensions:
  - name: label
    column: label
`,
			"metrics/timeseries_dst_forwards.yaml": `version: 1
type: metrics_view

display_name: timeseries_dst
table: timeseries_dst_forwards
database: integration_test
database_schema: public
timeseries: timestamp
first_day_of_week: 7

measures:
  - display_name: Total records
    expression: count(*)
    name: total_records
    description: Total number of records present
    valid_percent_of_total: true

dimensions:
  - name: label
    column: label
`,
			"metrics/timeseries_gaps.yaml": `version: 1
type: metrics_view

display_name: Time series gaps
table: timeseries_gaps
database: integration_test
database_schema: public
timeseries: ts

dimensions:
  - name: device
    column: device
  - name: publisher
    column: publisher
  - name: domain
    column: domain
  - name: latitude
    column: latitude
  - name: country
    column: country

measures:
  - name: max_clicks
    expression: "max(clicks)"
  - name: count
    expression: "count(*)"
  - name: sum_imps
    expression: "sum(imps)"
  - name: sum_clicks
    expression: "sum(clicks)"
`,
			"metrics/timeseries_year.yaml": `version: 1
type: metrics_view

display_name: Year time series
table: timeseries_year
database: integration_test
database_schema: public
timeseries: timestamp

dimensions:
  - name: device
    column: device
  - name: publisher
    column: publisher
  - name: country
    column: country

measures:
  - name: max_clicks
    expression: "max(clicks)"
  - name: count
    expression: "count(*)"
  - name: sum_clicks
    expression: "sum(clicks)"
`,
		},
	})
	t.Run("testMetricsViewsTimeseries_month_grain", func(t *testing.T) { testMetricsViewsTimeseries_month_grain(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_month_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_month_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_quarter_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_quarter_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewsTimeseries_year_grain_IST", func(t *testing.T) { testMetricsViewsTimeseries_year_grain_IST(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Weekly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Weekly(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_WeeklyOnSaturday", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_WeeklyOnSaturday(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Daily", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Daily(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Daily", func(t *testing.T) { testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Daily(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Second", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Second(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Minute", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Minute(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Weekly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Weekly(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Daily", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Daily(t, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Daily", func(t *testing.T) { testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Daily(t, rt, instanceID) })
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Hourly", func(t *testing.T) {
		testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Hourly(t, true, rt, instanceID)
	})
	t.Run("testMetricsViewTimeSeries_having_clause", func(t *testing.T) { testMetricsViewTimeSeries_having_clause(t, rt, instanceID) })
}

func testMetricsViewsTimeseries_month_grain(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"max_clicks"},
		MetricsViewName: "timeseries_year",
		TimeStart:       parseTime(t, "2023-01-01T00:00:00Z"),
		TimeEnd:         parseTime(t, "2024-01-01T00:00:00Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_MONTH,
		Limit:           250,
		SecurityClaims:  testClaims(),
	}

	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 12)
	i := 0
	require.Equal(t, parseTime(t, "2023-01-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-02-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-03-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-04-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-05-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-06-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-07-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-08-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-09-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-10-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-11-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-12-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
}

func testMetricsViewsTimeseries_month_grain_IST(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"max_clicks"},
		MetricsViewName: "timeseries_year",
		TimeStart:       parseTime(t, "2022-12-31T18:30:00Z"),
		TimeEnd:         parseTime(t, "2024-01-31T18:30:00Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_MONTH,
		TimeZone:        "Asia/Kolkata",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}

	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 13)
	i := 0
	require.Equal(t, parseTime(t, "2022-12-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-01-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-02-28T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-03-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-04-30T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-05-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-06-30T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-07-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-08-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-09-30T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-10-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-11-30T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-12-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
}

func testMetricsViewsTimeseries_quarter_grain_IST(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"max_clicks"},
		MetricsViewName: "timeseries_year",
		TimeStart:       parseTime(t, "2022-12-31T18:30:00Z"),
		TimeEnd:         parseTime(t, "2024-01-31T18:30:00Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_QUARTER,
		TimeZone:        "Asia/Kolkata",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}

	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 5)
	i := 0
	require.Equal(t, parseTime(t, "2022-12-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-03-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-06-30T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-09-30T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-12-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
}

func testMetricsViewsTimeseries_year_grain_IST(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"max_clicks"},
		MetricsViewName: "timeseries_year",
		TimeStart:       parseTime(t, "2022-12-31T18:30:00Z"),
		TimeEnd:         parseTime(t, "2024-12-31T00:00:00Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_YEAR,
		TimeZone:        "Asia/Kolkata",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}

	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 2)
	i := 0
	require.Equal(t, parseTime(t, "2022-12-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-12-31T18:30:00Z").AsTime(), rows[i].Ts.AsTime())
}

func testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Weekly(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"total_records"},
		MetricsViewName: "timeseries_dst_backwards",
		TimeStart:       parseTime(t, "2023-10-28T04:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-11-19T05:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_WEEK,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 4)
	i := 0
	require.Equal(t, parseTime(t, "2023-10-22T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-10-29T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-11-05T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-11-12T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
}

func testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_WeeklyOnSaturday(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"total_records"},
		MetricsViewName: "timeseries_dst_backwards_fdow6",
		TimeStart:       parseTime(t, "2023-10-28T04:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-11-19T05:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_WEEK,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 4)
	i := 0
	require.Equal(t, parseTime(t, "2023-10-28T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.Equal(t, float64(456), rows[i].Records.Fields["total_records"].GetNumberValue())
	i++
	require.Equal(t, parseTime(t, "2023-11-04T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.Equal(t, float64(525), rows[i].Records.Fields["total_records"].GetNumberValue())
	i++
	require.Equal(t, parseTime(t, "2023-11-11T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.Equal(t, float64(0), rows[i].Records.Fields["total_records"].GetNumberValue())
	i++
	require.Equal(t, parseTime(t, "2023-11-18T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.Equal(t, float64(0), rows[i].Records.Fields["total_records"].GetNumberValue())
}

func testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Daily(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"total_records"},
		MetricsViewName: "timeseries_dst_backwards",
		TimeStart:       parseTime(t, "2023-11-03T04:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-11-07T05:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_DAY,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 4)
	i := 0
	require.Equal(t, parseTime(t, "2023-11-03T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-11-04T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-11-05T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-11-06T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
}

// A daily metrics view whose latest timestamp sits at midnight resolves `DTD as of latest/h` to an empty range (start == end).
// The time series must return no rows instead of failing on an empty time spine.
func testMetricsViewTimeSeries_empty_time_range(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"total_records"},
		MetricsViewName: "timeseries_dst_backwards",
		TimeStart:       parseTime(t, "2023-11-04T00:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-11-04T00:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_DAY,
		TimeZone:        "UTC",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotNil(t, q.Result)
	require.Empty(t, q.Result.Data)
}

func testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Daily(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames: []string{"total_records"},
		Where: expressionpb.In(
			expressionpb.Identifier("label"),
			[]*runtimev1.Expression{expressionpb.Value(toStructpbValue(t, "sparse_day"))},
		),
		MetricsViewName: "timeseries_dst_backwards",
		TimeStart:       parseTime(t, "2023-11-03T04:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-11-07T05:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_DAY,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 4)
	i := 0
	require.Equal(t, parseTime(t, "2023-11-03T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
	i++
	require.Equal(t, parseTime(t, "2023-11-04T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
	i++
	require.Equal(t, parseTime(t, "2023-11-05T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
	i++
	require.Equal(t, parseTime(t, "2023-11-06T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
}

func testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Second(t *testing.T, isClickHouse bool, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"total_records"},
		MetricsViewName: "timeseries_dst_backwards",
		TimeStart:       parseTime(t, "2023-11-05T05:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-11-05T05:00:01.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_SECOND,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 1)
	i := 0
	// ClickHouse returns 05:00 UTC for this range; DuckDB returns 06:00 UTC (DST difference).
	if isClickHouse {
		require.Equal(t, parseTime(t, "2023-11-05T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	} else {
		require.Equal(t, parseTime(t, "2023-11-05T06:00:00Z").AsTime(), rows[i].Ts.AsTime())
	}

	q = &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"total_records"},
		MetricsViewName: "timeseries_dst_backwards",
		TimeStart:       parseTime(t, "2023-11-05T06:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-11-05T06:00:01.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_SECOND,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err = q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows = q.Result.Data
	require.Len(t, rows, 1)
	i = 0
	require.Equal(t, parseTime(t, "2023-11-05T06:00:00Z").AsTime(), rows[i].Ts.AsTime())
}

func testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Minute(t *testing.T, isClickHouse bool, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"total_records"},
		MetricsViewName: "timeseries_dst_backwards",
		TimeStart:       parseTime(t, "2023-11-05T05:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-11-05T05:01:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_MINUTE,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 1)
	i := 0
	// ClickHouse returns 05:00 UTC for this range; DuckDB returns 06:00 UTC (DST difference).
	if isClickHouse {
		require.Equal(t, parseTime(t, "2023-11-05T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	} else {
		require.Equal(t, parseTime(t, "2023-11-05T06:00:00Z").AsTime(), rows[i].Ts.AsTime())
	}

	q = &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"total_records"},
		MetricsViewName: "timeseries_dst_backwards",
		TimeStart:       parseTime(t, "2023-11-05T06:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-11-05T06:01:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_MINUTE,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err = q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows = q.Result.Data
	require.Len(t, rows, 1)
	i = 0
	require.Equal(t, parseTime(t, "2023-11-05T06:00:00Z").AsTime(), rows[i].Ts.AsTime())
}

func testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_Hourly(t *testing.T, isClickHouse bool, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"total_records"},
		MetricsViewName: "timeseries_dst_backwards",
		TimeStart:       parseTime(t, "2023-11-05T03:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-11-05T08:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_HOUR,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	if isClickHouse {
		// ClickHouse includes 05:00 UTC (5 bins); DuckDB skips it (4 bins) due to DST fall back.
		require.Len(t, rows, 5)
		i := 0
		require.Equal(t, parseTime(t, "2023-11-05T03:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-11-05T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-11-05T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-11-05T06:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-11-05T07:00:00Z").AsTime(), rows[i].Ts.AsTime())
	} else {
		require.Len(t, rows, 4)
		i := 0
		require.Equal(t, parseTime(t, "2023-11-05T03:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-11-05T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		// no 05:00 hour since 04:00 to 05:00 UTC are same because of DST fall back
		require.Equal(t, parseTime(t, "2023-11-05T06:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-11-05T07:00:00Z").AsTime(), rows[i].Ts.AsTime())
	}
}

// testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_6Hour checks that null filling steps hour multiples on the wall clock:
// the 25-hour fall-back day has buckets at local 00:00, 06:00, 12:00 and 18:00, with no null bucket six absolute hours after midnight.
func testMetricsViewTimeSeries_DayLightSavingsBackwards_Continuous_6Hour(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames: []string{"total_records"},
		Where: expressionpb.In(
			expressionpb.Identifier("label"),
			[]*runtimev1.Expression{expressionpb.Value(toStructpbValue(t, "continuous"))},
		),
		MetricsViewName: "timeseries_dst_backwards",
		TimeStart:       parseTime(t, "2023-11-05T04:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-11-06T05:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_6_HOUR,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	rows := q.Result.Data
	require.Len(t, rows, 4)
	for i, ts := range []string{"2023-11-05T04:00:00Z", "2023-11-05T11:00:00Z", "2023-11-05T17:00:00Z", "2023-11-05T23:00:00Z"} {
		require.Equal(t, parseTime(t, ts).AsTime(), rows[i].Ts.AsTime())
		require.NotNil(t, rows[i].Records.AsMap()["total_records"])
	}
}

// testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_2Hour checks that null filling steps past a bucket that starts in a DST gap:
// local 02:00 does not exist on 2023-03-12, so that bucket starts at 03:00 EDT (07:00Z) and the next one at 04:00 EDT (08:00Z).
func testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_2Hour(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames: []string{"total_records"},
		Where: expressionpb.In(
			expressionpb.Identifier("label"),
			[]*runtimev1.Expression{expressionpb.Value(toStructpbValue(t, "continuous"))},
		),
		MetricsViewName: "timeseries_dst_forwards",
		TimeStart:       parseTime(t, "2023-03-12T05:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-03-12T13:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_2_HOUR,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	rows := q.Result.Data
	want := []string{"2023-03-12T05:00:00Z", "2023-03-12T07:00:00Z", "2023-03-12T08:00:00Z", "2023-03-12T10:00:00Z", "2023-03-12T12:00:00Z"}
	require.Len(t, rows, len(want))
	for i, ts := range want {
		require.Equal(t, parseTime(t, ts).AsTime(), rows[i].Ts.AsTime())
		require.NotNil(t, rows[i].Records.AsMap()["total_records"])
	}
}

func testMetricsViewTimeSeries_DayLightSavingsBackwards_Sparse_Hourly(t *testing.T, isClickHouse bool, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames: []string{"total_records"},
		Where: expressionpb.In(
			expressionpb.Identifier("label"),
			[]*runtimev1.Expression{expressionpb.Value(toStructpbValue(t, "sparse_hour"))},
		),
		MetricsViewName: "timeseries_dst_backwards",
		TimeStart:       parseTime(t, "2023-11-05T03:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-11-05T08:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_HOUR,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	if isClickHouse {
		// ClickHouse includes 05:00 UTC (5 bins); DuckDB skips it (4 bins) due to DST fall back.
		require.Len(t, rows, 5)
		i := 0
		require.Equal(t, parseTime(t, "2023-11-05T03:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-11-05T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-11-05T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-11-05T06:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-11-05T07:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
	} else {
		require.Len(t, rows, 4)
		i := 0
		require.Equal(t, parseTime(t, "2023-11-05T03:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-11-05T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		// no 05:00 hour since 04:00 to 05:00 UTC are same because of DST fall back
		require.Equal(t, parseTime(t, "2023-11-05T06:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-11-05T07:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
	}
}

func testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Weekly(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"total_records"},
		MetricsViewName: "timeseries_dst_forwards",
		TimeStart:       parseTime(t, "2023-02-26T05:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-03-26T04:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_WEEK,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 4)
	i := 0
	require.Equal(t, parseTime(t, "2023-02-26T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-03-05T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-03-12T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-03-19T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
}

func testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Daily(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"total_records"},
		MetricsViewName: "timeseries_dst_forwards",
		TimeStart:       parseTime(t, "2023-03-10T05:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-03-14T04:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_DAY,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 4)
	i := 0
	require.Equal(t, parseTime(t, "2023-03-10T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-03-11T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-03-12T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	i++
	require.Equal(t, parseTime(t, "2023-03-13T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
}

func testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Daily(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames: []string{"total_records"},
		Where: expressionpb.In(
			expressionpb.Identifier("label"),
			[]*runtimev1.Expression{expressionpb.Value(toStructpbValue(t, "sparse_day"))},
		),
		MetricsViewName: "timeseries_dst_forwards",
		TimeStart:       parseTime(t, "2023-03-10T05:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-03-14T04:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_DAY,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 4)
	i := 0
	require.Equal(t, parseTime(t, "2023-03-10T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
	i++
	require.Equal(t, parseTime(t, "2023-03-11T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
	i++
	require.Equal(t, parseTime(t, "2023-03-12T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
	i++
	require.Equal(t, parseTime(t, "2023-03-13T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
}

func testMetricsViewTimeSeries_DayLightSavingsForwards_Continuous_Hourly(t *testing.T, isClickHouse bool, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"total_records"},
		MetricsViewName: "timeseries_dst_forwards",
		TimeStart:       parseTime(t, "2023-03-12T04:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-03-12T09:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_HOUR,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	if isClickHouse {
		// ClickHouse has 5 bins (no duplicate 07:00 for DST spring forward); DuckDB has 6 with two 07:00.
		require.Len(t, rows, 5)
		i := 0
		require.Equal(t, parseTime(t, "2023-03-12T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-03-12T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-03-12T06:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-03-12T07:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-03-12T08:00:00Z").AsTime(), rows[i].Ts.AsTime())
	} else {
		require.Len(t, rows, 6)
		i := 0
		require.Equal(t, parseTime(t, "2023-03-12T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-03-12T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-03-12T06:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-03-12T07:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-03-12T07:00:00Z").AsTime(), rows[i].Ts.AsTime())
		i++
		require.Equal(t, parseTime(t, "2023-03-12T08:00:00Z").AsTime(), rows[i].Ts.AsTime())
	}
}

func testMetricsViewTimeSeries_DayLightSavingsForwards_Sparse_Hourly(t *testing.T, isClickHouse bool, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames: []string{"total_records"},
		Where: expressionpb.In(
			expressionpb.Identifier("label"),
			[]*runtimev1.Expression{expressionpb.Value(toStructpbValue(t, "sparse_hour"))},
		),
		MetricsViewName: "timeseries_dst_forwards",
		TimeStart:       parseTime(t, "2023-03-12T04:00:00.000Z"),
		TimeEnd:         parseTime(t, "2023-03-12T09:00:00.000Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_HOUR,
		TimeZone:        "America/New_York",
		Limit:           250,
		SecurityClaims:  testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	if isClickHouse {
		// ClickHouse has 5 bins (no duplicate 07:00 for DST spring forward); DuckDB has 6 with two 07:00.
		require.Len(t, rows, 5)
		i := 0
		require.Equal(t, parseTime(t, "2023-03-12T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-03-12T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-03-12T06:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-03-12T07:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-03-12T08:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
	} else {
		require.Len(t, rows, 6)
		i := 0
		require.Equal(t, parseTime(t, "2023-03-12T04:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-03-12T05:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-03-12T06:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-03-12T07:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-03-12T07:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.NotNil(t, q.Result.Data[i].Records.AsMap()["total_records"])
		i++
		require.Equal(t, parseTime(t, "2023-03-12T08:00:00Z").AsTime(), rows[i].Ts.AsTime())
		require.Nil(t, q.Result.Data[i].Records.AsMap()["total_records"])
	}
}

func testMetricsViewTimeSeries_having_clause(t *testing.T, rt *runtime.Runtime, instanceID string) {
	q := &queries.MetricsViewTimeSeries{
		MeasureNames:    []string{"sum_imps"},
		MetricsViewName: "timeseries_gaps",
		TimeStart:       parseTime(t, "2019-01-01T00:00:00Z"),
		TimeEnd:         parseTime(t, "2019-01-07T00:00:00Z"),
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_DAY,
		Having: &runtimev1.Expression{
			Expression: &runtimev1.Expression_Cond{
				Cond: &runtimev1.Condition{
					Op: runtimev1.Operation_OPERATION_LTE,
					Exprs: []*runtimev1.Expression{
						{
							Expression: &runtimev1.Expression_Ident{
								Ident: "sum_imps",
							},
						},
						{
							Expression: &runtimev1.Expression_Val{
								Val: structpb.NewNumberValue(3),
							},
						},
					},
				},
			},
		},
		Limit:          250,
		SecurityClaims: testClaims(),
	}
	err := q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 2)
	i := 0
	require.Equal(t, parseTime(t, "2019-01-01T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["sum_imps"])
	i++
	require.Equal(t, parseTime(t, "2019-01-06T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["sum_imps"])
}

func TestMetricsTimeseries_measure_filters_same_name(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")

	ctr := &queries.ColumnTimeRange{
		TableName:  "ad_bids",
		ColumnName: "timestamp",
	}
	err := ctr.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)

	lmt := int64(25)
	q := &queries.MetricsViewTimeSeries{
		MetricsViewName: "ad_bids_metrics",
		MeasureNames:    []string{"bid_price"},
		TimeStart:       timestamppb.New(ctr.Result.Min.AsTime().Truncate(time.Hour)),
		TimeEnd:         ctr.Result.Max,
		TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_DAY,
		Having: &runtimev1.Expression{
			Expression: &runtimev1.Expression_Cond{
				Cond: &runtimev1.Condition{
					Op: runtimev1.Operation_OPERATION_LTE,
					Exprs: []*runtimev1.Expression{
						{
							Expression: &runtimev1.Expression_Ident{
								Ident: "bid_price",
							},
						},
						{
							Expression: &runtimev1.Expression_Val{
								Val: structpb.NewNumberValue(3),
							},
						},
					},
				},
			},
		},
		Limit:          lmt,
		SecurityClaims: testClaims(),
	}

	err = q.Resolve(context.Background(), rt, instanceID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, q.Result)
	rows := q.Result.Data
	require.Len(t, rows, 25)
	i := 0
	require.Equal(t, parseTime(t, "2022-01-03T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	i++
	require.Equal(t, parseTime(t, "2022-01-04T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	i++
	require.Equal(t, parseTime(t, "2022-01-06T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	i++
	require.Equal(t, parseTime(t, "2022-01-07T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	i++
	require.Equal(t, parseTime(t, "2022-01-08T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	i++
	require.Equal(t, parseTime(t, "2022-01-09T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	i++
	require.Equal(t, parseTime(t, "2022-01-11T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	i++
	require.Equal(t, parseTime(t, "2022-01-12T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	i++
	require.Equal(t, parseTime(t, "2022-01-13T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	i++
	require.Equal(t, parseTime(t, "2022-01-15T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	i++
	require.Equal(t, parseTime(t, "2022-01-18T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	i++
	require.Equal(t, parseTime(t, "2022-01-21T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	i++
	require.Equal(t, parseTime(t, "2022-01-23T00:00:00Z").AsTime(), rows[i].Ts.AsTime())
	require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
	require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	// check rest of the rows have bid_price < 3
	for ; i < len(rows); i++ {
		require.NotNil(t, q.Result.Data[i].Records.AsMap()["bid_price"])
		require.LessOrEqual(t, q.Result.Data[i].Records.AsMap()["bid_price"], 3.0)
	}
}

func toStructpbValue(t *testing.T, v any) *structpb.Value {
	sv, err := structpb.NewValue(v)
	require.NoError(t, err)
	return sv
}

// TestMetricsViewTimeSeriesNullFillingCap checks that the Go null filling, used when the time range has no start or end,
// adds a bounded number of buckets across all the gaps of a response.
// It used to cap each gap separately, so a fine grain over sparse data could make a single request build millions of buckets.
func TestMetricsViewTimeSeriesNullFillingCap(t *testing.T) {
	for _, impl := range []string{"pushdown", "", "new"} {
		t.Run(fmt.Sprintf("implementation=%q", impl), func(t *testing.T) {
			rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
				Variables: map[string]string{"rill.metrics.timeseries_null_filling_implementation": impl},
				Files: map[string]string{
					"rill.yaml": "",
					// 200 rows a day apart: at second grain, every gap between them is 86,399 empty buckets.
					"models/sparse.sql": `SELECT TIMESTAMP '2024-01-01' + INTERVAL (i) DAY AS ts, i AS v FROM range(200) t(i)`,
					"metrics/sparse_metrics.yaml": `
version: 1
type: metrics_view
model: sparse
timeseries: ts
dimensions:
- column: v
measures:
- name: total
  expression: sum(v)
`,
				},
			})
			testruntime.RequireReconcileState(t, rt, instanceID, 3, 0, 0)

			// Without a time range, the spine can't be pushed down, so this always uses the Go null filling.
			q := &queries.MetricsViewTimeSeries{
				MetricsViewName: "sparse_metrics",
				MeasureNames:    []string{"total"},
				TimeGranularity: runtimev1.TimeGrain_TIME_GRAIN_SECOND,
				SecurityClaims:  testClaims(),
			}
			require.NoError(t, q.Resolve(t.Context(), rt, instanceID, 0))

			// Every row from the database is kept, in order, but the empty buckets stop at the cap.
			data := q.Result.Data
			var real int
			for i, d := range data {
				if _, ok := d.Records.Fields["total"].GetKind().(*structpb.Value_NumberValue); ok {
					real++
				}
				if i > 0 {
					require.True(t, data[i-1].Ts.AsTime().Before(d.Ts.AsTime()))
				}
			}
			require.Equal(t, 200, real)
			require.Greater(t, len(data), 10_000)
			require.LessOrEqual(t, len(data), 10_000+200)
		})
	}
}
