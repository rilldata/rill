package ai_test

import (
	"context"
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
	return files, dimensions, measures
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
		require.Less(t, len(content), 64<<10)

		// Every dimension and measure is listed, with what is needed to choose and query them.
		require.Equal(t, dimensions, specFieldNames(res.Spec, "dimensions"))
		require.Equal(t, measures, specFieldNames(res.Spec, "measures"))
		require.Equal(t, map[string]any{
			"name":              "event_time",
			"type":              "DIMENSION_TYPE_TIME",
			"smallestTimeGrain": "TIME_GRAIN_SECOND",
			"dataType":          map[string]any{"code": "CODE_TIMESTAMP"},
		}, specField(res.Spec, "dimensions", "event_time"))
		require.Equal(t, map[string]any{
			"name":     "customer_attribute_000",
			"dataType": map[string]any{"code": "CODE_STRING"},
		}, specField(res.Spec, "dimensions", "customer_attribute_000"))
		require.Equal(t, map[string]any{
			"name":        "revenue_segment_000",
			"description": "Average revenue per order, counting only the orders above the threshold 0. " + strings.TrimSpace(strings.Repeat("More detail. ", 8)),
		}, specField(res.Spec, "measures", "revenue_segment_000"))
		// A measure with an exact expression is flagged, without the expression's SQL.
		require.Equal(t, map[string]any{
			"name":               "revenue_segment_799",
			"displayName":        "Top Segment Revenue",
			"formatPreset":       "currency_usd",
			"hasExactExpression": true,
		}, specField(res.Spec, "measures", "revenue_segment_799"))
		require.NotContains(t, content, "CASE WHEN")
		require.NotContains(t, content, "securityRules")
		require.Equal(t, "event_time", res.Spec["timeDimension"])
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
		names := specFieldNames(res.Spec, "measures")
		require.Len(t, names, len(measures)-1)
		require.NotContains(t, names, "revenue_segment_001")

		_, err = s.CallTool(t.Context(), ai.RoleUser, ai.GetMetricsViewName, nil, &ai.GetMetricsViewArgs{MetricsView: "orders", Fields: []string{"revenue_segment_001"}})
		require.ErrorContains(t, err, "no dimension or measure named: revenue_segment_001")
	})

	t.Run("FallsBackToLessDetail", func(t *testing.T) {
		// Each instance allows one byte less than the previous result took, which forces the next lower level of detail.
		_, content := getMetricsView(t, newSession(t, rt, instanceID), &ai.GetMetricsViewArgs{MetricsView: "orders"})
		withMaxSize := func(t *testing.T, maxSize int) *ai.Session {
			rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
				Files:     files,
				Variables: map[string]string{"rill.ai.max_message_size_bytes": strconv.Itoa(maxSize)},
			})
			testruntime.RequireReconcileState(t, rt, instanceID, 6, 0, 0)
			return newSession(t, rt, instanceID)
		}

		// Long descriptions are truncated first.
		res, content := getMetricsView(t, withMaxSize(t, len(content)-1), &ai.GetMetricsViewArgs{MetricsView: "orders"})
		require.True(t, res.Compact)
		require.Contains(t, res.Note, "descriptions truncated")
		require.Equal(t, measures, specFieldNames(res.Spec, "measures"))
		description := specField(res.Spec, "measures", "revenue_segment_000")["description"].(string)
		require.Len(t, description, 103)
		require.True(t, strings.HasPrefix(description, "Average revenue per order") && strings.HasSuffix(description, "..."))

		// Then only the names are kept, along with the type of the time dimension.
		s := withMaxSize(t, len(content)-1)
		res, content = getMetricsView(t, s, &ai.GetMetricsViewArgs{MetricsView: "orders"})
		require.True(t, res.Compact)
		require.Contains(t, res.Note, "only the names")
		require.Equal(t, dimensions, specFieldNames(res.Spec, "dimensions"))
		require.Equal(t, measures, specFieldNames(res.Spec, "measures"))
		require.Equal(t, map[string]any{"name": "revenue_segment_000"}, specField(res.Spec, "measures", "revenue_segment_000"))
		require.Equal(t, "DIMENSION_TYPE_TIME", specField(res.Spec, "dimensions", "event_time")["type"])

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
		require.Contains(t, results[0].Content, `"revenue_segment_799"`)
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
