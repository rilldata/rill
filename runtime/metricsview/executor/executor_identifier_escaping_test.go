package executor_test

import (
	"errors"
	"io"
	"testing"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/metricsview/executor"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"

	_ "github.com/rilldata/rill/runtime/resolvers"
)

// TestComputedFieldNamesAreQuoted checks that the caller-chosen names of computed fields are quoted as literal identifiers,
// so a name with quote or backslash characters cannot end the identifier early and add SQL to the query.
// Before ClickHouse escaped backslashes, a name like `x\", (SELECT count() FROM m1) AS injected --` read past the row filter.
func TestComputedFieldNamesAreQuoted(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		TestConnectors: []string{"clickhouse"},
		Files: map[string]string{
			"rill.yaml": "olap_connector: clickhouse",
			"m1.sql": `
SELECT 'US' AS country, toDateTime('2024-01-01 10:00:00') AS ts
UNION ALL
SELECT 'DK' AS country, toDateTime('2024-01-02 10:00:00') AS ts
`,
			"mv1.yaml": `
type: metrics_view
model: m1
timeseries: ts
dimensions:
  - column: country
measures:
  - expression: count(*)
security:
  access: true
  row_filter: country = 'US'
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	names := []string{
		`x\", (SELECT count() FROM m1) AS injected --`,
		`x\", (SELECT count() FROM m1) AS injected /*`,
		`trailing\`,
		`a\"b`,
		`a\\"b`,
		`a""b`,
		`\x41\n`,
		"tab\tand\nnewline",
		"'single' `backticks`",
		"a?b",
		"$1",
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			// A measure on its own, which is the shape of query that read past the row filter.
			res, _, err := rt.Resolve(t.Context(), &runtime.ResolveOptions{
				InstanceID: instanceID,
				Resolver:   "metrics",
				ResolverProperties: map[string]any{
					"metrics_view": "mv1",
					"measures":     []map[string]any{{"name": name, "compute": map[string]any{"count": true}}},
				},
				Claims: &runtime.SecurityClaims{UserAttributes: map[string]any{"email": "viewer@example.com"}, Permissions: runtime.AllPermissions},
			})
			require.NoError(t, err)
			defer res.Close()
			row, err := res.Next()
			require.NoError(t, err)
			require.Len(t, row, 1)
			require.EqualValues(t, 1, row[name])
			_, err = res.Next()
			require.True(t, errors.Is(err, io.EOF), "expected one row, got err=%v", err)

			// A computed dimension that is also referenced in GROUP BY and ORDER BY,
			// with a where clause that adds a query argument, which clickhouse-go binds into the query text.
			res, _, err = rt.Resolve(t.Context(), &runtime.ResolveOptions{
				InstanceID: instanceID,
				Resolver:   "metrics",
				ResolverProperties: map[string]any{
					"metrics_view": "mv1",
					"dimensions":   []map[string]any{{"name": name + " day", "compute": map[string]any{"time_floor": map[string]any{"dimension": "ts", "grain": "day"}}}},
					"measures":     []map[string]any{{"name": name, "compute": map[string]any{"count": true}}},
					"where":        map[string]any{"cond": map[string]any{"op": "neq", "exprs": []any{map[string]any{"name": "country"}, map[string]any{"val": "SE"}}}},
					"sort":         []map[string]any{{"name": name + " day"}, {"name": name}},
				},
				Claims: &runtime.SecurityClaims{UserAttributes: map[string]any{"email": "viewer@example.com"}, Permissions: runtime.AllPermissions},
			})
			require.NoError(t, err)
			defer res.Close()
			row, err = res.Next()
			require.NoError(t, err)
			require.Len(t, row, 2)
			require.EqualValues(t, 1, row[name])
			require.Equal(t, "2024-01-01T00:00:00Z", row[name+" day"])
			_, err = res.Next()
			require.True(t, errors.Is(err, io.EOF), "expected one row, got err=%v", err)
		})
	}
}

// TestSearchDimensionNamesAreQuoted checks that search quotes the dimension names it labels results with for the dialect,
// since they are written into the query as string literals.
func TestSearchDimensionNamesAreQuoted(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		TestConnectors: []string{"clickhouse"},
		Files: map[string]string{
			"rill.yaml": "olap_connector: clickhouse",
			"m1.sql": `
SELECT 'US' AS country
UNION ALL
SELECT 'DK' AS country
`,
			"mv1.yaml": `
type: metrics_view
model: m1
dimensions:
  - name: country\
    column: country
  - name: it's
    column: country
measures:
  - name: count
    expression: count(*)
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	r := testruntime.GetResource(t, rt, instanceID, runtime.ResourceKindMetricsView, "mv1")
	mv := r.GetMetricsView().State.ValidSpec
	require.NotNil(t, mv)
	e, err := executor.New(t.Context(), rt, instanceID, mv, false, runtime.ResolvedSecurityOpen, 0, nil)
	require.NoError(t, err)
	defer e.Close()

	res, err := e.Search(t.Context(), &metricsview.SearchQuery{
		MetricsView: "mv1",
		Dimensions:  []string{`country\`, "it's"},
		Search:      "U",
	}, nil)
	require.NoError(t, err)
	require.ElementsMatch(t, []metricsview.SearchResult{
		{Dimension: `country\`, Value: "US"},
		{Dimension: "it's", Value: "US"},
	}, res)
}

// TestLookupNamesAreQuoted checks that the dictionary and attribute names of a ClickHouse lookup are quoted,
// since dictGet takes them as string literals.
func TestLookupNamesAreQuoted(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		TestConnectors: []string{"clickhouse"},
		Files: map[string]string{
			"rill.yaml": "olap_connector: clickhouse",
			"m1.sql": `
SELECT 'US' AS country
UNION ALL
SELECT 'DK' AS country
`,
			"dict.yaml": `
type: model
connector: clickhouse
sql: SELECT 'US' AS code, toNullable('United States') AS "it's name\\"
output:
  connector: clickhouse
  type: DICTIONARY
  table: it's_dict\
  primary_key: code
  dictionary_source_user: default
  dictionary_source_password: default
`,
			"mv1.yaml": `
type: metrics_view
model: m1
refs:
  - dict
dimensions:
  - name: country_name
    column: country
    lookup_table: it's_dict\
    lookup_key_column: code
    lookup_value_column: it's name\
measures:
  - name: count
    expression: count(*)
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 5, 0, 0)

	res, _, err := rt.Resolve(t.Context(), &runtime.ResolveOptions{
		InstanceID: instanceID,
		Resolver:   "metrics",
		ResolverProperties: map[string]any{
			"metrics_view": "mv1",
			"dimensions":   []map[string]any{{"name": "country_name"}},
			"measures":     []map[string]any{{"name": "count"}},
			"sort":         []map[string]any{{"name": "country_name"}},
		},
		Claims: &runtime.SecurityClaims{Permissions: runtime.AllPermissions},
	})
	require.NoError(t, err)
	defer res.Close()
	var names []any
	for {
		row, err := res.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		names = append(names, row["country_name"])
	}
	require.Equal(t, []any{"United States", nil}, names)
}
