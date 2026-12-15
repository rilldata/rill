package executor_test

import (
	"testing"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

func TestDimensionFilterScope(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{Files: map[string]string{
		"facts.sql": `SELECT * FROM (VALUES
   ('delivery', 'a', '2026-10-20'::TIMESTAMP, ['old'], ['sale'], 100, 0),
   ('delivery', 'a', '2026-10-21'::TIMESTAMP, []::VARCHAR[], []::VARCHAR[], 200, 0),
   ('conversion', 'a', '2026-10-20'::TIMESTAMP, ['one'], ['sale'], 0, 3),
   ('conversion', 'a', '2026-10-20'::TIMESTAMP, ['two'], ['visit'], 0, 7),
   ('delivery', 'b', '2026-10-20'::TIMESTAMP, ['one'], ['sale'], 999, 0)
  ) AS t(row_type, advertiser, date, activity, goal, impressions, conversions)`,
		"metrics.yaml": `type: metrics_view
model: facts
timeseries: date
dimensions:
 - name: advertiser
   column: advertiser
 - name: activity
   column: activity
   unnest: true
   filter_scope: row_type = 'conversion'
 - name: goal
   column: goal
   unnest: true
   filter_scope: row_type = 'conversion'
measures:
 - name: impressions
   expression: sum(impressions)
 - name: conversions
   expression: coalesce(sum(conversions), 0)
security:
 access: true
 row_filter: advertiser = 'a'
`,
	}})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)
	predicate := func(name, op string, values ...any) map[string]any {
		return map[string]any{"cond": map[string]any{"op": op, "exprs": []any{map[string]any{"name": name}, map[string]any{"val": values}}}}
	}
	for _, tt := range []struct {
		name        string
		filters     []any
		conversions int
	}{
		{"include", []any{predicate("activity", "in", "one")}, 3},
		{"exclude", []any{predicate("activity", "nin", "one")}, 7},
		{"multiple", []any{predicate("activity", "in", "one", "two")}, 10},
		{"combined", []any{predicate("activity", "in", "one"), predicate("goal", "in", "sale")}, 3},
		{"contradictory", []any{predicate("activity", "in", "one"), predicate("goal", "in", "visit")}, 0},
		{"absent saved value", []any{predicate("activity", "in", "removed")}, 0},
		{"exclude all", []any{predicate("activity", "nin", "one", "two")}, 0},
		{"policy without shared filter", []any{predicate("activity", "in", "one")}, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			filters := append([]any{predicate("advertiser", "in", "a")}, tt.filters...)
			if tt.name == "policy without shared filter" {
				filters = tt.filters
			}
			res, _, err := rt.Resolve(t.Context(), &runtime.ResolveOptions{
				InstanceID: instanceID, Resolver: "metrics",
				ResolverProperties: map[string]any{
					"metrics_view": "metrics",
					"measures":     []map[string]any{{"name": "impressions"}, {"name": "conversions"}},
					"where":        map[string]any{"cond": map[string]any{"op": "and", "exprs": filters}},
				},
				Claims: &runtime.SecurityClaims{Permissions: runtime.AllPermissions, UserAttributes: map[string]any{"email": "viewer@example.com"}},
			})
			require.NoError(t, err)
			defer res.Close()
			row, err := res.Next()
			require.NoError(t, err)
			require.EqualValues(t, 300, row["impressions"])
			require.EqualValues(t, tt.conversions, row["conversions"])
		})
	}
}
