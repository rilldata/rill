package ai_test

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/ai"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
)

// largeMetricsViewFiles returns a project with a small metrics view, "orders_small",
// and a generated one, "orders", with 100 dimensions and 800 measures, whose full spec exceeds the default maximum AI message size.
// It also returns the names of the dimensions and measures of "orders".
func largeMetricsViewFiles() (files map[string]string, dimensions, measures []string) {
	var model, mv strings.Builder
	model.WriteString("type: model\nmaterialize: true\nsql: |\n  SELECT '2025-01-01T00:00:00Z'::TIMESTAMP AS event_time, 100.0 AS amount")
	mv.WriteString("type: metrics_view\nmodel: orders\ntimeseries: event_time\ndimensions:\n")
	dimensions = append(dimensions, "event_time")
	for i := range 100 {
		name := fmt.Sprintf("customer_attribute_%03d", i)
		dimensions = append(dimensions, name)
		fmt.Fprintf(&model, ",\n    'v' AS %s", name)
		fmt.Fprintf(&mv, "- name: %s\n  column: %s\n", name, name)
	}
	mv.WriteString("measures:\n")
	for i := range 800 {
		name := fmt.Sprintf("revenue_segment_%03d", i)
		measures = append(measures, name)
		fmt.Fprintf(&mv, "- name: %s\n  expression: SUM(CASE WHEN amount > %d THEN amount ELSE 0 END) / NULLIF(COUNT(*), 0)\n", name, i)
		// Every eighth measure has a description that is longer than the brief form keeps.
		if i%8 == 0 {
			fmt.Fprintf(&mv, "  description: Average revenue per order, counting only the orders above the threshold %d. %s\n", i, strings.Repeat("More detail. ", 8))
		}
	}
	mv.WriteString(`
  exact_expression: SUM(CASE WHEN amount > 799 THEN amount ELSE 0 END) / NULLIF(COUNT(*) + 0, 0)
  display_name: Top Segment Revenue
  format_preset: currency_usd
- name: revenue_rolling_avg
  expression: AVG(revenue_segment_000)
  requires: [revenue_segment_000]
  window:
    order: event_time
    frame: RANGE BETWEEN INTERVAL 1 DAY PRECEDING AND CURRENT ROW
security:
  access: true
  exclude:
    - if: "'{{ .user.domain }}' != 'rilldata.com'"
      names: [revenue_segment_001]
`)

	files = map[string]string{
		"rill.yaml":           "",
		"models/orders.yaml":  model.String(),
		"metrics/orders.yaml": mv.String(),
		"metrics/orders_small.yaml": `
type: metrics_view
model: orders
timeseries: event_time
dimensions:
- name: customer_attribute_000
  column: customer_attribute_000
measures:
- name: revenue
  expression: SUM(amount)
`,
	}
	return files, dimensions, append(measures, "revenue_rolling_avg")
}

func TestGetMetricsView(t *testing.T) {
	files, dimensions, measures := largeMetricsViewFiles()
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{Files: files})
	testruntime.RequireReconcileState(t, rt, instanceID, 6, 0, 0)
	cfg, err := rt.InstanceConfig(t.Context(), instanceID)
	require.NoError(t, err)

	// fullSpec returns a metrics view's full spec in the shape the tool returns it.
	fullSpec := func(t *testing.T, name string) (map[string]any, int) {
		ctrl, err := rt.Controller(t.Context(), instanceID)
		require.NoError(t, err)
		r, err := ctrl.Get(t.Context(), &runtimev1.ResourceName{Kind: runtime.ResourceKindMetricsView, Name: name}, false)
		require.NoError(t, err)
		specJSON, err := protojson.Marshal(r.GetMetricsView().State.ValidSpec)
		require.NoError(t, err)
		var spec map[string]any
		require.NoError(t, json.Unmarshal(specJSON, &spec))
		return spec, len(specJSON)
	}

	t.Run("SmallIsReturnedInFull", func(t *testing.T) {
		res, content := getMetricsView(t, newSession(t, rt, instanceID), &ai.GetMetricsViewArgs{MetricsView: "orders_small"})
		want, _ := fullSpec(t, "orders_small")
		require.Equal(t, want, res.Spec)
		require.False(t, res.Compact)
		require.True(t, strings.HasPrefix(content, `{"spec":{`), "the result has no other properties")
	})

	t.Run("LargeIsCompact", func(t *testing.T) {
		// The full spec is larger than a tool result may be, so returning it as is would fail the call.
		_, fullSize := fullSpec(t, "orders")
		require.Greater(t, fullSize, int(cfg.AIMaxMessageSizeBytes))

		res, content := getMetricsView(t, newSession(t, rt, instanceID), &ai.GetMetricsViewArgs{MetricsView: "orders"})
		require.True(t, res.Compact)
		require.Contains(t, res.Note, "'fields'")
		require.NotContains(t, res.Note, "Descriptions are")
		require.Less(t, len(content), 64<<10)

		// The spec keeps its top-level properties, but the fields are listed as CSV, with what is needed to choose and query them.
		require.Equal(t, "event_time", res.Spec["timeDimension"])
		require.NotContains(t, res.Spec, "dimensions")
		require.NotContains(t, res.Spec, "measures")
		require.NotContains(t, res.Spec, "securityRules")
		require.NotContains(t, content, "CASE WHEN")

		dimNames, dims := compactFields(t, res.Dimensions)
		require.Equal(t, dimensions, dimNames)
		require.Equal(t, map[string]string{"name": "event_time", "type": "time"}, dims["event_time"])
		require.Equal(t, map[string]string{"name": "customer_attribute_000"}, dims["customer_attribute_000"])

		measureNames, ms := compactFields(t, res.Measures)
		require.Equal(t, measures, measureNames)
		require.Equal(t, map[string]string{
			"name":        "revenue_segment_000",
			"description": "Average revenue per order, counting only the orders above the threshold 0. " + strings.TrimSpace(strings.Repeat("More detail. ", 8)),
		}, ms["revenue_segment_000"])
		require.Equal(t, map[string]string{
			"name":                 "revenue_segment_799",
			"display_name":         "Top Segment Revenue",
			"has_exact_expression": "true",
		}, ms["revenue_segment_799"])
		require.Equal(t, map[string]string{"name": "revenue_rolling_avg", "required_dimensions": `[{"name":"event_time"}]`}, ms["revenue_rolling_avg"])
	})

	t.Run("FieldsAreReturnedInFull", func(t *testing.T) {
		s := newSession(t, rt, instanceID)
		res, _ := getMetricsView(t, s, &ai.GetMetricsViewArgs{MetricsView: "orders", Fields: []string{"revenue_segment_799", "customer_attribute_042"}})
		require.False(t, res.Compact)
		want, _ := fullSpec(t, "orders")
		require.Equal(t, []any{specField(want, "dimensions", "customer_attribute_042")}, res.Spec["dimensions"])
		require.Equal(t, []any{specField(want, "measures", "revenue_segment_799")}, res.Spec["measures"])
		require.Contains(t, specField(res.Spec, "measures", "revenue_segment_799")["expression"], "amount > 799")
		require.Contains(t, specField(res.Spec, "measures", "revenue_segment_799")["exactExpression"], "COUNT(*) + 0")

		_, err := s.CallTool(t.Context(), ai.RoleUser, ai.GetMetricsViewName, nil, &ai.GetMetricsViewArgs{MetricsView: "orders", Fields: []string{"revenue_segment_799", "profit"}})
		require.ErrorContains(t, err, "no dimension or measure named: profit")

		// Requested fields are returned in full up to the maximum message size, not just up to the budget for the whole spec.
		res, content := getMetricsView(t, s, &ai.GetMetricsViewArgs{MetricsView: "orders", Fields: measures[:400]})
		require.False(t, res.Compact)
		require.Greater(t, len(content), 64<<10)
		require.Equal(t, measures[:400], specFieldNames(res.Spec, "measures"))
		require.Contains(t, specField(res.Spec, "measures", "revenue_segment_399")["expression"], "amount > 399")

		// Beyond that, the call asks for fewer fields instead of returning them without their definitions.
		_, err = s.CallTool(t.Context(), ai.RoleUser, ai.GetMetricsViewName, nil, &ai.GetMetricsViewArgs{MetricsView: "orders", Fields: measures})
		require.ErrorContains(t, err, "request fewer fields")
	})

	t.Run("SecurityPolicyIsApplied", func(t *testing.T) {
		// The metrics view hides one measure from users outside the domain.
		s, err := ai.NewRunner(rt, activity.NewNoopClient()).Session(t.Context(), &ai.SessionOptions{
			InstanceID: instanceID,
			Claims: &runtime.SecurityClaims{
				UserID:         uuid.NewString(),
				UserAttributes: map[string]any{"domain": "example.com"},
				Permissions:    []runtime.Permission{runtime.ReadObjects},
			},
			UserAgent: "rill-evals",
		})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, s.Flush(context.Background())) })

		res, _ := getMetricsView(t, s, &ai.GetMetricsViewArgs{MetricsView: "orders"})
		require.True(t, res.Compact)
		names, _ := compactFields(t, res.Measures)
		require.Len(t, names, len(measures)-1)
		require.NotContains(t, names, "revenue_segment_001")

		_, err = s.CallTool(t.Context(), ai.RoleUser, ai.GetMetricsViewName, nil, &ai.GetMetricsViewArgs{MetricsView: "orders", Fields: []string{"revenue_segment_001"}})
		require.ErrorContains(t, err, "no dimension or measure named: revenue_segment_001")
	})

	t.Run("FallsBackToLessDetail", func(t *testing.T) {
		withMaxSize := func(t *testing.T, maxSize int) *ai.Session {
			rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
				Files:     files,
				Variables: map[string]string{"rill.ai.max_message_size_bytes": strconv.Itoa(maxSize)},
			})
			testruntime.RequireReconcileState(t, rt, instanceID, 6, 0, 0)
			return newSession(t, rt, instanceID)
		}

		// Each instance allows one byte less than the previous result took, which forces the next lower level of detail.
		_, content := getMetricsView(t, newSession(t, rt, instanceID), &ai.GetMetricsViewArgs{MetricsView: "orders"})
		var s *ai.Session
		for _, cut := range []int{100, 50, 25} {
			s = withMaxSize(t, len(content)-1)
			var res *ai.GetMetricsViewResult
			res, content = getMetricsView(t, s, &ai.GetMetricsViewArgs{MetricsView: "orders"})
			require.Contains(t, res.Note, fmt.Sprintf("Descriptions are cut to %d characters.", cut))
			names, ms := compactFields(t, res.Measures)
			require.Equal(t, measures, names)
			description := ms["revenue_segment_000"]["description"]
			require.Len(t, description, cut+3)
			require.True(t, strings.HasPrefix(description, "Average revenue per order") && strings.HasSuffix(description, "..."))
		}

		// Then descriptions are left out, but every field is still listed.
		s = withMaxSize(t, len(content)-1)
		res, content := getMetricsView(t, s, &ai.GetMetricsViewArgs{MetricsView: "orders"})
		require.Contains(t, res.Note, "Descriptions are left out.")
		names, ms := compactFields(t, res.Measures)
		require.Equal(t, measures, names)
		require.Equal(t, map[string]string{"name": "revenue_segment_000"}, ms["revenue_segment_000"])
		require.Equal(t, "Top Segment Revenue", ms["revenue_segment_799"]["display_name"])

		// Then display names are left out too, keeping only what is needed to query the fields.
		s = withMaxSize(t, len(content)-1)
		res, content = getMetricsView(t, s, &ai.GetMetricsViewArgs{MetricsView: "orders"})
		require.Contains(t, res.Note, "Descriptions and display names are left out.")
		dimNames, dims := compactFields(t, res.Dimensions)
		require.Equal(t, dimensions, dimNames)
		require.Equal(t, "time", dims["event_time"]["type"])
		names, ms = compactFields(t, res.Measures)
		require.Equal(t, measures, names)
		require.Equal(t, map[string]string{"name": "revenue_segment_799", "has_exact_expression": "true"}, ms["revenue_segment_799"])
		require.Equal(t, `[{"name":"event_time"}]`, ms["revenue_rolling_avg"]["required_dimensions"])

		// The full definition of specific fields is still available.
		res, _ = getMetricsView(t, s, &ai.GetMetricsViewArgs{MetricsView: "orders", Fields: []string{"revenue_segment_000"}})
		require.False(t, res.Compact)
		require.Contains(t, specField(res.Spec, "measures", "revenue_segment_000")["expression"], "amount > 0")

		// When not even the names fit, the call fails as before.
		_, err := withMaxSize(t, len(content)-1).CallTool(t.Context(), ai.RoleUser, ai.GetMetricsViewName, nil, &ai.GetMetricsViewArgs{MetricsView: "orders"})
		require.ErrorContains(t, err, "too large")
	})

	// The analyst agent pre-invokes get_metrics_view for the dashboard's metrics view, and gets the compact form instead of an error.
	// It can then ask for the full definition of the fields it needs.
	t.Run("AnalystAgent", func(t *testing.T) {
		script := &scriptedAIService{turns: []turnFunc{
			toolCallTurn(ai.GetMetricsViewName, map[string]any{"metrics_view": "orders", "fields": []any{"revenue_segment_042"}}),
			textTurn("done"),
		}}
		s := newSession(t, rt, instanceID)
		s.SetLLM(func(_ context.Context) (drivers.AIService, func(), error) {
			return script, func() {}, nil
		})

		res, err := s.CallTool(t.Context(), ai.RoleUser, ai.AnalystAgentName, nil, &ai.AnalystAgentArgs{Prompt: "How is revenue segment 42 calculated?", Explore: "orders"})
		require.NoError(t, err)
		require.Contains(t, script.tools[0], ai.GetMetricsViewName)

		var results []*ai.Message
		for _, call := range s.Messages(ai.FilterByParent(res.Call.ID), ai.FilterByType(ai.MessageTypeCall), ai.FilterByTool(ai.GetMetricsViewName)) {
			result, ok := s.Message(ai.FilterByParent(call.ID), ai.FilterByType(ai.MessageTypeResult))
			require.True(t, ok)
			require.Equal(t, ai.MessageContentTypeJSON, result.ContentType)
			results = append(results, result)
		}
		require.Len(t, results, 2)
		require.Contains(t, results[0].Content, `"compact":true`)
		require.Contains(t, results[0].Content, `\nrevenue_segment_799,`)
		require.NotContains(t, results[0].Content, `"expression"`)
		require.Contains(t, results[1].Content, `"revenue_segment_042"`)
		require.Contains(t, results[1].Content, `"expression"`)
	})
}

// getMetricsView calls the get_metrics_view tool and returns its result along with the result's JSON content.
func getMetricsView(t *testing.T, s *ai.Session, args *ai.GetMetricsViewArgs) (*ai.GetMetricsViewResult, string) {
	var res *ai.GetMetricsViewResult
	call, err := s.CallTool(t.Context(), ai.RoleUser, ai.GetMetricsViewName, &res, args)
	require.NoError(t, err)
	return res, call.Result.Content
}

// compactFields parses the CSV list of dimensions or measures in a compact get_metrics_view result.
// It returns the fields' names in order and each field's non-blank columns, by field name.
func compactFields(t *testing.T, s string) ([]string, map[string]map[string]string) {
	records, err := csv.NewReader(strings.NewReader(s)).ReadAll()
	require.NoError(t, err)
	var names []string
	fields := make(map[string]map[string]string)
	for _, record := range records[1:] {
		f := make(map[string]string)
		for i, col := range records[0] {
			if record[i] != "" {
				f[col] = record[i]
			}
		}
		names = append(names, record[0])
		fields[record[0]] = f
	}
	return names, fields
}

// specFieldNames returns the names of the dimensions or measures in a metrics view spec returned by get_metrics_view.
func specFieldNames(spec map[string]any, kind string) []string {
	var names []string
	for _, f := range spec[kind].([]any) {
		names = append(names, f.(map[string]any)["name"].(string))
	}
	return names
}

// specField returns a dimension or measure in a metrics view spec returned by get_metrics_view.
func specField(spec map[string]any, kind, name string) map[string]any {
	for _, f := range spec[kind].([]any) {
		if f := f.(map[string]any); f["name"] == name {
			return f
		}
	}
	return nil
}

// TestAnalystAgentLocale tests that the analyst agent's tools localize display names with the project's translations for the locale in its args.
func TestAnalystAgentLocale(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{Files: map[string]string{
		"rill.yaml": "",
		"m1.sql":    `SELECT 1 AS bid_floor`,
		"mv1.yaml": `
type: metrics_view
version: 1
model: m1
display_name: '{{ t "bids" "Bids" }}'
measures:
- name: avg_bid_floor
  expression: AVG(bid_floor)
  display_name: '{{ t "avg_bid_floor" "Avg Bid Floor" }}'
`,
		"locales/es.json": `{"bids": "Pujas", "avg_bid_floor": "Precio mínimo medio"}`,
	}})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	script := &scriptedAIService{turns: []turnFunc{
		toolCallTurn(ai.GetMetricsViewName, map[string]any{"metrics_view": "mv1"}),
		textTurn("done"),
	}}
	s := newSession(t, rt, instanceID)
	s.SetLLM(func(_ context.Context) (drivers.AIService, func(), error) {
		return script, func() {}, nil
	})

	res, err := s.CallTool(t.Context(), ai.RoleUser, ai.AnalystAgentName, nil, &ai.AnalystAgentArgs{Prompt: "What is the average bid floor?", Locale: "es"})
	require.NoError(t, err)

	// resultOf returns the content of the analyst's first call to a tool.
	resultOf := func(tool string) string {
		call, ok := s.Message(ai.FilterByParent(res.Call.ID), ai.FilterByType(ai.MessageTypeCall), ai.FilterByTool(tool))
		require.True(t, ok, "missing call to %q", tool)
		result, ok := s.Message(ai.FilterByParent(call.ID), ai.FilterByType(ai.MessageTypeResult))
		require.True(t, ok)
		return result.Content
	}
	// The analyst pre-invokes list_metrics_views, and the LLM invokes get_metrics_view.
	require.Contains(t, resultOf(ai.ListMetricsViewsName), `"Pujas"`)
	require.Contains(t, resultOf(ai.GetMetricsViewName), `"Precio mínimo medio"`)
}
