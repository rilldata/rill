package server_test

import (
	"context"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestCreateTriggerAll(t *testing.T) {
	rt, instanceID := testruntime.NewInstance(t)

	// Create a table directly in the OLAP connector for testing metrics views without any refs.
	createTableAsSelect(t, rt, instanceID, "duckdb", "foo", "SELECT 'US' AS country")

	// Create test resources
	testruntime.PutFiles(t, rt, instanceID, map[string]string{
		// Model
		"m1.sql": `
SELECT 'US' AS country
`,
		// Metrics view with reference to the model
		"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- expression: COUNT(*)
`,
		// Explore on mv1
		"e1.yaml": `
type: explore
metrics_view: mv1
`,
		// Metrics view on external table without any refs
		"mv2.yaml": `
type: metrics_view
version: 1
table: foo
dimensions:
- column: country
measures:
- expression: COUNT(*)
`,
		// Explore on mv2
		"e2.yaml": `
type: explore
metrics_view: mv2
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, instanceID)
	testruntime.RequireReconcileState(t, rt, instanceID, 6, 0, 0)

	// Verify that mv2 has no refs
	ctrl, err := rt.Controller(context.Background(), instanceID)
	require.NoError(t, err)
	r, err := ctrl.Get(context.Background(), &runtimev1.ResourceName{Kind: runtime.ResourceKindMetricsView, Name: "mv2"}, false)
	require.NoError(t, err)
	require.Len(t, r.Meta.Refs, 0)

	// Capture version numbers for all resources
	rs, err := ctrl.List(context.Background(), "", "", false)
	require.NoError(t, err)
	versions := make(map[string]int)
	for _, r := range rs {
		versions[r.Meta.Name.Name] = int(r.Meta.StateVersion)
	}

	// Create test server
	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	// Create all trigger
	_, err = server.CreateTrigger(testCtx(), &runtimev1.CreateTriggerRequest{
		InstanceId: instanceID,
		All:        true,
	})
	require.NoError(t, err)

	// Await all are idle
	err = ctrl.WaitUntilIdle(context.Background(), false)
	require.NoError(t, err)
	testruntime.RequireReconcileState(t, rt, instanceID, 6, 0, 0)

	// Verify that all were refreshed
	rs, err = ctrl.List(context.Background(), "", "", false)
	require.NoError(t, err)
	for _, r := range rs {
		oldVersion, ok := versions[r.Meta.Name.Name]
		require.True(t, ok)
		require.Greater(t, int(r.Meta.StateVersion), oldVersion, "resource %s was not refreshed", r.Meta.Name.Name)
	}
}

func TestModelChangeModes(t *testing.T) {
	// --- RESET MODE ---
	t.Run("reset", func(t *testing.T) {
		rt, instanceID := testruntime.NewInstance(t)
		createTableAsSelect(t, rt, instanceID, "duckdb", "foo", "SELECT 'US' AS country")

		// Create test resources m1, mv1
		testruntime.PutFiles(t, rt, instanceID, map[string]string{
			"m1.yaml": `
version: 1
type: model
sql: SELECT 'US' AS country
change_mode: reset
incremental: false
`,
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- expression: COUNT(*)
`,
		})
		testruntime.ReconcileParserAndWait(t, rt, instanceID)
		testruntime.RequireReconcileState(t, rt, instanceID, 3, 0, 0) // m1, mv1, project_settings

		ctrl, err := rt.Controller(context.Background(), instanceID)
		require.NoError(t, err)
		m1, err := ctrl.Get(context.Background(), &runtimev1.ResourceName{Kind: runtime.ResourceKindModel, Name: "m1"}, false)
		require.NoError(t, err)
		initialVersionM1 := int(m1.Meta.StateVersion)

		// Update m1.yaml with different SQL
		testruntime.PutFiles(t, rt, instanceID, map[string]string{
			"m1.yaml": `
version: 1
type: model
sql: SELECT 'CA' AS country
change_mode: reset
incremental: false
`,
		})
		testruntime.ReconcileParserAndWait(t, rt, instanceID)
		testruntime.RequireReconcileState(t, rt, instanceID, 3, 0, 0)

		// Verify that the model m1 was refreshed
		m1, err = ctrl.Get(context.Background(), &runtimev1.ResourceName{Kind: runtime.ResourceKindModel, Name: "m1"}, false)
		require.NoError(t, err)
		require.Greater(t, int(m1.Meta.StateVersion), initialVersionM1, "m1 was not refreshed in reset mode")
	})

	// --- MANUAL MODE ---
	t.Run("manual", func(t *testing.T) {
		rt, instanceID := testruntime.NewInstance(t)
		createTableAsSelect(t, rt, instanceID, "duckdb", "foo", "SELECT 'US' AS country")

		// Create test resources m2, mv2
		testruntime.PutFiles(t, rt, instanceID, map[string]string{
			"m2.yaml": `
version: 1
type: model
sql: SELECT 'DE' AS country
change_mode: manual
incremental: false
`,
			"mv2.yaml": `
type: metrics_view
version: 1
model: m2
dimensions:
- column: country
measures:
- expression: COUNT(*)
`,
		})
		testruntime.ReconcileParserAndWait(t, rt, instanceID)
		testruntime.RequireReconcileState(t, rt, instanceID, 3, 2, 0) // m2, mv2, project_settings

		ctrl, err := rt.Controller(context.Background(), instanceID)
		require.NoError(t, err)
		m2, err := ctrl.Get(context.Background(), &runtimev1.ResourceName{Kind: runtime.ResourceKindModel, Name: "m2"}, false)
		require.NoError(t, err)
		initialVersionM2 := int(m2.Meta.StateVersion)

		// Update m2.yaml with different SQL, still in manual mode
		testruntime.PutFiles(t, rt, instanceID, map[string]string{
			"m2.yaml": `
version: 1
type: model
sql: SELECT 'FR' AS country
change_mode: manual
incremental: false
`,
		})
		testruntime.ReconcileParserAndWait(t, rt, instanceID)
		// Expects an error because changes in manual mode are not automatically applied
		testruntime.RequireReconcileState(t, rt, instanceID, 3, 2, 0) // m2, mv2, project_settings

		// Change the mode by removing change_mode (implicitly defaults, e.g., to reset)
		testruntime.PutFiles(t, rt, instanceID, map[string]string{
			"m2.yaml": `
version: 1
type: model
sql: SELECT 'FR' AS country # SQL is the new one
incremental: false
`,
		})
		testruntime.ReconcileParserAndWait(t, rt, instanceID)
		// Now it should reconcile without errors, and m2 should be updated
		testruntime.RequireReconcileState(t, rt, instanceID, 3, 0, 0) // m2, mv2, project_settings

		// Verify that the model m2 was refreshed after changing mode
		m2, err = ctrl.Get(context.Background(), &runtimev1.ResourceName{Kind: runtime.ResourceKindModel, Name: "m2"}, false)
		require.NoError(t, err)
		require.Greater(t, int(m2.Meta.StateVersion), initialVersionM2, "m2 was not refreshed after changing mode from manual")
	})

	// --- PATCH MODE ---
	t.Run("patch", func(t *testing.T) {
		rt, instanceID := testruntime.NewInstance(t)
		createTableAsSelect(t, rt, instanceID, "duckdb", "foo", "SELECT 'US' AS country")

		// Create test resources m3, mv3
		testruntime.PutFiles(t, rt, instanceID, map[string]string{
			"m3.yaml": `
version: 1
type: model
sql: SELECT 'GB' AS country
change_mode: patch
incremental: true
`,
			"mv3.yaml": `
type: metrics_view
version: 1
model: m3
dimensions:
- column: country
measures:
- expression: COUNT(*)
`,
		})
		testruntime.ReconcileParserAndWait(t, rt, instanceID)
		testruntime.RefreshModelAndWait(t, rt, instanceID, &runtimev1.RefreshModelTrigger{Model: "m3", Full: true})
		testruntime.RequireReconcileState(t, rt, instanceID, 3, 0, 0) // m3, mv3, project_settings

		ctrl, err := rt.Controller(context.Background(), instanceID)
		require.NoError(t, err)
		m3, err := ctrl.Get(context.Background(), &runtimev1.ResourceName{Kind: runtime.ResourceKindModel, Name: "m3"}, false)
		require.NoError(t, err)
		initialVersionM3 := int(m3.Meta.StateVersion)

		// Update m3.yaml with different SQL
		testruntime.PutFiles(t, rt, instanceID, map[string]string{
			"m3.yaml": `
version: 1
type: model
sql: SELECT 'IT' AS country
change_mode: patch
incremental: true
`,
		})
		testruntime.ReconcileParserAndWait(t, rt, instanceID)
		testruntime.RequireReconcileState(t, rt, instanceID, 3, 0, 0) // m3, mv3, project_settings

		// Verify that the model m3 was refreshed (patched)
		m3, err = ctrl.Get(context.Background(), &runtimev1.ResourceName{Kind: runtime.ResourceKindModel, Name: "m3"}, false)
		require.NoError(t, err)
		require.Greater(t, int(m3.Meta.StateVersion), initialVersionM3, "m3 was not refreshed in patch mode")
	})
}

// createTableAsSelect is a test utility for creating a table directly in an OLAP connector.
// It invokes a model executor directly without actually creating a model resource.
// This is useful for testing resources against pre-existing/external tables.
func createTableAsSelect(t *testing.T, rt *runtime.Runtime, instanceID, connector, name, sql string) {
	h, release, err := rt.AcquireHandle(context.Background(), instanceID, connector)
	require.NoError(t, err)
	defer release()
	opts := &drivers.ModelExecutorOptions{
		Env:                         &drivers.ModelEnv{},
		ModelName:                   name,
		InputHandle:                 h,
		InputConnector:              connector,
		PreliminaryInputProperties:  map[string]any{"sql": sql},
		OutputHandle:                h,
		OutputConnector:             connector,
		PreliminaryOutputProperties: map[string]any{"table": name},
	}
	me, err := h.AsModelExecutor(instanceID, opts)
	require.NoError(t, err)
	_, err = me.Execute(context.Background(), &drivers.ModelExecuteOptions{
		ModelExecutorOptions: opts,
		InputProperties:      opts.PreliminaryInputProperties,
		OutputProperties:     opts.PreliminaryOutputProperties,
	})
	require.NoError(t, err)
}

func TestListResourcesWithDenyAllSecurity(t *testing.T) {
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

security:
  access: "'{{ .user.domain }}' = 'rilldata.com'"
`,
			"e1.yaml": `
type: explore
metrics_view: mv1
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	server, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	// A user who is allowed to see the resources.
	ctx := auth.WithClaims(context.Background(), &runtime.SecurityClaims{
		UserAttributes: map[string]any{"admin": false, "domain": "rilldata.com"},
		Permissions:    []runtime.Permission{runtime.ReadObjects},
	})
	res, err := server.ListResources(ctx, &runtimev1.ListResourcesRequest{InstanceId: instanceID})
	require.NoError(t, err)
	require.NotEmpty(t, res.Resources)
	require.False(t, res.Initializing)

	// A user whose security policies deny every resource.
	// The response is empty, but initializing must still report that the instance is done building.
	ctx = auth.WithClaims(context.Background(), &runtime.SecurityClaims{
		UserAttributes: map[string]any{"admin": false, "domain": "notrilldata.com"},
		Permissions:    []runtime.Permission{runtime.ReadObjects},
	})
	res, err = server.ListResources(ctx, &runtimev1.ListResourcesRequest{InstanceId: instanceID})
	require.NoError(t, err)
	require.Empty(t, res.Resources)
	require.False(t, res.Initializing)

	// The flag is also set when the request filters by kind, which excludes the project parser.
	res, err = server.ListResources(ctx, &runtimev1.ListResourcesRequest{
		InstanceId: instanceID,
		Kind:       runtime.ResourceKindExplore,
	})
	require.NoError(t, err)
	require.Empty(t, res.Resources)
	require.False(t, res.Initializing)
}

// TestListSkillsAndTranslationsWithDashboardRestriction tests that claims limited to a single dashboard, such as those of an embed of one dashboard,
// can list the project's translations, since they localize the dashboard,
// and the project's skills if they can use AI, since the dashboard's AI chat lists them in its "/" picker.
func TestListSkillsAndTranslationsWithDashboardRestriction(t *testing.T) {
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
			"e1.yaml": `
type: explore
metrics_view: mv1
`,
			"c1.yaml": `
type: canvas
rows:
- items:
  - kpi_grid:
      metrics_view: mv1
      measures: [count]
`,
			"skills/glossary/SKILL.md": `---
description: Business glossary.
agents: [analyst]
---

ARPU excludes trial users.`,
			"locales/es.json": `{"count": "Recuento"}`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 8, 0, 0)

	srv, err := server.NewServer(t.Context(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	for _, dashboard := range []*runtimev1.ResourceName{
		{Kind: runtime.ResourceKindExplore, Name: "e1"},
		{Kind: runtime.ResourceKindCanvas, Name: "c1"},
	} {
		t.Run(dashboard.Kind, func(t *testing.T) {
			// list lists resources of a kind with claims limited to the dashboard, like the runtime JWT the admin service issues for its iframe (see GetIFrame).
			list := func(kind string, permissions ...runtime.Permission) []*runtimev1.Resource {
				ctx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{
					UserAttributes:  map[string]any{"embed": true},
					Permissions:     permissions,
					AdditionalRules: runtime.SecurityRulesForResources(true, []*runtimev1.ResourceName{dashboard}),
				})
				res, err := srv.ListResources(ctx, &runtimev1.ListResourcesRequest{InstanceId: instanceID, Kind: kind})
				require.NoError(t, err)
				return res.Resources
			}

			skills := list(runtime.ResourceKindSkill, runtime.ReadObjects, runtime.UseAI)
			require.Len(t, skills, 1)
			require.Equal(t, "glossary", skills[0].Meta.Name.Name)

			// Without the permission to use AI, the dashboard doesn't give access to skills.
			require.Empty(t, list(runtime.ResourceKindSkill, runtime.ReadObjects))

			// The dashboard gives access to translations regardless of the permission to use AI.
			translations := list(runtime.ResourceKindTranslation, runtime.ReadObjects)
			require.Len(t, translations, 1)
			require.Equal(t, "es", translations[0].Meta.Name.Name)
			require.Equal(t, map[string]string{"count": "Recuento"}, translations[0].GetTranslation().Spec.Messages)
		})
	}
}

// TestLocalizeResources tests that the resource APIs localize display names and descriptions with the project's translations for the requested locale,
// and that they return the defaults from the templates when the locale is empty or has no translation.
func TestLocalizeResources(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"m1.sql":    `SELECT 'US' AS country, 1 AS bid_floor`,
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
display_name: '{{ t "bids" "Bids" }}'
dimensions:
- column: country
  display_name: '{{ t "country" "Country" }}'
measures:
- name: avg_bid_floor
  expression: AVG(bid_floor)
  display_name: '{{ t "avg_bid_floor" "Avg Bid Floor" }}'
- name: secret
  expression: SUM(bid_floor)
  display_name: '{{ t "secret" "Secret" }}'
security:
  access: true
  exclude:
  - if: true
    names: [secret]
`,
			"e1.yaml": `
type: explore
metrics_view: mv1
display_name: '{{ t "bids_explore" "Bids Explore" }}'
`,
			"c1.yaml": `
type: canvas
display_name: '{{ t "bids_canvas" "Bids Canvas" }}'
rows:
- items:
  - kpi:
      metrics_view: mv1
      measure: avg_bid_floor
`,
			"locales/es.json":    `{"bids": "Pujas", "country": "País", "avg_bid_floor": "Precio mínimo medio", "secret": "Secreto", "bids_explore": "Explorar pujas", "bids_canvas": "Lienzo de pujas"}`,
			"locales/pt.json":    `{"bids": "Lances", "country": "País (pt)"}`,
			"locales/pt-BR.json": `{"bids": "Lances (BR)"}`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 9, 0, 0)

	srv, err := server.NewServer(t.Context(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)
	ctx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{Permissions: []runtime.Permission{runtime.ReadObjects, runtime.ReadAPI}})

	// names returns the display names of a metrics view spec, as "<metrics view>/<dimensions...>/<measures...>".
	names := func(spec *runtimev1.MetricsViewSpec) []string {
		res := []string{spec.DisplayName}
		for _, d := range spec.Dimensions {
			res = append(res, d.DisplayName)
		}
		for _, m := range spec.Measures {
			res = append(res, m.DisplayName)
		}
		return res
	}

	tt := []struct {
		locale string
		want   []string
	}{
		// Without a locale, the fields hold the defaults from the templates.
		{"", []string{"Bids", "Country", "Avg Bid Floor"}},
		// A locale without a translation falls back to the defaults.
		{"fr", []string{"Bids", "Country", "Avg Bid Floor"}},
		// The secret measure is excluded by security, so it's not localized nor returned.
		{"es", []string{"Pujas", "País", "Precio mínimo medio"}},
		// A regional locale falls back to the base language for keys it doesn't have.
		{"pt-BR", []string{"Lances (BR)", "País (pt)", "Avg Bid Floor"}},
		// A locale with more subtags falls back through each of its prefixes.
		{"pt-BR-x1", []string{"Lances (BR)", "País (pt)", "Avg Bid Floor"}},
	}
	for _, tc := range tt {
		t.Run(tc.locale, func(t *testing.T) {
			mvName := &runtimev1.ResourceName{Kind: runtime.ResourceKindMetricsView, Name: "mv1"}
			getRes, err := srv.GetResource(ctx, &runtimev1.GetResourceRequest{InstanceId: instanceID, Name: mvName, Locale: tc.locale})
			require.NoError(t, err)
			require.Equal(t, tc.want, names(getRes.Resource.GetMetricsView().Spec))
			require.Equal(t, tc.want, names(getRes.Resource.GetMetricsView().State.ValidSpec))

			listRes, err := srv.ListResources(ctx, &runtimev1.ListResourcesRequest{InstanceId: instanceID, Kind: runtime.ResourceKindMetricsView, Locale: tc.locale})
			require.NoError(t, err)
			require.Len(t, listRes.Resources, 1)
			require.Equal(t, tc.want, names(listRes.Resources[0].GetMetricsView().State.ValidSpec))

			exploreRes, err := srv.GetExplore(ctx, &runtimev1.GetExploreRequest{InstanceId: instanceID, Name: "e1", Locale: tc.locale})
			require.NoError(t, err)
			require.Equal(t, tc.want, names(exploreRes.MetricsView.GetMetricsView().State.ValidSpec))
			wantExplore := "Bids Explore"
			if tc.locale == "es" {
				wantExplore = "Explorar pujas"
			}
			require.Equal(t, wantExplore, exploreRes.Explore.GetExplore().State.ValidSpec.DisplayName)

			canvasRes, err := srv.ResolveCanvas(ctx, &runtimev1.ResolveCanvasRequest{InstanceId: instanceID, Canvas: "c1", Locale: tc.locale})
			require.NoError(t, err)
			require.Equal(t, tc.want, names(canvasRes.ReferencedMetricsViews["mv1"].GetMetricsView().State.ValidSpec))
			wantCanvas := "Bids Canvas"
			if tc.locale == "es" {
				wantCanvas = "Lienzo de pujas"
			}
			require.Equal(t, wantCanvas, canvasRes.Canvas.GetCanvas().State.ValidSpec.DisplayName)
		})
	}

	// Localization doesn't modify the resources in the catalog.
	getRes, err := srv.GetResource(ctx, &runtimev1.GetResourceRequest{InstanceId: instanceID, Name: &runtimev1.ResourceName{Kind: runtime.ResourceKindMetricsView, Name: "mv1"}})
	require.NoError(t, err)
	require.Equal(t, "Bids", getRes.Resource.GetMetricsView().Spec.DisplayName)
}
