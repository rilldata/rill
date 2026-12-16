package resolvers

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

func TestSimpleMetricsSQLApi(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")

	api, err := rt.APIForName(context.Background(), instanceID, "simple_mv_sql_api", &runtime.SecurityClaims{})
	require.NoError(t, err)

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID:         instanceID,
		Resolver:           api.Spec.Resolver,
		ResolverProperties: api.Spec.ResolverProperties.AsMap(),
		Args:               nil,
		Claims:             &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	require.NotNil(t, res)
	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))
	require.Equal(t, 1, len(rows))
	require.Equal(t, 2, len(rows[0]))
	require.Equal(t, "msn.com", rows[0]["dom"])
	require.Equal(t, "Microsoft", rows[0]["pub"])
}

func TestTemplateMetricsSQLAPI(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")

	testruntime.RequireParseErrors(t, rt, instanceID, nil)

	api, err := rt.APIForName(context.Background(), instanceID, "templated_mv_sql_api", &runtime.SecurityClaims{})
	require.NoError(t, err)

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID:         instanceID,
		Resolver:           api.Spec.Resolver,
		ResolverProperties: api.Spec.ResolverProperties.AsMap(),
		Args:               map[string]any{"domain": "yahoo.com"},
		Claims:             &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	require.NotNil(t, res)
	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))
	require.Equal(t, 1, len(rows))
	require.Equal(t, 3.0, rows[0]["measure_2"])
	require.Equal(t, "yahoo.com", rows[0]["domain"])
	require.Equal(t, "Yahoo", rows[0]["publisher"])
}

func TestComplexTemplateMetricsSQLAPI(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")

	testruntime.RequireParseErrors(t, rt, instanceID, nil)

	api, err := rt.APIForName(context.Background(), instanceID, "templated_mv_sql_api_2", &runtime.SecurityClaims{UserAttributes: map[string]any{"domain": "yahoo.com"}})
	require.NoError(t, err)

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID:         instanceID,
		Resolver:           api.Spec.Resolver,
		ResolverProperties: api.Spec.ResolverProperties.AsMap(),
		Args:               map[string]any{"domain": "yahoo.com", "pageSize": ""},
		Claims:             &runtime.SecurityClaims{UserAttributes: map[string]any{"domain": "yahoo.com"}},
	})
	require.NoError(t, err)
	defer res.Close()

	require.NotNil(t, res)
	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))
	require.Equal(t, 1, len(rows))
	require.Equal(t, 3.0, rows[0]["measure_2"])
	require.Equal(t, "yahoo.com", rows[0]["domain"])
	require.Equal(t, "Yahoo", rows[0]["publisher"])
}

func TestPolicyMetricsSQLAPI(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")

	api, err := rt.APIForName(context.Background(), instanceID, "mv_sql_policy_api", &runtime.SecurityClaims{UserAttributes: map[string]any{"domain": "yahoo.com", "email": "user@yahoo.com"}})
	require.NoError(t, err)

	_, _, err = rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID:         instanceID,
		Resolver:           api.Spec.Resolver,
		ResolverProperties: api.Spec.ResolverProperties.AsMap(),
		Args:               nil,
		Claims:             &runtime.SecurityClaims{UserAttributes: map[string]any{"domain": "yahoo.com", "email": "user@yahoo.com"}},
	})
	require.Error(t, err)

	api, err = rt.APIForName(context.Background(), instanceID, "mv_sql_policy_api", &runtime.SecurityClaims{UserAttributes: map[string]any{"domain": "msn.com", "email": "user@msn.com"}})
	require.NoError(t, err)

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID:         instanceID,
		Resolver:           api.Spec.Resolver,
		ResolverProperties: api.Spec.ResolverProperties.AsMap(),
		Args:               nil,
		Claims:             &runtime.SecurityClaims{UserAttributes: map[string]any{"domain": "msn.com", "email": "user@msn.com"}},
	})
	require.NoError(t, err)
	defer res.Close()

	require.NotNil(t, res)
	var resp []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &resp))
	require.Equal(t, 1, len(resp))
	require.Equal(t, 11.0, resp[0]["total volume"])
	require.Equal(t, 3.0, resp[0]["total impressions"])
	require.Equal(t, "msn.com", resp[0]["domain"])
	require.Equal(t, nil, resp[0]["publisher"])
}

func TestMetricsSQLWithAdditionalWhere(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")

	testruntime.RequireParseErrors(t, rt, instanceID, nil)

	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "metrics_sql",
		ResolverProperties: map[string]any{
			"sql": "SELECT dom, pub FROM ad_bids_metrics",
			"additional_where": map[string]any{
				"cond": map[string]any{
					"op":    "eq",
					"exprs": []map[string]any{{"name": "dom"}, {"val": "msn.com"}},
				},
			},
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	require.NotNil(t, res)
	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))

	// Should return filtered results for msn.com only
	require.Greater(t, len(rows), 0, "Should return filtered results")

	// All returned rows should have dom = "msn.com" due to additional_where filter
	for _, row := range rows {
		require.Equal(t, "msn.com", row["dom"], "All rows should have dom = msn.com due to additional_where filter")
	}

	resNoFilter, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "metrics_sql",
		ResolverProperties: map[string]any{
			"sql": "SELECT dom, pub FROM ad_bids_metrics",
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer resNoFilter.Close()

	var rowsNoFilter []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(resNoFilter.MarshalJSON()), &rowsNoFilter))

	// Without the filter, we should get more domains than just msn.com
	require.GreaterOrEqual(t, len(rowsNoFilter), len(rows), "Unfiltered results should have same or more rows")

	// Verify unfiltered results include multiple domains
	domains := make(map[string]bool)
	for _, row := range rowsNoFilter {
		if domain, ok := row["dom"].(string); ok {
			domains[domain] = true
		}
	}
	require.Greater(t, len(domains), 1, "Unfiltered results should include multiple domains")
}

func TestMetricsSQLWithAdditionalTimeRange(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")

	additionalTimeRange := map[string]any{
		"start": time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC),
		"end":   time.Date(2022, 12, 31, 23, 59, 59, 0, time.UTC),
	}

	testruntime.RequireParseErrors(t, rt, instanceID, nil)
	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "metrics_sql",
		ResolverProperties: map[string]any{
			"sql":                   "SELECT dom, pub FROM ad_bids_metrics",
			"additional_time_range": additionalTimeRange,
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	require.NotNil(t, res)
	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))
	require.Greater(t, len(rows), 0, "Should return filtered results for the additional time range")

	// Use additional_time_range and additional_where to filter results
	resWithFilter, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "metrics_sql",
		ResolverProperties: map[string]any{
			"sql":                   "SELECT dom, pub FROM ad_bids_metrics",
			"additional_time_range": additionalTimeRange,
			"additional_where": map[string]any{
				"cond": map[string]any{
					"op":    "eq",
					"exprs": []map[string]any{{"name": "dom"}, {"val": "msn.com"}},
				},
			},
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer resWithFilter.Close()

	var rowsWithFilter []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(resWithFilter.MarshalJSON()), &rowsWithFilter))

	t.Logf("Rows with filter: %v", rowsWithFilter)

	require.Greater(t, len(rowsWithFilter), 0, "Should return filtered results for the additional time range and where clause")
}

func TestMetricsSQLWithAdditionalTimeZone(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")

	// Use a timezone and check that the query does not error and returns data
	res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "metrics_sql",
		ResolverProperties: map[string]any{
			"sql":       "SELECT dom, pub FROM ad_bids_metrics",
			"time_zone": "America/New_York",
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})
	require.NoError(t, err)
	defer res.Close()

	var rows []map[string]interface{}
	require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))
	require.Greater(t, len(rows), 0, "Should return rows for valid timezone filter")

	// Use an invalid timezone and expect an error
	_, _, err = rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "metrics_sql",
		ResolverProperties: map[string]any{
			"sql":       "SELECT dom, pub FROM ad_bids_metrics",
			"time_zone": "Invalid/TimeZone",
		},
		Args:   nil,
		Claims: &runtime.SecurityClaims{},
	})

	require.Error(t, err, "Should error for invalid timezone")
}

func TestMetricsSQLWithAdditionalTimeGrain(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")

	testruntime.RequireParseErrors(t, rt, instanceID, nil)

	resolve := func(props map[string]any) []map[string]any {
		res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
			InstanceID:         instanceID,
			Resolver:           "metrics_sql",
			ResolverProperties: props,
			Args:               nil,
			Claims:             &runtime.SecurityClaims{},
		})
		require.NoError(t, err)
		defer res.Close()

		var rows []map[string]any
		require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))
		require.Greater(t, len(rows), 0)
		return rows
	}

	// Timestamps of the rows, requiring the time dimension to keep its name in the result.
	timestamps := func(rows []map[string]any) []time.Time {
		var res []time.Time
		for _, row := range rows {
			raw, ok := row["timestamp"].(string)
			require.True(t, ok, "expected a timestamp column, got %v", row)
			ts, err := time.Parse(time.RFC3339, raw)
			require.NoError(t, err)
			res = append(res, ts)
		}
		return res
	}

	const sql = "SELECT timestamp, bid_price FROM ad_bids_metrics ORDER BY timestamp LIMIT 500"

	// Without a grain, the time dimension is selected at its native resolution.
	ungrouped := timestamps(resolve(map[string]any{"sql": sql}))

	// With a grain, the same SQL is bucketed.
	daily := timestamps(resolve(map[string]any{"sql": sql, "additional_time_grain": "day"}))
	require.Less(t, len(daily), len(ungrouped))
	for _, ts := range daily {
		require.Equal(t, ts.Truncate(24*time.Hour), ts, "expected a day-floored timestamp")
	}

	// A grain declared in the SQL is the author's choice and is not overridden.
	monthly := timestamps(resolve(map[string]any{
		"sql":                   "SELECT date_trunc('month', timestamp) AS timestamp, bid_price FROM ad_bids_metrics ORDER BY timestamp LIMIT 500",
		"additional_time_grain": "day",
	}))
	require.Less(t, len(monthly), len(daily))
	for _, ts := range monthly {
		require.Equal(t, 1, ts.Day(), "expected a month-floored timestamp")
	}

	_, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
		InstanceID:         instanceID,
		Resolver:           "metrics_sql",
		ResolverProperties: map[string]any{"sql": sql, "additional_time_grain": "fortnight"},
		Args:               nil,
		Claims:             &runtime.SecurityClaims{},
	})
	require.Error(t, err, "should error for an invalid time grain")
}

// TestMetricsSQLNestedDuplicatedOperands checks a filter that nests NOT IN in its own operand.
// The SQL builder writes the operand of NOT IN twice ("x NOT IN (...) OR x IS NULL"),
// so before conditions were rejected as operands, 18 levels (332 bytes) built 9 MB of SQL that took DuckDB about a minute and 4 GB to run.
func TestMetricsSQLNestedDuplicatedOperands(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")
	testruntime.RequireParseErrors(t, rt, instanceID, nil)

	resolve := func(where string) error {
		res, _, err := rt.Resolve(t.Context(), &runtime.ResolveOptions{
			InstanceID:         instanceID,
			Resolver:           "metrics_sql",
			ResolverProperties: map[string]any{"sql": "SELECT dom FROM ad_bids_metrics WHERE " + where},
			Claims:             &runtime.SecurityClaims{SkipChecks: true},
		})
		if err == nil {
			res.Close()
		}
		return err
	}

	require.NoError(t, resolve("dom NOT IN ('x')"))

	where := "dom NOT IN ('x')"
	for range 17 {
		where = "(" + where + ") NOT IN (true)"
	}
	start := time.Now()
	err := resolve(where)
	require.ErrorContains(t, err, "the left side of an IN or LIKE condition must be")
	require.Less(t, time.Since(start), 10*time.Second)
}

// TestMetricsNestedComparisonSubqueries checks a structured query, as the query_metrics_view tool sends it,
// whose filter nests subqueries that select a comparison measure.
// Such a subquery renders its where clause twice, so each level doubled the SQL: 12 levels (2.3 KB) took DuckDB 9.4 s.
func TestMetricsNestedComparisonSubqueries(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids")
	testruntime.RequireParseErrors(t, rt, instanceID, nil)

	resolve := func(depth int) error {
		where := `{"cond":{"op":"eq","exprs":[{"name":"pub"},{"val":"Yahoo"}]}}`
		for range depth {
			where = `{"cond":{"op":"in","exprs":[{"name":"pub"},{"subquery":{"dimension":{"name":"pub"},"measures":[{"name":"m1"},{"name":"m1_prev","compute":{"comparison_value":{"measure":"m1"}}}],"where":` + where + `}}]}}`
		}
		var props map[string]any
		require.NoError(t, json.Unmarshal([]byte(`{
			"metrics_view": "ad_bids_metrics",
			"dimensions": [{"name": "pub"}],
			"measures": [{"name": "m1"}],
			"time_range": {"start": "2022-02-01T00:00:00Z", "end": "2022-03-01T00:00:00Z"},
			"comparison_time_range": {"start": "2022-01-01T00:00:00Z", "end": "2022-02-01T00:00:00Z"},
			"where": `+where+`
		}`), &props))
		res, _, err := rt.Resolve(t.Context(), &runtime.ResolveOptions{
			InstanceID:         instanceID,
			Resolver:           "metrics",
			ResolverProperties: props,
			Claims:             &runtime.SecurityClaims{SkipChecks: true},
		})
		if err == nil {
			res.Close()
		}
		return err
	}

	require.NoError(t, resolve(3))

	start := time.Now()
	require.ErrorContains(t, resolve(12), "subqueries nested more than 3 levels deep are not supported")
	require.Less(t, time.Since(start), 10*time.Second)
}
