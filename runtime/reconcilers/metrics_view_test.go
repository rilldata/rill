package reconcilers_test

import (
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

func TestMetricsViewTimeCaseInsensitive(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"m1.sql": `SELECT '2024-01-01T00:00:00Z'::TIMESTAMP AS TiMe, 1 AS num`,
			"mv1.yaml": `
type: metrics_view
model: m1
timeseries: TiMe
measures:
- name: num
  expression: sum(num)
explore:
  skip: true
`,
			"mv2.yaml": `
type: metrics_view
model: m1
timeseries: TiMe
dimensions:
- column: TiMe
measures:
- name: num
  expression: sum(num)
explore:
  skip: true
`,
			"mv3.yaml": `
type: metrics_view
model: m1
timeseries: time
dimensions:
- name: time
  column: TiMe
measures:
- name: num
  expression: sum(num)
explore:
  skip: true
`,
			"mv4.yaml": `
type: metrics_view
model: m1
timeseries: time
dimensions:
- column: TiMe
measures:
- name: num
  expression: sum(num)
explore:
  skip: true
`,
			"mv5.yaml": `
type: metrics_view
model: m1
timeseries: TiMe
dimensions:
- name: time
  column: TiMe
measures:
- name: num
  expression: sum(num)
explore:
  skip: true
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, id, 5, 1, 2)

	r := testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "mv1")
	require.Empty(t, r.Meta.ReconcileError)
	d := r.GetMetricsView().State.ValidSpec.Dimensions[0]
	require.Equal(t, runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME, d.Type)
	require.Equal(t, runtimev1.Type_CODE_TIMESTAMP, d.DataType.Code)

	r = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "mv2")
	require.Empty(t, r.Meta.ReconcileError)
	d = r.GetMetricsView().State.ValidSpec.Dimensions[0]
	require.Equal(t, runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME, d.Type)
	require.Equal(t, runtimev1.Type_CODE_TIMESTAMP, d.DataType.Code)

	r = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "mv3")
	require.Empty(t, r.Meta.ReconcileError)
	d = r.GetMetricsView().State.ValidSpec.Dimensions[0]
	require.Equal(t, runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME, d.Type)
	require.Equal(t, runtimev1.Type_CODE_TIMESTAMP, d.DataType.Code)

	testruntime.RequireParseErrors(t, rt, id, map[string]string{
		"/mv4.yaml": "does not match the case of time dimension",
		"/mv5.yaml": "does not match the case of time dimension",
	})
}

func TestMetricsViewTimeTypes(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"m1.sql": `SELECT '2024-01-01'::DATE AS date, '2024-01-01T00:00:00Z'::TIMESTAMP AS time, 'foo' AS str, 1 AS num`,
			"mv_none.yaml": `
type: metrics_view
model: m1
dimensions:
- column: time
- column: date
measures:
- name: num
  expression: sum(num)
explore:
  skip: true
`,
			"mv_time.yaml": `
type: metrics_view
model: m1
timeseries: time
dimensions:
- column: time
- column: date
measures:
- name: num
  expression: sum(num)
explore:
  skip: true
`,
			"mv_date.yaml": `
type: metrics_view
model: m1
timeseries: date
dimensions:
- column: time
- column: date
measures:
- name: num
  expression: sum(num)
explore:
  skip: true
`,
			"mv_time_legacy.yaml": `
type: metrics_view
model: m1
timeseries: time
dimensions:
- column: date
measures:
- name: num
  expression: sum(num)
explore:
  skip: true
`,
			"mv_date_legacy.yaml": `
type: metrics_view
model: m1
timeseries: date
dimensions:
- column: time
measures:
- name: num
  expression: sum(num)
explore:
  skip: true
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, id, 7, 0, 0)

	// Expectations
	cases := []struct {
		metricsView string
		dimension   string
		typ         runtimev1.MetricsViewSpec_DimensionType
		dataTyp     runtimev1.Type_Code
	}{
		{"mv_none", "time", runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME, runtimev1.Type_CODE_TIMESTAMP},
		{"mv_none", "date", runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL, runtimev1.Type_CODE_DATE},
		{"mv_time", "time", runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME, runtimev1.Type_CODE_TIMESTAMP},
		{"mv_time", "date", runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL, runtimev1.Type_CODE_DATE},
		{"mv_date", "time", runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME, runtimev1.Type_CODE_TIMESTAMP},
		{"mv_date", "date", runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME, runtimev1.Type_CODE_DATE},
		{"mv_time_legacy", "time", runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME, runtimev1.Type_CODE_TIMESTAMP},
		{"mv_time_legacy", "date", runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL, runtimev1.Type_CODE_DATE},
		{"mv_date_legacy", "time", runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME, runtimev1.Type_CODE_TIMESTAMP},
		{"mv_date_legacy", "date", runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME, runtimev1.Type_CODE_DATE},
	}
	for _, c := range cases {
		t.Run(c.metricsView+"_"+c.dimension, func(t *testing.T) {
			ctrl, err := rt.Controller(t.Context(), id)
			require.NoError(t, err)
			mv, err := ctrl.Get(t.Context(), &runtimev1.ResourceName{Kind: runtime.ResourceKindMetricsView, Name: c.metricsView}, false)
			require.NoError(t, err)
			validSpec := mv.GetMetricsView().State.ValidSpec
			require.NotNil(t, validSpec)

			var found bool
			for _, d := range validSpec.Dimensions {
				if d.Name == c.dimension {
					found = true
					require.Equal(t, c.typ, d.Type)
					require.Equal(t, c.dataTyp, d.DataType.Code)
				}
			}
			require.True(t, found, "dimension %s not found in metrics view %s", c.dimension, c.metricsView)
		})
	}
}

func TestMetricsViewDerivedOverrides(t *testing.T) {
	// The parent stands in for a generated file that is never edited, and the child owns presentation, security and explores.
	parent := func(dimensions string) string {
		return `
version: 1
type: metrics_view
model: orders
dimensions:` + dimensions + `
measures:
- name: revenue
  expression: sum(revenue)
  format_preset: currency_usd
security:
  access: false
  row_filter: country = 'DK'
`
	}
	withCountry := "\n- column: country\n- column: city"
	withoutCountry := "\n- column: city"

	rt, id := testruntime.NewInstance(t)
	testruntime.PutFiles(t, rt, id, map[string]string{
		"models/orders.sql":         `SELECT 'DK' AS country, 'Copenhagen' AS city, 10 AS revenue`,
		"metrics_views/orders.yaml": parent(withCountry),
		"metrics_views/sales.yaml": `
version: 1
type: metrics_view
parent: orders
dimensions:
- name: country
  display_name: Market
measures:
- name: revenue
  display_name: Net revenue
  format_d3: ",.0f"
security:
  access: true
  exclude:
  - if: "{{ not .user.admin }}"
    names: [city]
explore:
  display_name: Sales
`,
		"explores/sales_by_city.yaml": `
type: explore
metrics_view: sales
dimensions: [country, city]
measures: [revenue]
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 6, 0, 0)

	requireOverridden := func(mv *runtimev1.MetricsViewSpec) {
		require.Equal(t, "country", mv.Dimensions[0].Name)
		require.Equal(t, "Market", mv.Dimensions[0].DisplayName)
		require.Equal(t, "Net revenue", mv.Measures[0].DisplayName)
		require.Equal(t, ",.0f", mv.Measures[0].FormatD3)
		require.Empty(t, mv.Measures[0].FormatPreset)
	}
	sales := testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "sales")
	requireOverridden(sales.GetMetricsView().State.ValidSpec)
	require.Len(t, sales.GetMetricsView().State.ValidSpec.Dimensions, 2)

	// Explores on the child select from its merged fields.
	for _, name := range []string{"sales", "sales_by_city"} {
		e := testruntime.GetResource(t, rt, id, runtime.ResourceKindExplore, name).GetExplore().State.ValidSpec
		require.Equal(t, "sales", e.MetricsView, name)
		require.Equal(t, []string{"country", "city"}, e.Dimensions, name)
		require.Equal(t, []string{"revenue"}, e.Measures, name)
	}

	// Security merges as before: the child's access rule replaces the parent's, and the parent's row filter still applies.
	viewer := &runtime.SecurityClaims{UserAttributes: map[string]any{"admin": false}}
	_, access, err := rt.ApplySecurityPolicy(t.Context(), id, viewer, testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "orders"))
	require.NoError(t, err)
	require.False(t, access)
	security, err := rt.ResolveSecurity(t.Context(), id, viewer, sales)
	require.NoError(t, err)
	require.True(t, security.CanAccess())
	require.Contains(t, security.RowFilter(), "country = 'DK'")

	// The metrics view that an explore on the child serves to the viewer has the overrides and the child's field rules.
	res, access, err := rt.ApplySecurityPolicy(t.Context(), id, viewer, sales)
	require.NoError(t, err)
	require.True(t, access)
	requireOverridden(res.GetMetricsView().State.ValidSpec)
	require.Len(t, res.GetMetricsView().State.ValidSpec.Dimensions, 1)
	res, access, err = rt.ApplySecurityPolicy(t.Context(), id, viewer, testruntime.GetResource(t, rt, id, runtime.ResourceKindExplore, "sales_by_city"))
	require.NoError(t, err)
	require.True(t, access)
	require.Equal(t, []string{"country"}, res.GetExplore().State.ValidSpec.Dimensions)

	// When the parent drops an overridden field, the child fails to reconcile with an error that names it.
	testruntime.PutFiles(t, rt, id, map[string]string{"metrics_views/orders.yaml": parent(withoutCountry)})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 6, 3, 0)
	sales = testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "sales")
	require.Contains(t, sales.Meta.ReconcileError, `dimension "country" is overridden, but parent metrics view "orders" has no dimension with that name`)
	require.Nil(t, sales.GetMetricsView().State.ValidSpec)

	// It recovers when the parent brings the field back.
	testruntime.PutFiles(t, rt, id, map[string]string{"metrics_views/orders.yaml": parent(withCountry)})
	testruntime.ReconcileParserAndWait(t, rt, id)
	testruntime.RequireReconcileState(t, rt, id, 6, 0, 0)
	requireOverridden(testruntime.GetResource(t, rt, id, runtime.ResourceKindMetricsView, "sales").GetMetricsView().State.ValidSpec)
}
