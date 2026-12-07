package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/canvas"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestResolveCanvas(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			// Model
			"m1.sql": `
SELECT 'US' AS country
`,
			"m2.sql": `
SELECT 'PA' AS state
`,
			// Metrics view
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
`,
			// Metrics view
			"mv2.yaml": `
type: metrics_view
version: 1
model: m2
dimensions:
- column: state
measures:
- name: count
  expression: COUNT(*)
`,
			// Canvas
			"c1.yaml": `
type: canvas
rows:
- items:
  - kpi:
      metrics_view: mv1
      measure: count
  - kpi:
      metrics_view: mv1
      measure: count
      foo: "{{ .args.foo }}"
      bar: "{{ .user.name }}"
  - custom_chart:
      metrics_sql: "SELECT state FROM mv2 WHERE state = 'PA'"
`,
		},
		Variables: map[string]string{
			"bar": "bar",
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 9, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	res, err := server.ResolveCanvas(testCtx(), &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "c1",
		Args: must(structpb.NewStruct(map[string]any{
			"foo": "foo",
		})),
	})
	require.NoError(t, err)

	// Check canvas is valid
	require.Equal(t, "c1", res.Canvas.Meta.Name.Name)
	require.NotNil(t, res.Canvas.GetCanvas().State.ValidSpec)

	require.Len(t, res.ResolvedComponents, 3)
	comp0Props := res.ResolvedComponents["c1--component-0-0"].GetComponent().State.ValidSpec.RendererProperties.AsMap()
	require.Len(t, comp0Props, 2)
	require.Equal(t, "mv1", comp0Props["metrics_view"])
	require.Equal(t, "count", comp0Props["measure"])
	comp1Props := res.ResolvedComponents["c1--component-0-1"].GetComponent().State.ValidSpec.RendererProperties.AsMap()
	require.Len(t, comp1Props, 4)
	require.Equal(t, "mv1", comp1Props["metrics_view"])
	// Templates should NOT be resolved - canvas returns raw templates
	require.Equal(t, "{{ .args.foo }}", comp1Props["foo"])
	require.Equal(t, "{{ .user.name }}", comp1Props["bar"])

	// Check referenced metrics views
	require.Len(t, res.ReferencedMetricsViews, 2)
	require.Equal(t, "m1", res.ReferencedMetricsViews["mv1"].GetMetricsView().State.ValidSpec.Model)
	require.Equal(t, "m2", res.ReferencedMetricsViews["mv2"].GetMetricsView().State.ValidSpec.Model)
}

func TestResolveCanvasWithInvalidSQL(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS country`,
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
`,
			"c_invalid.yaml": `
type: canvas
rows:
- items:
  - kpi:
      metrics_view: mv1
      measure: count
  - custom_chart:
      metrics_sql: "INVALID SQL SYNTAX HERE"
  - custom_chart:
      metrics_sql: "SELECT * FROM nonexistent_mv"
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 7, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	res, err := server.ResolveCanvas(testCtx(), &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "c_invalid",
	})

	// Should still resolve components and their metrics views
	require.Len(t, res.ResolvedComponents, 3, "All components should be resolved even with invalid SQL")
	require.Len(t, res.ReferencedMetricsViews, 1, "Should only include mv1 from valid component")
	require.Contains(t, res.ReferencedMetricsViews, "mv1")
}

func TestResolveCanvasWithTemplatedSQL(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS country`,
			"m2.sql":    `SELECT 'CA' AS country`,
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
`,
			"mv2.yaml": `
type: metrics_view
version: 1
model: m2
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
`,
			"c_templated.yaml": `
type: canvas
rows:
- items:
  - custom_chart:
      metrics_sql: "SELECT country FROM {{ .args.metrics_view_name }}"
  - custom_chart:
      metrics_sql: "SELECT country FROM {{ .args.other_metrics_view }}"
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 8, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	res, err := server.ResolveCanvas(testCtx(), &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "c_templated",
		Args: must(structpb.NewStruct(map[string]any{
			"metrics_view_name": "mv1",
		})),
	})
	require.NoError(t, err)

	// Templates are NOT resolved by ResolveCanvas anymore - that's the job of ResolveTemplatedString
	// Canvas should still track referenced metrics views by parsing the SQL
	// Note: Template parsing for metrics view tracking happens at a later stage,
	// so templates won't be detected until resolved
	require.Len(t, res.ResolvedComponents, 2)

	// Verify templates are preserved as-is (not resolved)
	comp0Props := res.ResolvedComponents["c_templated--component-0-0"].GetComponent().State.ValidSpec.RendererProperties.AsMap()
	require.Equal(t, "SELECT country FROM {{ .args.metrics_view_name }}", comp0Props["metrics_sql"])
	comp1Props := res.ResolvedComponents["c_templated--component-0-1"].GetComponent().State.ValidSpec.RendererProperties.AsMap()
	require.Equal(t, "SELECT country FROM {{ .args.other_metrics_view }}", comp1Props["metrics_sql"])
}

func TestResolveCanvasWithEmptyCanvas(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"c_empty.yaml": `
type: canvas
rows: []
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 2, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	res, err := server.ResolveCanvas(testCtx(), &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "c_empty",
	})
	require.NoError(t, err)

	require.Equal(t, "c_empty", res.Canvas.Meta.Name.Name)
	require.Len(t, res.ResolvedComponents, 0)
	require.Len(t, res.ReferencedMetricsViews, 0)
}

func TestResolveCanvasWithMultipleMetricsViewsReferences(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS country`,
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
`,
			"c_duplicate.yaml": `
type: canvas
rows:
- items:
  - kpi:
      metrics_view: mv1
      measure: count
  - kpi:
      metrics_view: mv1
      measure: count
  - custom_chart:
      metrics_sql: "SELECT country FROM mv1"
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 7, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	res, err := server.ResolveCanvas(testCtx(), &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "c_duplicate",
	})
	require.NoError(t, err)

	require.Len(t, res.ReferencedMetricsViews, 1)
	require.Contains(t, res.ReferencedMetricsViews, "mv1")
	require.Len(t, res.ResolvedComponents, 3)
}

func TestResolveCanvasWithMetricsSQL(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS country, 100 AS revenue`,
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- expression: COUNT(*)
  name: total_records
- expression: SUM(revenue)
  name: total_revenue
`,
			"c_complex.yaml": `
type: canvas
rows:
- items:
  - custom_chart:
      metrics_sql: "SELECT country, total_revenue FROM mv1 WHERE country = 'US'"
  - custom_chart:
      metrics_sql: "SELECT COUNT(*) as count FROM mv1 GROUP BY country HAVING count > 5"
  - custom_chart:
      metrics_sql: "SELECT country FROM mv1 ORDER BY total_revenue DESC LIMIT 10"
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 7, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	res, err := server.ResolveCanvas(testCtx(), &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "c_complex",
	})
	require.NoError(t, err)

	require.Len(t, res.ReferencedMetricsViews, 1)
	require.Contains(t, res.ReferencedMetricsViews, "mv1")
	require.Len(t, res.ResolvedComponents, 3)

	comp0Props := res.ResolvedComponents["c_complex--component-0-0"].GetComponent().State.ValidSpec.RendererProperties.AsMap()
	require.Equal(t, "SELECT country, total_revenue FROM mv1 WHERE country = 'US'", comp0Props["metrics_sql"])
}

func TestResolveCanvasWithSecurity(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			// Model
			"m1.sql": `SELECT 'US' AS country, 1 AS value`,
			// Metrics view
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
- name: sum
  expression: SUM(value)

security:
  access: "'{{ .user.domain }}' = 'rilldata.com'"
  exclude:
  - if: true
    names: [sum]
`,
			// Canvas
			"c1.yaml": `
type: canvas
rows:
- items:
  - kpi:
      metrics_view: mv1
      measure: count

security:
  access: '{{ .user.admin }}'
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 5, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	// Check with open access.
	ctx := auth.WithClaims(context.Background(), &runtime.SecurityClaims{SkipChecks: true})
	res, err := server.ResolveCanvas(ctx, &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "c1",
	})
	require.NoError(t, err)
	require.NotNil(t, res.Canvas)
	require.Len(t, res.ResolvedComponents, 1)
	require.Len(t, res.ReferencedMetricsViews, 1)
	require.Len(t, res.ReferencedMetricsViews["mv1"].GetMetricsView().State.ValidSpec.Measures, 2)

	// Check when doesn't have access to the canvas.
	claims := &runtime.SecurityClaims{
		UserAttributes: map[string]any{"admin": false, "domain": "rilldata.com"},
		Permissions:    []runtime.Permission{runtime.ReadAPI},
	}
	ctx = auth.WithClaims(context.Background(), claims)
	res, err = server.ResolveCanvas(ctx, &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "c1",
	})
	require.ErrorIs(t, err, runtime.ErrForbidden)

	// Check metrics view column-level security.
	// The 'sum' measure should be excluded.
	claims = &runtime.SecurityClaims{
		UserAttributes: map[string]any{"admin": true, "domain": "rilldata.com"},
		Permissions:    []runtime.Permission{runtime.ReadAPI},
	}
	ctx = auth.WithClaims(context.Background(), claims)
	res, err = server.ResolveCanvas(ctx, &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "c1",
	})
	require.NoError(t, err)
	require.NotNil(t, res.Canvas)
	require.Len(t, res.ResolvedComponents, 1)
	require.Len(t, res.ReferencedMetricsViews, 1)
	require.Len(t, res.ReferencedMetricsViews["mv1"].GetMetricsView().State.ValidSpec.Measures, 1)
	require.Equal(t, res.ReferencedMetricsViews["mv1"].GetMetricsView().State.ValidSpec.Measures[0].Name, "count")

	// Check metrics view access security.
	// Should have access to the canvas, but not the metrics view, so its component and the row it was in are removed.
	claims = &runtime.SecurityClaims{
		UserAttributes: map[string]any{"admin": true, "domain": "notrilldata.com"},
		Permissions:    []runtime.Permission{runtime.ReadAPI},
	}
	ctx = auth.WithClaims(context.Background(), claims)
	res, err = server.ResolveCanvas(ctx, &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "c1",
	})
	require.NoError(t, err)
	require.NotNil(t, res.Canvas)
	require.Len(t, res.ResolvedComponents, 0)
	require.Len(t, res.ReferencedMetricsViews, 0)
	require.Len(t, res.Canvas.GetCanvas().State.ValidSpec.Rows, 0)
}

func TestResolveCanvasPrunesInaccessibleContent(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT '2025-01-01T00:00:00Z'::TIMESTAMP AS order_date, 'US' AS region, 'acme' AS customer_name, 10 AS revenue, 3 AS cost`,
			"m2.sql":    `SELECT 'ops' AS cost_center, 3 AS cost`,
			"m3.sql":    `SELECT 'won' AS stage, 100 AS value`,
			"orders.yaml": `
type: metrics_view
version: 1
model: m1
timeseries: order_date
dimensions:
- column: region
- column: customer_name
measures:
- name: total_revenue
  expression: SUM(revenue)
- name: order_count
  expression: COUNT(*)
- name: gross_margin
  expression: (SUM(revenue) - SUM(cost)) / SUM(revenue)
security:
  access: true
  exclude:
  - if: 'NOT {{ has "finance" .user.groups }}'
    names: [gross_margin, customer_name]
`,
			"costs.yaml": `
type: metrics_view
version: 1
model: m2
dimensions:
- column: cost_center
measures:
- name: total_cost
  expression: SUM(cost)
security:
  access: '{{ .user.admin }}'
`,
			"pipeline.yaml": `
type: metrics_view
version: 1
model: m3
dimensions:
- column: stage
measures:
- name: pipeline_value
  expression: SUM(value)
security:
  access: '{{ has "sales" .user.groups }}'
`,
			"c1.yaml": `
type: canvas
rows:
- items:
  - width: 8
    line_chart:
      metrics_view: orders
      x: {field: order_date, type: temporal}
      y: {field: gross_margin, type: quantitative}
  - width: 4
    table:
      metrics_view: costs
      columns: [cost_center, total_cost]
- items:
  - pivot:
      metrics_view: orders
      row_dimensions: [region]
      measures: [total_revenue, order_count, gross_margin]
      sort_by: gross_margin
  - kpi_grid:
      metrics_view: orders
      measures: [total_revenue]
- name: deep_dives
  tabs:
  - label: Pipeline
    rows:
    - items:
      - kpi:
          metrics_view: pipeline
          measure: pipeline_value
  - label: Overview
    rows:
    - items:
      - kpi_grid:
          metrics_view: orders
          measures: [order_count]
- items:
  - custom_chart:
      metrics_sql: "SELECT stage, pipeline_value FROM pipeline"
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 15, 0, 0)

	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	viewer := []runtime.Permission{runtime.ReadAPI}
	editor := []runtime.Permission{runtime.ReadAPI, runtime.EditRepo}
	resolveAs := func(attrs map[string]any, perms []runtime.Permission, req *runtimev1.ResolveCanvasRequest) (*runtimev1.ResolveCanvasResponse, error) {
		ctx := auth.WithClaims(context.Background(), &runtime.SecurityClaims{
			UserAttributes: attrs,
			Permissions:    perms,
		})
		req.InstanceId = instanceID
		req.Canvas = "c1"
		return srv.ResolveCanvas(ctx, req)
	}
	resolve := func(attrs map[string]any, unsafe bool) *runtimev1.ResolveCanvasResponse {
		perms := viewer
		if unsafe {
			perms = editor
		}
		res, err := resolveAs(attrs, perms, &runtimev1.ResolveCanvasRequest{Unsafe: unsafe})
		require.NoError(t, err)
		return res
	}

	// A viewer with access to everything sees the whole canvas.
	res := resolve(map[string]any{"admin": true, "groups": []any{"finance", "sales"}}, false)
	require.Len(t, res.ResolvedComponents, 7)
	require.Len(t, res.ReferencedMetricsViews, 3)
	require.Len(t, res.Canvas.GetCanvas().State.ValidSpec.Rows, 4)

	// A viewer outside finance, sales and admins only sees what they can query.
	res = resolve(map[string]any{"admin": false, "groups": []any{}}, false)
	rows := res.Canvas.GetCanvas().State.ValidSpec.Rows
	require.Len(t, rows, 2)

	// The first row lost the margin chart (restricted y field) and the cost table (inaccessible metrics view), so it's gone.
	// The pivot lost its restricted measure and the sort on it.
	pivot := rows[0].Items[0].Component
	pivotProps := res.ResolvedComponents[pivot].GetComponent().State.ValidSpec.RendererProperties.AsMap()
	require.Equal(t, []any{"total_revenue", "order_count"}, pivotProps["measures"])
	require.NotContains(t, pivotProps, "sort_by")

	// The tab group lost its Pipeline tab (inaccessible metrics view); the custom chart's metrics_sql targets a forbidden metrics view.
	group := rows[1].GetTabGroup()
	require.Len(t, group.Tabs, 1)
	require.Equal(t, "Overview", group.Tabs[0].DisplayName)

	require.Len(t, res.ResolvedComponents, 3)
	require.Len(t, res.ReferencedMetricsViews, 1)
	require.Contains(t, res.ReferencedMetricsViews, "orders")
	for _, ref := range res.Canvas.Meta.Refs {
		if ref.Kind == runtime.ResourceKindComponent {
			require.Contains(t, res.ResolvedComponents, ref.Name)
		}
	}

	// A token without an 'admin' attribute (e.g. an embed) can't evaluate the costs policy.
	// The cost table is removed instead of the whole canvas failing, and the margin chart keeps its width (the frontend widens it to fill the row).
	res = resolve(map[string]any{"groups": []any{"finance"}}, false)
	rows = res.Canvas.GetCanvas().State.ValidSpec.Rows
	require.Len(t, rows[0].Items, 1)
	require.Equal(t, uint32(8), rows[0].Items[0].GetWidth())
	require.NotContains(t, res.ReferencedMetricsViews, "costs")

	// The visual editor gets the full canvas, because it maps components back to their YAML positions.
	// Older editors only send unsafe, which includes hidden content for callers who may edit the project.
	restricted := map[string]any{"admin": false, "groups": []any{}}
	res = resolve(restricted, true)
	require.Len(t, res.ResolvedComponents, 7)
	require.Len(t, res.Canvas.GetCanvas().State.ValidSpec.Rows, 4)

	// A viewer who sends unsafe still gets the pruned canvas.
	res, err = resolveAs(restricted, viewer, &runtimev1.ResolveCanvasRequest{Unsafe: true})
	require.NoError(t, err)
	require.Len(t, res.ResolvedComponents, 3)

	// include_hidden requires permission to edit the canvas.
	_, err = resolveAs(restricted, viewer, &runtimev1.ResolveCanvasRequest{IncludeHidden: true})
	require.ErrorIs(t, err, runtime.ErrForbidden)

	// With permission, it returns the full canvas and the paths of the content the caller can't query.
	res, err = resolveAs(restricted, editor, &runtimev1.ResolveCanvasRequest{IncludeHidden: true})
	require.NoError(t, err)
	require.Len(t, res.ResolvedComponents, 7)
	require.Len(t, res.Canvas.GetCanvas().State.ValidSpec.Rows, 4)
	require.ElementsMatch(t, []string{
		"rows.0.items.0",               // margin chart: restricted y field
		"rows.0.items.1",               // cost table: inaccessible metrics view
		"rows.2.tabs.0.rows.0.items.0", // pipeline KPI: inaccessible metrics view
		"rows.3.items.0",               // custom chart: metrics_sql on a forbidden metrics view
	}, res.HiddenPaths)
}

func TestCanvasAndTemplatedString(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"model.sql": `
SELECT 'US' AS country, 100 AS revenue
UNION ALL
SELECT 'UK' AS country, 200 AS revenue
`,
			"mv.yaml": `
type: metrics_view
version: 1
model: model
dimensions:
- column: country
measures:
- name: total_revenue
  expression: SUM(revenue)
`,
			"canvas.yaml": `
type: canvas
rows:
- items:
  - markdown:
      content: The total is {{ metrics_sql "SELECT total_revenue FROM mv WHERE country = 'US'" }}
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 5, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	ctx := auth.WithClaims(context.Background(), &runtime.SecurityClaims{
		SkipChecks: true,
	})

	// Step 1: Get canvas with unresolved templates
	canvasRes, err := server.ResolveCanvas(ctx, &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "canvas",
	})
	require.NoError(t, err)
	require.Len(t, canvasRes.ResolvedComponents, 1)

	// Verify component has unresolved templates
	comp := canvasRes.ResolvedComponents["canvas--component-0-0"]
	props := comp.GetComponent().State.ValidSpec.RendererProperties.AsMap()
	require.Contains(t, props["content"], "{{ metrics_sql ")

	// Use ResolveTemplatedString to resolve the content
	titleRes, err := server.ResolveTemplatedString(ctx, &runtimev1.ResolveTemplatedStringRequest{
		InstanceId: instanceID,
		Body:       props["content"].(string),
	})
	require.NoError(t, err)
	require.Equal(t, "The total is 100", titleRes.Body)

	// Step 4: Get formatted value using format tokens
	formatRes, err := server.ResolveTemplatedString(ctx, &runtimev1.ResolveTemplatedStringRequest{
		InstanceId:      instanceID,
		Body:            props["content"].(string),
		UseFormatTokens: true,
	})
	require.NoError(t, err)
	require.Contains(t, formatRes.Body, "__RILL__FORMAT__")
	require.Contains(t, formatRes.Body, "mv")
	require.Contains(t, formatRes.Body, "total_revenue")
}

// TestResolveCanvasWithMarkdownMetricsViews checks that the metrics views queried in Markdown content are on the canvas,
// so its filter bar and time range apply to them, on a Markdown-only canvas and on a canvas with other components.
func TestResolveCanvasWithMarkdownMetricsViews(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml":   "",
			"sales.sql":   `SELECT TIMESTAMP '2026-01-01' AS ts, 'Alex' AS rep, 'West' AS region, 100 AS revenue`,
			"targets.sql": `SELECT 'West' AS region, 500 AS target`,
			"sales_mv.yaml": `
type: metrics_view
version: 1
model: sales
timeseries: ts
dimensions:
- column: rep
- column: region
measures:
- name: revenue
  expression: SUM(revenue)
- name: deals
  expression: COUNT(*)
security:
  access: true
  exclude:
  - if: "'{{ .user.admin }}' != 'true'"
    names: [deals]
`,
			"targets_mv.yaml": `
type: metrics_view
version: 1
model: targets
dimensions:
- column: region
measures:
- name: target
  expression: SUM(target)
`,
			"restricted_mv.yaml": `
type: metrics_view
version: 1
model: targets
dimensions:
- column: region
measures:
- name: target
  expression: SUM(target)
security:
  access: "{{ .user.admin }}"
`,
			"broken_mv.yaml": `
type: metrics_view
version: 1
model: missing_model
measures:
- name: total
  expression: COUNT(*)
`,
			// The filter settings name a dimension and a metrics view that only Markdown queries, so the canvas only reconciles if the parser links them.
			// The second query only runs for admins, and the third one is built for each viewer.
			// The queries on a missing and an invalid metrics view only run in a branch no viewer here enters, so they don't invalidate the component.
			"scorecard.yaml": `
type: canvas
filters:
  pinned: [rep]
  required: [rep]
  single_select: [rep]
defaults:
  filters:
    sales_mv: "region = 'West'"
rows:
- items:
  - markdown:
      content: |
        Revenue {{ metrics_sql "SELECT revenue FROM sales_mv" }}
        {{ if .user.admin }}Target {{ metrics_sql "SELECT target FROM restricted_mv" }}{{ end }}
        {{ range metrics_sql_rows (printf "SELECT region, target FROM %s" .user.target_metrics_view) }}{{ .region }}{{ end }}
        {{ if .user.legacy }}{{ metrics_sql "SELECT total FROM missing_mv" }} {{ metrics_sql "SELECT total FROM broken_mv" }}{{ end }}
`,
			// Weeks start on Sunday, unlike in the other metrics views.
			"weekly_mv.yaml": `
type: metrics_view
version: 1
model: sales
timeseries: ts
first_day_of_week: 7
measures:
- name: revenue
  expression: SUM(revenue)
`,
			// The KPI, the Markdown query and the default filter spell sales_mv in different cases, since metrics view names are case-insensitive.
			// Only Markdown queries weekly_mv, so its different week start doesn't fail the canvas.
			"mixed.yaml": `
type: canvas
filters:
  required: [rep]
defaults:
  filters:
    Sales_Mv: "region = 'West'"
rows:
- items:
  - kpi:
      metrics_view: targets_mv
      measure: target
  - kpi:
      metrics_view: Sales_MV
      measure: revenue
  - markdown:
      content: |
        Revenue {{ metrics_sql "SELECT revenue FROM SALES_MV" }}
        {{ if .user.admin }}{{ metrics_sql "SELECT revenue FROM weekly_mv" }}{{ end }}
`,
		},
	})
	// Only broken_mv has an error.
	testruntime.RequireReconcileState(t, rt, instanceID, 14, 1, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	resolve := func(canvas string, attrs map[string]any, rules ...*runtimev1.SecurityRule) *runtimev1.ResolveCanvasResponse {
		claims := &runtime.SecurityClaims{UserAttributes: attrs, Permissions: []runtime.Permission{runtime.ReadAPI}, AdditionalRules: rules}
		res, err := server.ResolveCanvas(auth.WithClaims(context.Background(), claims), &runtimev1.ResolveCanvasRequest{
			InstanceId: instanceID,
			Canvas:     canvas,
		})
		require.NoError(t, err)
		return res
	}
	measures := func(res *runtimev1.ResolveCanvasResponse, mv string) []string {
		var names []string
		for _, m := range res.ReferencedMetricsViews[mv].GetMetricsView().State.ValidSpec.Measures {
			names = append(names, m.Name)
		}
		return names
	}

	// An admin gets the metrics views of the three queries on valid metrics views.
	res := resolve("scorecard", map[string]any{"admin": true, "target_metrics_view": "targets_mv"})
	require.ElementsMatch(t, []string{"sales_mv", "restricted_mv", "targets_mv"}, slices.Collect(maps.Keys(res.ReferencedMetricsViews)))
	require.NotNil(t, res.ResolvedComponents["scorecard--component-0-0"].GetComponent().State.ValidSpec)
	require.Equal(t, []string{"revenue", "deals"}, measures(res, "sales_mv"))

	// Other viewers get the metrics views they can access, with their security applied, and the Markdown component stays.
	res = resolve("scorecard", map[string]any{"admin": false, "target_metrics_view": "targets_mv"})
	require.ElementsMatch(t, []string{"sales_mv", "targets_mv"}, slices.Collect(maps.Keys(res.ReferencedMetricsViews)))
	require.Equal(t, []string{"revenue"}, measures(res, "sales_mv"))
	require.Len(t, res.ResolvedComponents, 1)
	require.Contains(t, res.Canvas.GetCanvas().State.ValidSpec.DefaultPreset.FilterExpr, "sales_mv")

	// Claims that can only access the canvas, like a public link's, get the metrics views its Markdown queries for them, including the built query's.
	link := &runtimev1.SecurityRule{Rule: &runtimev1.SecurityRule_TransitiveAccess{TransitiveAccess: &runtimev1.SecurityRuleTransitiveAccess{
		Resource: &runtimev1.ResourceName{Kind: runtime.ResourceKindCanvas, Name: "scorecard"},
	}}}
	res = resolve("scorecard", map[string]any{"admin": false, "target_metrics_view": "targets_mv"}, link)
	require.ElementsMatch(t, []string{"sales_mv", "targets_mv"}, slices.Collect(maps.Keys(res.ReferencedMetricsViews)))
	res = resolve("scorecard", map[string]any{"admin": true, "target_metrics_view": "targets_mv"}, link)
	require.ElementsMatch(t, []string{"sales_mv", "restricted_mv", "targets_mv"}, slices.Collect(maps.Keys(res.ReferencedMetricsViews)))

	// On a canvas with other components, the metrics views that only Markdown queries are on the canvas too, by their resource names.
	// The KPI keeps its own spelling, and the default filter applies to both spellings.
	res = resolve("mixed", map[string]any{"admin": true})
	require.ElementsMatch(t, []string{"targets_mv", "Sales_MV", "sales_mv", "weekly_mv"}, slices.Collect(maps.Keys(res.ReferencedMetricsViews)))
	require.ElementsMatch(t, []string{"Sales_MV", "sales_mv"}, slices.Collect(maps.Keys(res.Canvas.GetCanvas().State.ValidSpec.DefaultPreset.FilterExpr)))

	// The editor also gets the default filter under its key as written, which it saves back to the YAML.
	res, err = server.ResolveCanvas(testCtx(), &runtimev1.ResolveCanvasRequest{InstanceId: instanceID, Canvas: "mixed", IncludeHidden: true})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"Sales_Mv", "Sales_MV", "sales_mv"}, slices.Collect(maps.Keys(res.Canvas.GetCanvas().State.ValidSpec.DefaultPreset.FilterExpr)))
}

func TestCanvasWithKPIGridAndMarkdown(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"bids.sql": `
SELECT 
  DATE '2025-11-04' AS timestamp,
  100 AS total_bids,
  50 AS winning_bids
UNION ALL
SELECT 
  DATE '2025-11-05' AS timestamp,
  150 AS total_bids,
  75 AS winning_bids
UNION ALL
SELECT 
  DATE '2025-11-06' AS timestamp,
  200 AS total_bids,
  100 AS winning_bids
`,
			"bids_metrics.yaml": `
type: metrics_view
version: 1
model: bids
timeseries: timestamp
dimensions:
- column: timestamp
  name: timestamp
measures:
- name: total_bids
  expression: SUM(total_bids)
- name: winning_bids
  expression: SUM(winning_bids)
`,
			"canvas.yaml": `
type: canvas
display_name: "Canvas Dashboard"
defaults:
  time_range: PT24H
  comparison_mode: time
rows:
  - items:
      - kpi_grid:
          comparison:
            - delta
            - percent_change
          metrics_view: bids_metrics
          measures:
            - total_bids
        width: 12
    height: 40px
  - items:
      - markdown:
          alignment:
            horizontal: left
            vertical: middle
          apply_formatting: true
          content: 'This is a cool metric: {{ metrics_sql "select total_bids from bids_metrics" }}'
          description: ""
          title: ""
        width: 12
    height: 40px
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 6, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	ctx := testCtx()

	// Step 1: Resolve the canvas
	canvasRes, err := server.ResolveCanvas(ctx, &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "canvas",
	})
	require.NoError(t, err)
	require.NotNil(t, canvasRes.Canvas)
	require.Equal(t, "canvas", canvasRes.Canvas.Meta.Name.Name)
	require.NotNil(t, canvasRes.Canvas.GetCanvas().State.ValidSpec)

	// Verify we have both components
	require.Len(t, canvasRes.ResolvedComponents, 2)
	require.Contains(t, canvasRes.ResolvedComponents, "canvas--component-0-0") // KPI grid
	require.Contains(t, canvasRes.ResolvedComponents, "canvas--component-1-0") // Markdown

	// Verify the KPI grid component
	kpiGrid := canvasRes.ResolvedComponents["canvas--component-0-0"]
	kpiGridProps := kpiGrid.GetComponent().State.ValidSpec.RendererProperties.AsMap()
	require.Equal(t, "bids_metrics", kpiGridProps["metrics_view"])
	require.Equal(t, []any{"total_bids"}, kpiGridProps["measures"])
	require.Equal(t, []any{"delta", "percent_change"}, kpiGridProps["comparison"])

	// Verify the markdown component (templates should NOT be resolved by ResolveCanvas)
	markdown := canvasRes.ResolvedComponents["canvas--component-1-0"]
	markdownProps := markdown.GetComponent().State.ValidSpec.RendererProperties.AsMap()
	require.Equal(t, "This is a cool metric: {{ metrics_sql \"select total_bids from bids_metrics\" }}", markdownProps["content"])

	// Verify referenced metrics views
	require.Len(t, canvasRes.ReferencedMetricsViews, 1)
	require.Contains(t, canvasRes.ReferencedMetricsViews, "bids_metrics")
	require.Equal(t, "bids", canvasRes.ReferencedMetricsViews["bids_metrics"].GetMetricsView().State.ValidSpec.Model)

	// Step 2: Resolve markdown template WITHOUT additional time range
	// This should return the total across all data
	markdownResNoFilter, err := server.ResolveTemplatedString(ctx, &runtimev1.ResolveTemplatedStringRequest{
		InstanceId: instanceID,
		Body:       markdownProps["content"].(string),
	})
	require.NoError(t, err)
	require.Equal(t, "This is a cool metric: 450", markdownResNoFilter.Body)

	// Step 3: Test with a WHERE clause to verify additional time range works
	// Note: Simple SELECT without WHERE doesn't auto-apply time filtering
	// The metrics SQL needs explicit time filtering for time ranges to work
	bodyWithTimeFilter := `Total for period: {{ metrics_sql "select total_bids from bids_metrics where timestamp >= '2025-11-04' and timestamp < '2025-11-06'" }}`

	markdownResWithExplicitTime, err := server.ResolveTemplatedString(ctx, &runtimev1.ResolveTemplatedStringRequest{
		InstanceId: instanceID,
		Body:       bodyWithTimeFilter,
	})
	require.NoError(t, err)
	// Should include data from 2025-11-04 and 2025-11-05 (100 + 150 = 250 bids)
	require.Equal(t, "Total for period: 250", markdownResWithExplicitTime.Body)

	// Step 4: Resolve with format tokens enabled
	markdownResFormatted, err := server.ResolveTemplatedString(ctx, &runtimev1.ResolveTemplatedStringRequest{
		InstanceId:      instanceID,
		Body:            markdownProps["content"].(string),
		UseFormatTokens: true,
	})
	require.NoError(t, err)
	require.Contains(t, markdownResFormatted.Body, "__RILL__FORMAT__")
	require.Contains(t, markdownResFormatted.Body, "bids_metrics")
	require.Contains(t, markdownResFormatted.Body, "total_bids")
	require.Contains(t, markdownResFormatted.Body, "450")

	// Step 5: Verify multiple metrics_sql calls in one template
	multiMetricBody := `Total: {{ metrics_sql "select total_bids from bids_metrics" }}, Winning: {{ metrics_sql "select winning_bids from bids_metrics" }}`
	multiMetricRes, err := server.ResolveTemplatedString(ctx, &runtimev1.ResolveTemplatedStringRequest{
		InstanceId: instanceID,
		Body:       multiMetricBody,
	})
	require.NoError(t, err)
	require.Equal(t, "Total: 450, Winning: 225", multiMetricRes.Body)
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestResolveCanvasConditions(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS region, 10 AS revenue`,
			"m2.sql":    `SELECT 'ops' AS cost_center, 3 AS cost`,
			"orders.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: region
measures:
- name: total_revenue
  expression: SUM(revenue)
- name: order_count
  expression: COUNT(*)
`,
			"costs.yaml": `
type: metrics_view
version: 1
model: m2
dimensions:
- column: cost_center
measures:
- name: total_cost
  expression: SUM(cost)
`,
			"c1.yaml": `
type: canvas
rows:
- items:
  - kpi_grid:
      metrics_view: orders
      measures: [total_revenue]
- if: '{{ has "finance" .user.groups }}'
  items:
  - width: 8
    kpi:
      metrics_view: orders
      measure: total_revenue
  - width: 4
    if: '{{ .user.admin }}'
    table:
      metrics_view: costs
      columns: [cost_center, total_cost]
- items:
  - width: 6
    kpi:
      metrics_view: orders
      measure: order_count
  - width: 6
    if: "'{{ .user.domain }}' = 'acme.com'"
    leaderboard:
      metrics_view: orders
      dimensions: [region]
      measures: [total_revenue]
- name: deep_dives
  tabs:
  - label: Pipeline
    if: '{{ has "sales" .user.groups }}'
    rows:
    - items:
      - kpi:
          metrics_view: orders
          measure: total_revenue
  - label: Cohorts
    if: '{{ eq .user.plan "premium" }}'
    rows:
    - items:
      - kpi:
          metrics_view: orders
          measure: order_count
- name: sales_story
  if: '{{ has "sales" .user.groups }}'
  rows:
  - items:
    - kpi:
        metrics_view: orders
        measure: order_count
  - items:
    - width: 6
      kpi:
        metrics_view: orders
        measure: total_revenue
    - width: 6
      if: '{{ .user.admin }}'
      table:
        metrics_view: costs
        columns: [cost_center, total_cost]
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 16, 0, 0)

	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	priya := map[string]any{"domain": "acme.com", "groups": []any{"finance"}, "admin": false}
	sam := map[string]any{"domain": "acme.com", "groups": []any{"sales"}, "admin": false}
	tenant := map[string]any{"plan": "premium", "tenant_id": "t_42", "embed": true}
	financeAdmin := map[string]any{"domain": "acme.com", "groups": []any{"finance"}, "admin": true}

	viewerCtx := func(attrs map[string]any, rules ...*runtimev1.SecurityRule) context.Context {
		return auth.WithClaims(context.Background(), &runtime.SecurityClaims{
			UserAttributes:  attrs,
			Permissions:     []runtime.Permission{runtime.ReadAPI, runtime.ReadObjects},
			AdditionalRules: rules,
		})
	}

	// layout lists the components on each row (or "tabs:" and the visible tab names for a tab group, or "container:" and the layout of its rows), with their widths.
	var layout func(rows []*runtimev1.CanvasRow) []string
	layout = func(rows []*runtimev1.CanvasRow) []string {
		var res []string
		for _, row := range rows {
			if tg := row.GetTabGroup(); tg != nil {
				line := "tabs:"
				for _, tab := range tg.Tabs {
					line += " " + tab.Name
				}
				res = append(res, line)
				continue
			}
			if c := row.GetContainer(); c != nil {
				res = append(res, "container: "+strings.Join(layout(c.Rows), " | "))
				continue
			}
			line := ""
			for _, item := range row.Items {
				line += fmt.Sprintf("%s(%d) ", strings.TrimPrefix(item.Component, "c1--component-"), item.GetWidth())
			}
			res = append(res, strings.TrimSpace(line))
		}
		return res
	}
	resolve := func(ctx context.Context) *runtimev1.ResolveCanvasResponse {
		res, err := srv.ResolveCanvas(ctx, &runtimev1.ResolveCanvasRequest{InstanceId: instanceID, Canvas: "c1"})
		require.NoError(t, err)
		require.Empty(t, canvas.Conditions(res.Canvas.GetCanvas().State.ValidSpec.Rows), "conditions must not be sent to viewers")
		for name, cmp := range res.ResolvedComponents {
			require.Empty(t, cmp.GetComponent().Spec.ConditionExpression, "component %q must not carry its inherited condition", name)
			require.Empty(t, cmp.GetComponent().State.ValidSpec.ConditionExpression, "component %q must not carry its inherited condition", name)
		}
		for _, ref := range res.Canvas.Meta.Refs {
			if ref.Kind == runtime.ResourceKindComponent {
				require.Contains(t, res.ResolvedComponents, ref.Name, "refs must not name hidden components")
			}
		}
		return res
	}

	// Priya (finance) doesn't see the admin-only cost table; the margin KPI keeps its width, and the frontend widens it to fill the row.
	// She doesn't see the sales container either, nor any of the components inside it.
	res := resolve(viewerCtx(priya))
	require.Equal(t, []string{"0-0(0)", "1-0(8)", "2-0(6) 2-1(6)"}, layout(res.Canvas.GetCanvas().State.ValidSpec.Rows))
	require.Len(t, res.ResolvedComponents, 4)
	require.NotContains(t, res.ReferencedMetricsViews, "costs")

	// Fetching the visible margin KPI directly doesn't return its inherited condition either.
	cmp, err := srv.GetResource(viewerCtx(priya), &runtimev1.GetResourceRequest{
		InstanceId: instanceID,
		Name:       &runtimev1.ResourceName{Kind: runtime.ResourceKindComponent, Name: "c1--component-1-0"},
	})
	require.NoError(t, err)
	require.Empty(t, cmp.Resource.GetComponent().Spec.ConditionExpression)
	require.Empty(t, cmp.Resource.GetComponent().State.ValidSpec.ConditionExpression)

	// Sam (sales) sees the Pipeline tab and the sales container, but not the finance row or the admin-only cost table in the container.
	res = resolve(viewerCtx(sam))
	require.Equal(t, []string{"0-0(0)", "2-0(6) 2-1(6)", "tabs: pipeline", "container: c4-0-0(0) | c4-1-0(6)"}, layout(res.Canvas.GetCanvas().State.ValidSpec.Rows))
	require.Len(t, res.ResolvedComponents, 6)
	require.NotContains(t, res.ReferencedMetricsViews, "costs")

	// The embed tenant has no domain or groups; built-in attributes default, so their conditions are false rather than errors.
	res = resolve(viewerCtx(tenant))
	require.Equal(t, []string{"0-0(0)", "2-0(6)", "tabs: cohorts"}, layout(res.Canvas.GetCanvas().State.ValidSpec.Rows))

	// A finance admin sees the cost table, but has no plan, so the strict custom attribute hides Cohorts.
	res = resolve(viewerCtx(financeAdmin))
	require.Equal(t, []string{"0-0(0)", "1-0(8) 1-1(4)", "2-0(6) 2-1(6)"}, layout(res.Canvas.GetCanvas().State.ValidSpec.Rows))

	// Local development (open access) shows everything, conditions included.
	res, err = srv.ResolveCanvas(testCtx(), &runtimev1.ResolveCanvasRequest{InstanceId: instanceID, Canvas: "c1"})
	require.NoError(t, err)
	require.Len(t, res.ResolvedComponents, 10)
	require.Len(t, canvas.Conditions(res.Canvas.GetCanvas().State.ValidSpec.Rows), 5)

	// The visual editor gets the full canvas with its conditions, plus what's hidden from the caller.
	editorCtx := func(attrs map[string]any) context.Context {
		return auth.WithClaims(context.Background(), &runtime.SecurityClaims{
			UserAttributes: attrs,
			Permissions:    []runtime.Permission{runtime.ReadAPI, runtime.EditRepo},
		})
	}
	res, err = srv.ResolveCanvas(editorCtx(priya), &runtimev1.ResolveCanvasRequest{InstanceId: instanceID, Canvas: "c1", IncludeHidden: true})
	require.NoError(t, err)
	require.Len(t, res.ResolvedComponents, 10)
	require.Len(t, canvas.Conditions(res.Canvas.GetCanvas().State.ValidSpec.Rows), 5)
	require.Equal(t, []string{"rows.1.items.1", "rows.3.tabs.0", "rows.3.tabs.1", "rows.4"}, res.HiddenPaths)

	// An editor in sales sees the container, so the content hidden inside it is listed by its path in the container.
	res, err = srv.ResolveCanvas(editorCtx(sam), &runtimev1.ResolveCanvasRequest{InstanceId: instanceID, Canvas: "c1", IncludeHidden: true})
	require.NoError(t, err)
	require.Equal(t, []string{"rows.1", "rows.3.tabs.1", "rows.4.rows.1.items.1"}, res.HiddenPaths)

	// Other reads of the canvas resource are pruned the same way.
	ctrl, err := rt.Controller(context.Background(), instanceID)
	require.NoError(t, err)
	canvasRes, err := ctrl.Get(context.Background(), &runtimev1.ResourceName{Kind: runtime.ResourceKindCanvas, Name: "c1"}, false)
	require.NoError(t, err)
	claims := auth.GetClaims(viewerCtx(sam), instanceID)
	pruned, access, err := rt.ApplySecurityPolicy(context.Background(), instanceID, claims, canvasRes)
	require.NoError(t, err)
	require.True(t, access)
	require.Equal(t, []string{"0-0(0)", "2-0(6) 2-1(6)", "tabs: pipeline", "container: c4-0-0(0) | c4-1-0(6)"}, layout(pruned.GetCanvas().State.ValidSpec.Rows))

	// A hidden inline component can't be read directly.
	_, err = srv.ResolveComponent(viewerCtx(priya), &runtimev1.ResolveComponentRequest{InstanceId: instanceID, Component: "c1--component-1-1"})
	require.ErrorContains(t, err, "does not have access")
	_, err = srv.ResolveComponent(viewerCtx(financeAdmin), &runtimev1.ResolveComponentRequest{InstanceId: instanceID, Component: "c1--component-1-1"})
	require.NoError(t, err)

	// Nor can a component in a hidden container, which inherits the container's condition even without one of its own.
	_, err = srv.ResolveComponent(viewerCtx(priya), &runtimev1.ResolveComponentRequest{InstanceId: instanceID, Component: "c1--component-c4-0-0"})
	require.ErrorContains(t, err, "does not have access")
	_, err = srv.ResolveComponent(viewerCtx(sam), &runtimev1.ResolveComponentRequest{InstanceId: instanceID, Component: "c1--component-c4-0-0"})
	require.NoError(t, err)

	// A public link created by Priya only grants what Priya can see on the canvas.
	linkRules := []*runtimev1.SecurityRule{{Rule: &runtimev1.SecurityRule_TransitiveAccess{TransitiveAccess: &runtimev1.SecurityRuleTransitiveAccess{
		Resource: &runtimev1.ResourceName{Kind: runtime.ResourceKindCanvas, Name: "c1"},
	}}}}
	link := auth.GetClaims(viewerCtx(priya, linkRules...), instanceID)
	for name, want := range map[string]bool{"c1--component-1-0": true, "c1--component-1-1": false, "c1--component-g3-t0-0-0": false, "c1--component-c4-0-0": false} {
		cmp, err := ctrl.Get(context.Background(), &runtimev1.ResourceName{Kind: runtime.ResourceKindComponent, Name: name}, false)
		require.NoError(t, err)
		_, access, err := rt.ApplySecurityPolicy(context.Background(), instanceID, link, cmp)
		require.NoError(t, err)
		require.Equal(t, want, access, name)
	}
	costs, err := ctrl.Get(context.Background(), &runtimev1.ResourceName{Kind: runtime.ResourceKindMetricsView, Name: "costs"}, false)
	require.NoError(t, err)
	_, access, err = rt.ApplySecurityPolicy(context.Background(), instanceID, link, costs)
	require.NoError(t, err)
	require.False(t, access, "the link must not grant the metrics view of hidden content")
}

func TestResolveCanvasHidesRestrictedComponents(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS region, 'acme' AS customer_name, 10 AS revenue, 3 AS cost`,
			"m2.sql":    `SELECT 'ops' AS cost_center, 3 AS cost`,
			"orders.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: region
- column: customer_name
measures:
- name: total_revenue
  expression: SUM(revenue)
- name: gross_margin
  expression: (SUM(revenue) - SUM(cost)) / SUM(revenue)
security:
  access: true
  exclude:
  - if: 'NOT {{ has "finance" .user.groups }}'
    names: [gross_margin, customer_name]
`,
			"costs.yaml": `
type: metrics_view
version: 1
model: m2
dimensions:
- column: cost_center
measures:
- name: total_cost
  expression: SUM(cost)
`,
			// Canvas a shows its cost table to admins only.
			"a.yaml": `
type: canvas
rows:
- items:
  - if: '{{ .user.admin }}'
    table:
      metrics_view: costs
      columns: [cost_center, total_cost]
`,
			// Canvas b references a's admin-only component, and has components that select or filter on restricted fields.
			"b.yaml": `
type: canvas
rows:
- items:
  - component: a--component-0-0
  - kpi:
      metrics_view: orders
      measure: total_revenue
- items:
  - custom_chart:
      metrics_sql: "SELECT region, gross_margin FROM orders"
- items:
  - custom_chart:
      metrics_sql: "SELECT region, total_revenue FROM orders WHERE customer_name = 'acme'"
- items:
  - custom_chart:
      metrics_sql: "SELECT region, total_revenue FROM orders"
- items:
  - bar_chart:
      metrics_view: orders
      x: {field: region, type: nominal}
      y: {field: total_revenue, type: quantitative}
      dimension_filters: "customer_name EQ 'acme'"
- items:
  - custom_chart:
      metrics_sql: "SELECT region, total_revenue FROM orders"
      dimension_filters: "customer_name IN ('acme')"
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 14, 0, 0)

	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	viewer := map[string]any{"admin": false, "groups": []any{}}
	financeAdmin := map[string]any{"admin": true, "groups": []any{"finance"}}
	resolveAs := func(attrs map[string]any, perms []runtime.Permission, includeHidden bool) *runtimev1.ResolveCanvasResponse {
		ctx := auth.WithClaims(context.Background(), &runtime.SecurityClaims{UserAttributes: attrs, Permissions: perms})
		res, err := srv.ResolveCanvas(ctx, &runtimev1.ResolveCanvasRequest{InstanceId: instanceID, Canvas: "b", IncludeHidden: includeHidden})
		require.NoError(t, err)
		return res
	}
	components := func(res *runtimev1.ResolveCanvasResponse) []string {
		var names []string
		for _, row := range res.Canvas.GetCanvas().State.ValidSpec.Rows {
			for _, item := range row.Items {
				names = append(names, item.Component)
			}
		}
		return names
	}

	// The viewer doesn't get a's admin-only component, nor the components that select or filter on restricted fields.
	res := resolveAs(viewer, []runtime.Permission{runtime.ReadAPI}, false)
	require.Equal(t, []string{"b--component-0-1", "b--component-3-0"}, components(res))
	require.Len(t, res.ResolvedComponents, 2)
	require.NotContains(t, res.ReferencedMetricsViews, "costs")

	// A finance admin gets everything.
	res = resolveAs(financeAdmin, []runtime.Permission{runtime.ReadAPI}, false)
	require.Equal(t, []string{"a--component-0-0", "b--component-0-1", "b--component-1-0", "b--component-2-0", "b--component-3-0", "b--component-4-0", "b--component-5-0"}, components(res))
	require.Contains(t, res.ReferencedMetricsViews, "costs")

	// The editor gets the full canvas, with the paths of the components hidden from the viewer.
	res = resolveAs(viewer, []runtime.Permission{runtime.ReadAPI, runtime.EditRepo}, true)
	require.Len(t, res.ResolvedComponents, 7)
	require.ElementsMatch(t, []string{"rows.0.items.0", "rows.1.items.0", "rows.2.items.0", "rows.4.items.0", "rows.5.items.0"}, res.HiddenPaths)

	// A public link to b only grants a's admin-only component, and the metrics view it uses, if its creator is an admin.
	ctrl, err := rt.Controller(context.Background(), instanceID)
	require.NoError(t, err)
	linkRules := []*runtimev1.SecurityRule{{Rule: &runtimev1.SecurityRule_TransitiveAccess{TransitiveAccess: &runtimev1.SecurityRuleTransitiveAccess{
		Resource: &runtimev1.ResourceName{Kind: runtime.ResourceKindCanvas, Name: "b"},
	}}}}
	for _, tc := range []struct {
		creator map[string]any
		want    bool
	}{{viewer, false}, {financeAdmin, true}} {
		link := &runtime.SecurityClaims{UserAttributes: tc.creator, Permissions: []runtime.Permission{runtime.ReadAPI}, AdditionalRules: linkRules}
		for _, name := range []*runtimev1.ResourceName{
			{Kind: runtime.ResourceKindComponent, Name: "a--component-0-0"},
			{Kind: runtime.ResourceKindMetricsView, Name: "costs"},
		} {
			r, err := ctrl.Get(context.Background(), name, false)
			require.NoError(t, err)
			_, access, err := rt.ApplySecurityPolicy(context.Background(), instanceID, link, r)
			require.NoError(t, err)
			require.Equal(t, tc.want, access, name.Name)
		}
	}
}

// TestResolveCanvasWhileNewVersionReconciles checks that viewers keep getting the last valid canvas while a publish that changes its layout reconciles.
// The publish renames the canvas's position-named inline components and a metrics view,
// and the canvas keeps its old valid spec until the model they depend on finishes.
func TestResolveCanvasWhileNewVersionReconciles(t *testing.T) {
	// The published model downloads its data from this server, which holds the request until released.
	requested := make(chan struct{}, 1)
	release := make(chan struct{})
	releaseModel := sync.OnceFunc(func() { close(release) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case requested <- struct{}{}:
		default:
		}
		<-release
		fmt.Fprint(w, "country\nUS\n")
	}))
	t.Cleanup(srv.Close)

	metricsView := `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
`
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		StageChanges: true,
		Files: map[string]string{
			"rill.yaml": "",
			"m1.yaml": `
type: model
sql: SELECT 'US' AS country
`,
			"mv1.yaml": metricsView,
			"mv2.yaml": metricsView,
			"c1.yaml": `
type: canvas
rows:
- items:
  - kpi: {metrics_view: mv1, measure: count}
  - kpi: {metrics_view: mv1, measure: count}
- items:
  - kpi: {metrics_view: mv2, measure: count}
`,
			"c2.yaml": `
type: canvas
rows:
- items:
  - kpi: {metrics_view: mv1, measure: count}
  - kpi: {metrics_view: mv2, measure: count}
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 11, 0, 0)
	t.Cleanup(releaseModel) // Runs before the instance closes, which waits for the model.

	srvr, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)
	// resolve resolves a canvas for a viewer, or for the visual editor if the permissions allow editing.
	resolve := func(canvas string, perms ...runtime.Permission) (*runtimev1.ResolveCanvasResponse, error) {
		ctx := auth.WithClaims(context.Background(), &runtime.SecurityClaims{Permissions: perms})
		editor := slices.Contains(perms, runtime.EditRepo)
		return srvr.ResolveCanvas(ctx, &runtimev1.ResolveCanvasRequest{InstanceId: instanceID, Canvas: canvas, Unsafe: editor, IncludeHidden: editor})
	}
	items := func(res *runtimev1.ResolveCanvasResponse) [][]string {
		var rows [][]string
		for _, row := range res.Canvas.GetCanvas().State.ValidSpec.Rows {
			var names []string
			for _, item := range row.Items {
				names = append(names, item.Component)
			}
			rows = append(rows, names)
		}
		return rows
	}

	// Publish a new layout of c1 that removes the second item of its first row, so the old c1--component-0-1 is deleted,
	// rename mv2 to mv3, and change the model the metrics views depend on.
	testruntime.DeleteFiles(t, rt, instanceID, "mv2.yaml")
	testruntime.PutFiles(t, rt, instanceID, map[string]string{
		"m1.yaml": fmt.Sprintf(`
type: model
connector: https
path: %s/data.csv
`, srv.URL),
		"mv3.yaml": metricsView,
		"c1.yaml": `
type: canvas
rows:
- items:
  - kpi: {metrics_view: mv1, measure: count}
- items:
  - kpi: {metrics_view: mv3, measure: count}
`,
		"c2.yaml": `
type: canvas
rows:
- items:
  - kpi: {metrics_view: mv1, measure: count}
  - kpi: {metrics_view: mv3, measure: count}
`,
	})
	ctrl, err := rt.Controller(t.Context(), instanceID)
	require.NoError(t, err)
	require.NoError(t, ctrl.Reconcile(t.Context(), runtime.GlobalProjectParserName))
	select {
	case <-requested:
	case <-time.After(time.Minute):
		require.FailNow(t, "the model did not start reconciling")
	}
	require.Eventually(t, func() bool {
		_, err := ctrl.Get(t.Context(), &runtimev1.ResourceName{Kind: runtime.ResourceKindComponent, Name: "c1--component-0-1"}, false)
		return errors.Is(err, drivers.ErrResourceNotFound)
	}, 10*time.Second, 10*time.Millisecond)

	// While the model reconciles, viewers get the old layout without the items that can't render:
	// the deleted c1--component-0-1, and c1--component-1-0, whose valid spec still uses the renamed mv2.
	res, err := resolve("c1", runtime.ReadAPI)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"c1--component-0-0"}}, items(res))
	require.Equal(t, []string{"c1--component-0-0"}, slices.Collect(maps.Keys(res.ResolvedComponents)))
	require.Equal(t, []string{"mv1"}, slices.Collect(maps.Keys(res.ReferencedMetricsViews)))

	// The editor maps items to their YAML paths by position, so it doesn't get a layout with items removed.
	// It gets an error for the deleted component, and the paths of the items that use the renamed metrics view.
	_, err = resolve("c1", runtime.ReadAPI, runtime.EditRepo)
	require.ErrorContains(t, err, `component "c1--component-0-1" in valid spec not found`)
	res, err = resolve("c2", runtime.ReadAPI, runtime.EditRepo)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"c2--component-0-0", "c2--component-0-1"}}, items(res))
	require.Equal(t, []string{"rows.0.items.1"}, res.HiddenPaths)

	// Once the model finishes, the canvas serves the new layout.
	releaseModel()
	require.NoError(t, ctrl.WaitUntilIdle(t.Context(), false))
	testruntime.RequireReconcileState(t, rt, instanceID, 10, 0, 0)
	res, err = resolve("c1", runtime.ReadAPI)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"c1--component-0-0"}, {"c1--component-1-0"}}, items(res))
	require.ElementsMatch(t, []string{"mv1", "mv3"}, slices.Collect(maps.Keys(res.ReferencedMetricsViews)))
}

func TestResolveComponentWithParams(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS country`,
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
`,
			"trend.yaml": `
type: component
params:
  - name: metrics_view
    type: metrics_view
    required: true
  - name: measure
    type: measure
    required: true
  - name: limit
    type: number
    default: 500
  - name: smooth
    type: boolean
    default: false
custom_chart:
  metrics_sql: "SELECT country, {{ .params.measure }} AS value FROM {{ .params.metrics_view }} LIMIT {{ .params.limit }}"
  spec:
    chartType: Line Chart
    encodings:
      x: {field: country}
      y: {field: "{{ .params.measure }}"}
    chartProperties:
      pointCount: "{{ .params.limit }}"
      showPoints: "{{ .params.smooth }}"
      label: "Top {{ .params.limit }}"
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	args, err := structpb.NewStruct(map[string]any{
		"metrics_view": "mv1",
		"measure":      "count",
		"smooth":       false,
	})
	require.NoError(t, err)

	res, err := server.ResolveComponent(testCtx(), &runtimev1.ResolveComponentRequest{
		InstanceId: instanceID,
		Component:  "trend",
		Args:       args,
	})
	require.NoError(t, err)

	// Templating should resolve provided args and declared defaults.
	props := res.RendererProperties.AsMap()
	require.Equal(t, "SELECT country, count AS value FROM mv1 LIMIT 500", props["metrics_sql"])

	// Field params are templated into the spec as strings.
	spec := props["spec"].(map[string]any)
	encodings := spec["encodings"].(map[string]any)
	require.Equal(t, "count", encodings["y"].(map[string]any)["field"])

	// Numeric and boolean params keep their type when a value is exactly one placeholder,
	// so Flint receives 500 and false rather than "500" and "false".
	chartProps := spec["chartProperties"].(map[string]any)
	require.Equal(t, float64(500), chartProps["pointCount"])
	require.Equal(t, false, chartProps["showPoints"])

	// Partial interpolations remain strings.
	require.Equal(t, "Top 500", chartProps["label"])

	// The resolved args should contain the merged defaults and provided args.
	require.Equal(t, map[string]any{
		"metrics_view": "mv1",
		"measure":      "count",
		"limit":        float64(500),
		"smooth":       false,
	}, res.ResolvedArgs.AsMap())

	// Missing required arg should return InvalidArgument.
	args, err = structpb.NewStruct(map[string]any{"metrics_view": "mv1"})
	require.NoError(t, err)
	_, err = server.ResolveComponent(testCtx(), &runtimev1.ResolveComponentRequest{
		InstanceId: instanceID,
		Component:  "trend",
		Args:       args,
	})
	require.Error(t, err)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	require.ErrorContains(t, err, `missing value for required param "measure"`)

	// Unknown arg should return InvalidArgument.
	args, err = structpb.NewStruct(map[string]any{"metrics_view": "mv1", "measure": "count", "nope": 1})
	require.NoError(t, err)
	_, err = server.ResolveComponent(testCtx(), &runtimev1.ResolveComponentRequest{
		InstanceId: instanceID,
		Component:  "trend",
		Args:       args,
	})
	require.Error(t, err)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	require.ErrorContains(t, err, `unknown param "nope"`)

	// A direct resolve must repeat the reconciler's field-membership validation because clients
	// can call this endpoint with bindings that never appeared in a reconciled canvas.
	args, err = structpb.NewStruct(map[string]any{
		"metrics_view": "mv1",
		"measure":      "not_a_measure",
	})
	require.NoError(t, err)
	_, err = server.ResolveComponent(testCtx(), &runtimev1.ResolveComponentRequest{
		InstanceId: instanceID,
		Component:  "trend",
		Args:       args,
	})
	require.Error(t, err)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	require.ErrorContains(t, err, `is not a measure in metrics view "mv1"`)
}

func TestResolveEjectedComponent(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS country, 1 AS amount`,
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
  display_name: Country
measures:
- name: revenue
  display_name: Total Revenue
  expression: SUM(amount)
  format_preset: currency_usd
`,
			// What ejecting a chart spec produces: the Vega-Lite it compiled to, with the bound
			// values turned back into references to the params and their field metadata.
			"trend.yaml": `
type: component
params:
  - name: metrics_view
    type: metrics_view
    required: true
  - name: dim
    type: dimension
    required: true
  - name: measure
    type: measure
    required: true
custom_chart:
  metrics_sql: "SELECT {{ .params.dim }}, {{ .params.measure }} FROM {{ .params.metrics_view }}"
  vega_spec: |
    {
      "mark": "bar",
      "encoding": {
        "x": {"field": "{{ .params.dim }}", "title": "{{ .fields.dim.display_name }}"},
        "y": {
          "field": "{{ .params.measure }}",
          "title": "{{ .fields.measure.display_name }}",
          "formatType": "{{ .fields.measure.format_type }}",
          "format": "{{ .fields.measure.format_d3 }}"
        }
      },
      "data": {"name": "query1"}
    }
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	args, err := structpb.NewStruct(map[string]any{
		"metrics_view": "mv1",
		"dim":          "country",
		"measure":      "revenue",
	})
	require.NoError(t, err)

	res, err := server.ResolveComponent(testCtx(), &runtimev1.ResolveComponentRequest{
		InstanceId: instanceID,
		Component:  "trend",
		Args:       args,
	})
	require.NoError(t, err)

	props := res.RendererProperties.AsMap()
	require.Equal(t, "SELECT country, revenue FROM mv1", props["metrics_sql"])

	var vegaSpec struct {
		Encoding struct {
			X struct {
				Field string `json:"field"`
				Title string `json:"title"`
			} `json:"x"`
			Y struct {
				Field      string `json:"field"`
				Title      string `json:"title"`
				FormatType string `json:"formatType"`
				Format     string `json:"format"`
			} `json:"y"`
		} `json:"encoding"`
	}
	require.NoError(t, json.Unmarshal([]byte(props["vega_spec"].(string)), &vegaSpec))

	require.Equal(t, "country", vegaSpec.Encoding.X.Field)
	require.Equal(t, "Country", vegaSpec.Encoding.X.Title)
	require.Equal(t, "revenue", vegaSpec.Encoding.Y.Field)
	require.Equal(t, "Total Revenue", vegaSpec.Encoding.Y.Title)
	require.Equal(t, "rill_revenue", vegaSpec.Encoding.Y.FormatType)
	// The measure formats from a preset rather than a d3 string, so there is nothing to substitute.
	require.Empty(t, vegaSpec.Encoding.Y.Format)
}

// TestResolveEjectedComponentEscapesTemplateValues checks that values substituted into a vega_spec
// are JSON-escaped: a display name or string param containing a quote or backslash must not break
// the spec, either at the renderer (which parses it as JSON) or in InjectVegaParams.
func TestResolveEjectedComponentEscapesTemplateValues(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS country, 1 AS amount`,
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
  display_name: 'Country "ISO"'
measures:
- name: revenue
  display_name: 'Revenue "net"'
  expression: SUM(amount)
`,
			"trend.yaml": `
type: component
params:
  - name: metrics_view
    type: metrics_view
    required: true
  - name: dim
    type: dimension
    required: true
  - name: measure
    type: measure
    required: true
  - name: subtitle
    type: string
    default: 'Quoted "subtitle" with a back\slash'
  - name: limit
    type: number
    default: 10
custom_chart:
  metrics_sql: "SELECT {{ .params.dim }}, {{ .params.measure }} FROM {{ .params.metrics_view }}"
  vega_spec: |
    {
      "title": {"text": "{{ .fields.measure.display_name }}", "subtitle": "{{ .params.subtitle }}"},
      "mark": "bar",
      "encoding": {
        "x": {"field": "{{ .params.dim }}", "title": "{{ .fields.dim.display_name }}"},
        "y": {"field": "{{ .params.measure }}", "title": "{{ .fields.measure.display_name }}"}
      },
      "data": {"name": "query1"}
    }
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	args, err := structpb.NewStruct(map[string]any{
		"metrics_view": "mv1",
		"dim":          "country",
		"measure":      "revenue",
	})
	require.NoError(t, err)

	res, err := server.ResolveComponent(testCtx(), &runtimev1.ResolveComponentRequest{
		InstanceId: instanceID,
		Component:  "trend",
		Args:       args,
	})
	require.NoError(t, err)

	props := res.RendererProperties.AsMap()
	var vegaSpec struct {
		Title struct {
			Text     string `json:"text"`
			Subtitle string `json:"subtitle"`
		} `json:"title"`
		Encoding struct {
			X struct {
				Field string `json:"field"`
				Title string `json:"title"`
			} `json:"x"`
			Y struct {
				Field string `json:"field"`
				Title string `json:"title"`
			} `json:"y"`
		} `json:"encoding"`
		Params []struct {
			Name  string `json:"name"`
			Value any    `json:"value"`
		} `json:"params"`
	}
	require.NoError(t, json.Unmarshal([]byte(props["vega_spec"].(string)), &vegaSpec))

	require.Equal(t, `Revenue "net"`, vegaSpec.Title.Text)
	require.Equal(t, `Quoted "subtitle" with a back\slash`, vegaSpec.Title.Subtitle)
	require.Equal(t, "country", vegaSpec.Encoding.X.Field)
	require.Equal(t, `Country "ISO"`, vegaSpec.Encoding.X.Title)
	require.Equal(t, "revenue", vegaSpec.Encoding.Y.Field)
	require.Equal(t, `Revenue "net"`, vegaSpec.Encoding.Y.Title)

	// The scalar params are still injected as native Vega-Lite params.
	require.Len(t, vegaSpec.Params, 2)
	require.Equal(t, "subtitle", vegaSpec.Params[0].Name)
	require.Equal(t, `Quoted "subtitle" with a back\slash`, vegaSpec.Params[0].Value)
	require.Equal(t, "limit", vegaSpec.Params[1].Name)
	require.Equal(t, float64(10), vegaSpec.Params[1].Value)
}

// TestResolveComponentVegaSpecTemplateScope checks that a vega_spec is still resolved as a single
// template, so a variable declared in one JSON string can be read in another and a control block can
// span strings.
func TestResolveComponentVegaSpecTemplateScope(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS country, 1 AS amount`,
			"scoped.yaml": `
type: component
params:
  - name: label
    type: string
    default: Sales
  - name: detailed
    type: boolean
    default: true
custom_chart:
  metrics_sql: "SELECT country, amount FROM m1"
  vega_spec: |
    {
      "title": "{{ $label := .params.label }}{{ $label }}",
      "description": "{{ $label }}",
      "mark": "{{ if .params.detailed }}point{{ else }}bar{{ end }}",
      "params": [{"name": "detailed"}, {"name": "label"}]
    }
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 3, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	res, err := server.ResolveComponent(testCtx(), &runtimev1.ResolveComponentRequest{
		InstanceId: instanceID,
		Component:  "scoped",
	})
	require.NoError(t, err)

	var vegaSpec struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Mark        string `json:"mark"`
		Params      []struct {
			Name  string `json:"name"`
			Value any    `json:"value"`
		} `json:"params"`
	}
	props := res.RendererProperties.AsMap()
	require.NoError(t, json.Unmarshal([]byte(props["vega_spec"].(string)), &vegaSpec))
	require.Equal(t, "Sales", vegaSpec.Title)
	require.Equal(t, "Sales", vegaSpec.Description)
	require.Equal(t, "point", vegaSpec.Mark)
	require.Len(t, vegaSpec.Params, 2)
	require.Equal(t, true, vegaSpec.Params[0].Value)
	require.Equal(t, "Sales", vegaSpec.Params[1].Value)
}

// TestResolveEjectedComponentFromAgentInstructions runs the exact spec shape that the component
// authoring instructions tell the developer agent to write when it ejects a chart spec
// (runtime/ai/instructions/data/resources/component.md), so the two cannot drift apart.
func TestResolveEjectedComponentFromAgentInstructions(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT NOW() AS ts, 1 AS amount`,
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
timeseries: ts
measures:
- name: revenue
  display_name: Total Revenue
  expression: SUM(amount)
  format_preset: currency_usd
`,
			"trend.yaml": `
type: component
display_name: Measure trend
params:
  - name: metrics_view
    type: metrics_view
    required: true
  - name: measure
    type: measure
    required: true
  - name: time_dim
    type: time_dimension
    required: true
  - name: limit
    type: number
    default: 500
custom_chart:
  metrics_sql: |
    SELECT {{ .params.time_dim }}, {{ .params.measure }}
    FROM {{ .params.metrics_view }}
    ORDER BY {{ .params.time_dim }}
    LIMIT {{ .params.limit }}
  vega_spec: |
    {
      "$schema": "https://vega.github.io/schema/vega-lite/v5.json",
      "width": "container",
      "height": "container",
      "autosize": {"type": "fit"},
      "data": {"name": "query1"},
      "mark": {"type": "line", "interpolate": "monotone", "point": true},
      "encoding": {
        "x": {
          "field": "{{ .params.time_dim }}",
          "type": "temporal",
          "title": "{{ .fields.time_dim.display_name }}"
        },
        "y": {
          "field": "{{ .params.measure }}",
          "type": "quantitative",
          "title": "{{ .fields.measure.display_name }}",
          "axis": {"formatType": "{{ .fields.measure.format_type }}"}
        },
        "tooltip": [
          {
            "field": "{{ .params.measure }}",
            "type": "quantitative",
            "title": "{{ .fields.measure.display_name }}",
            "formatType": "{{ .fields.measure.format_type }}"
          }
        ]
      }
    }
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	args, err := structpb.NewStruct(map[string]any{
		"metrics_view": "mv1",
		"measure":      "revenue",
		"time_dim":     "ts",
	})
	require.NoError(t, err)

	res, err := server.ResolveComponent(testCtx(), &runtimev1.ResolveComponentRequest{
		InstanceId: instanceID,
		Component:  "trend",
		Args:       args,
	})
	require.NoError(t, err)

	props := res.RendererProperties.AsMap()
	vegaSpec := props["vega_spec"].(string)

	// Nothing may be left for Vega to choke on: an unresolved placeholder reaches it as a field
	// name or inside a tooltip expression.
	require.NotContains(t, vegaSpec, "{{")

	var spec map[string]any
	require.NoError(t, json.Unmarshal([]byte(vegaSpec), &spec))
	require.Equal(t, "container", spec["width"])
	require.Equal(t, "container", spec["height"])
	require.Equal(t, map[string]any{"type": "fit"}, spec["autosize"])
	require.Equal(t, map[string]any{"name": "query1"}, spec["data"])

	encoding := spec["encoding"].(map[string]any)
	x := encoding["x"].(map[string]any)
	y := encoding["y"].(map[string]any)
	require.Equal(t, "ts", x["field"])
	require.Equal(t, "Time", x["title"])
	require.Equal(t, "revenue", y["field"])
	require.Equal(t, "Total Revenue", y["title"])
	require.Equal(t, "rill_revenue", y["axis"].(map[string]any)["formatType"])

	// The scalar param is injected as a native Vega-Lite param, as the instructions state.
	params := spec["params"].([]any)
	require.Contains(t, params, map[string]any{"name": "limit", "value": float64(500)})
}

func TestResolveCanvasWithParamBoundMetricsView(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS country`,
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
`,
			"trend.yaml": `
type: component
params:
  - name: metrics_view
    type: metrics_view
    required: true
  - name: measure
    type: measure
    required: true
custom_chart:
  metrics_sql: "SELECT country, {{ .params.measure }} AS value FROM {{ .params.metrics_view }}"
  spec:
    chartType: Line Chart
    encodings:
      x: {field: ts}
      y: {field: value}
`,
			// Built-in renderer with a templated metrics_view: ResolveCanvas must not
			// treat the raw template string as a metrics view resource name.
			"tplkpi.yaml": `
type: component
params:
  - name: metrics_view
    type: metrics_view
    required: true
  - name: measure
    type: measure
    required: true
kpi:
  metrics_view: "{{ .params.metrics_view }}"
  measure: "{{ .params.measure }}"
`,
			"c1.yaml": `
type: canvas
rows:
- items:
  - component: trend
    params:
      metrics_view: mv1
      measure: count
  - component: tplkpi
    params:
      metrics_view: mv1
      measure: count
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 6, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	res, err := server.ResolveCanvas(testCtx(), &runtimev1.ResolveCanvasRequest{
		InstanceId: instanceID,
		Canvas:     "c1",
	})
	require.NoError(t, err)

	// The referenced components should be returned, and the param-bound metrics view
	// should be included in the referenced metrics views.
	require.Contains(t, res.ResolvedComponents, "trend")
	require.Contains(t, res.ResolvedComponents, "tplkpi")
	require.Contains(t, res.ReferencedMetricsViews, "mv1")
	require.Len(t, res.ReferencedMetricsViews, 1)

	// The canvas items should carry the param bindings.
	items := res.Canvas.GetCanvas().State.ValidSpec.Rows[0].Items
	require.Len(t, items, 2)
	require.Equal(t, map[string]any{"metrics_view": "mv1", "measure": "count"}, items[0].Params.AsMap())
}

func TestResolveCanvasParamItemsWithSecurity(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS country, 1 AS cost`,
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
- name: secret
  expression: SUM(cost)
security:
  access: true
  exclude:
  - if: "NOT {{ .user.admin }}"
    names: [secret]
`,
			"mv2.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
security:
  access: "{{ .user.admin }}"
`,
			"tplkpi.yaml": `
type: component
params:
  - name: metrics_view
    type: metrics_view
    required: true
  - name: measure
    type: measure
    required: true
kpi:
  metrics_view: "{{ .params.metrics_view }}"
  measure: "{{ .params.measure }}"
`,
			// A literal metrics view with templated fields: the templates aren't field names, so they mustn't be pruned as restricted fields.
			"litkpi.yaml": `
type: component
params:
  - name: measure
    type: string
    required: true
  - name: dim
    type: string
    required: true
kpi:
  metrics_view: mv1
  measure: "{{ .params.measure }}"
  dimension_filters: "{{ .params.dim }} IN ('US')"
`,
			"c1.yaml": `
type: canvas
rows:
- items:
  - component: tplkpi
    params: {metrics_view: mv1, measure: count}
  - component: tplkpi
    params: {metrics_view: mv1, measure: secret}
  - component: tplkpi
    params: {metrics_view: mv2, measure: count}
- items:
  - component: litkpi
    params: {measure: count, dim: country}
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 7, 0, 0)

	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	resolve := func(admin bool, perms []runtime.Permission, includeHidden bool) *runtimev1.ResolveCanvasResponse {
		ctx := auth.WithClaims(context.Background(), &runtime.SecurityClaims{
			UserAttributes: map[string]any{"admin": admin},
			Permissions:    perms,
		})
		res, err := srv.ResolveCanvas(ctx, &runtimev1.ResolveCanvasRequest{InstanceId: instanceID, Canvas: "c1", IncludeHidden: includeHidden})
		require.NoError(t, err)
		return res
	}
	boundMeasures := func(res *runtimev1.ResolveCanvasResponse) []string {
		var measures []string
		for _, item := range res.Canvas.GetCanvas().State.ValidSpec.Rows[0].Items {
			measures = append(measures, fmt.Sprintf("%s.%s", item.Params.AsMap()["metrics_view"], item.Params.AsMap()["measure"]))
		}
		return measures
	}

	// An admin sees every item.
	res := resolve(true, []runtime.Permission{runtime.ReadAPI}, false)
	require.Equal(t, []string{"mv1.count", "mv1.secret", "mv2.count"}, boundMeasures(res))
	require.Len(t, res.Canvas.GetCanvas().State.ValidSpec.Rows, 2)

	// A viewer doesn't get the items bound to a restricted measure or an inaccessible metrics view.
	// The shared component isn't pruned or removed, since the other item still uses it.
	res = resolve(false, []runtime.Permission{runtime.ReadAPI}, false)
	require.Equal(t, []string{"mv1.count"}, boundMeasures(res))
	require.Contains(t, res.ResolvedComponents, "tplkpi")
	require.Equal(t, "{{ .params.measure }}", res.ResolvedComponents["tplkpi"].GetComponent().State.ValidSpec.RendererProperties.AsMap()["measure"])
	require.NotContains(t, res.ReferencedMetricsViews, "mv2")
	require.Len(t, res.Canvas.GetCanvas().State.ValidSpec.Rows, 2)
	require.Equal(t, "{{ .params.measure }}", res.ResolvedComponents["litkpi"].GetComponent().State.ValidSpec.RendererProperties.AsMap()["measure"])

	// The visual editor gets every item and the paths of the ones hidden from the viewer.
	res = resolve(false, []runtime.Permission{runtime.ReadAPI, runtime.EditRepo}, true)
	require.Len(t, res.Canvas.GetCanvas().State.ValidSpec.Rows[0].Items, 3)
	require.Equal(t, []string{"rows.0.items.1", "rows.0.items.2"}, res.HiddenPaths)
}
