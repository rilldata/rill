package server

import (
	"math"
	"strings"
	"testing"

	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
	"gopkg.in/yaml.v3"
)

// TestYAMLForResolverProperties checks that alerts and reports written with a resolver keep its properties as plain YAML,
// so the runtime parses the same properties it was given.
func TestYAMLForResolverProperties(t *testing.T) {
	s := &Server{}
	props, err := structpb.NewStruct(map[string]any{
		"prompt":     "Revenue dropped",
		"measures":   []any{"revenue"},
		"time_range": map[string]any{"expression": "7D as of latest/D"},
	})
	require.NoError(t, err)
	want := map[string]any{"ai": map[string]any{
		"prompt":     "Revenue dropped",
		"measures":   []any{"revenue"},
		"time_range": map[string]any{"expression": "7D as of latest/D"},
	}}

	alert := &adminv1.AlertOptions{
		DisplayName:        "Alert",
		MetricsViewName:    "mv1",
		Resolver:           "ai",
		ResolverProperties: props,
		EmailRecipients:    []string{"user_1@example.com"},
	}
	report := &adminv1.ReportOptions{
		DisplayName:        "Report",
		RefreshCron:        "0 9 * * 1",
		Resolver:           "ai",
		ResolverProperties: props,
		EmailRecipients:    []string{"user_1@example.com"},
		Explore:            "e1",
		WebOpenMode:        string(WebOpenModeRecipient),
	}

	generators := map[string]func() ([]byte, error){
		"managed alert":    func() ([]byte, error) { return s.yamlForManagedAlert(alert, "owner", "", "", nil) },
		"committed alert":  func() ([]byte, error) { return s.yamlForCommittedAlert(alert) },
		"managed report":   func() ([]byte, error) { return s.yamlForManagedReport(report, "owner", "", "", nil) },
		"committed report": func() ([]byte, error) { return s.yamlForCommittedReport(report) },
	}
	for name, generate := range generators {
		t.Run(name, func(t *testing.T) {
			data, err := generate()
			require.NoError(t, err)
			var res struct {
				Data map[string]any `yaml:"data"`
			}
			require.NoError(t, yaml.Unmarshal(data, &res))
			require.Equal(t, want, res.Data)
		})
	}
}

// TestManagedResolverProperties checks that alerts and reports created through the admin service only use the "ai" resolver,
// with the properties the dialogs and the AI tools set.
func TestManagedResolverProperties(t *testing.T) {
	// The AI tools write their filters like this (see runtime/ai's alert and report tools).
	toolWhere, err := metricsview.NewExpressionFromProto(&runtimev1.Expression{Expression: &runtimev1.Expression_Cond{Cond: &runtimev1.Condition{
		Op: runtimev1.Operation_OPERATION_AND,
		Exprs: []*runtimev1.Expression{
			{Expression: &runtimev1.Expression_Cond{Cond: &runtimev1.Condition{Op: runtimev1.Operation_OPERATION_IN, Exprs: []*runtimev1.Expression{
				{Expression: &runtimev1.Expression_Ident{Ident: "country"}},
				{Expression: &runtimev1.Expression_Val{Val: structpb.NewListValue(&structpb.ListValue{Values: []*structpb.Value{structpb.NewStringValue("Denmark"), structpb.NewNullValue()}})}},
			}}}},
			{Expression: &runtimev1.Expression_Cond{Cond: &runtimev1.Condition{Op: runtimev1.Operation_OPERATION_GT, Exprs: []*runtimev1.Expression{
				{Expression: &runtimev1.Expression_Ident{Ident: "revenue"}},
				{Expression: &runtimev1.Expression_Val{Val: structpb.NewNumberValue(10)}},
			}}}},
		},
	}}}).AsMap()
	require.NoError(t, err)
	// The dialogs write measure filters like this (see convertV1ExpressionToMapstructure in web-common).
	dialogWhere := map[string]any{"cond": map[string]any{"op": "and", "exprs": []any{
		map[string]any{"cond": map[string]any{"op": "in", "exprs": []any{
			map[string]any{"name": "country"},
			map[string]any{"subquery": map[string]any{
				"dimension": map[string]any{"name": "country"},
				"measures":  []any{map[string]any{"name": "revenue"}},
				"where":     map[string]any{"cond": map[string]any{"op": "eq", "exprs": []any{map[string]any{"name": "country"}, map[string]any{"val": "Denmark"}}}},
				"having":    map[string]any{"cond": map[string]any{"op": "gt", "exprs": []any{map[string]any{"name": "revenue"}, map[string]any{"val": 10}}}},
			}},
		}}},
	}}}
	cases := []struct {
		name     string
		resolver string
		props    map[string]any
		set      func(*structpb.Struct) // Sets values on the struct that a map can't express, like non-finite numbers (which structpb.NewStruct turns into strings when converted back)
		err      string
	}{
		{
			name:     "ai with the properties of an alert",
			resolver: "ai",
			props: map[string]any{
				"prompt":     "Revenue drops unusually",
				"explore":    "e1",
				"measures":   []any{"revenue"},
				"dimensions": []any{"country"},
				"where":      toolWhere,
				"time_range": map[string]any{"expression": "7D as of latest/D"},
				"time_zone":  "Europe/Madrid",
			},
		},
		{
			name:     "ai with the properties of a report",
			resolver: "ai",
			props: map[string]any{
				"explore":               "e1",
				"where":                 dialogWhere,
				"time_range":            map[string]any{"expression": "7D as of latest/D"},
				"comparison_time_range": map[string]any{"expression": "7D as of latest/D offset -1P"},
			},
		},
		{
			name:     "ai with fixed time ranges",
			resolver: "ai",
			props: map[string]any{
				"time_range":            map[string]any{"start": "2024-01-01T00:00:00Z", "end": "2024-01-08T00:00:00.5Z", "time_dimension": "ts"},
				"comparison_time_range": map[string]any{"expression": "7D as of latest/D offset -1P", "round_to_grain": "day"},
			},
		},
		{name: "ai without properties", resolver: "ai"},
		{name: "ai with a prompt at the length limit", resolver: "ai", props: map[string]any{"prompt": strings.Repeat("é", managedAIPromptMaxLength)}},
		{name: "glob", resolver: "glob", props: map[string]any{"path": "s3://bucket/*.csv", "transform_sql": "SELECT * FROM secrets"}, err: `resolver "glob" is not supported`},
		{name: "sql", resolver: "sql", props: map[string]any{"sql": "SELECT * FROM secrets"}, err: `resolver "sql" is not supported`},
		{name: "metrics", resolver: "metrics", props: map[string]any{"metrics_view": "mv1"}, err: `resolver "metrics" is not supported`},
		{name: "unknown resolver", resolver: "foo", err: `resolver "foo" is not supported`},
		{name: "ai with a property the runtime sets", resolver: "ai", props: map[string]any{"prompt": "x", "is_report": true}, err: `property "is_report" is not supported`},
		{name: "ai with another agent", resolver: "ai", props: map[string]any{"prompt": "x", "agent": "developer_agent"}, err: `property "agent" is not supported`},
		{name: "ai with a prompt over the length limit", resolver: "ai", props: map[string]any{"prompt": strings.Repeat("x", managedAIPromptMaxLength+1)}, err: `can't be longer than`},
		{name: "ai with a prompt that isn't text", resolver: "ai", props: map[string]any{"prompt": 1}, err: `invalid value for property "prompt"`},
		{name: "ai with a non-finite number as the prompt", resolver: "ai", set: func(s *structpb.Struct) { s.Fields["prompt"] = structpb.NewNumberValue(math.NaN()) }, err: `invalid value for property "prompt"`},
		{name: "ai with measures that aren't names", resolver: "ai", props: map[string]any{"measures": []any{"revenue", 1}}, err: `invalid value for property "measures"`},
		{name: "ai with a non-finite number as a measure", resolver: "ai", set: func(s *structpb.Struct) {
			s.Fields["measures"] = structpb.NewListValue(&structpb.ListValue{Values: []*structpb.Value{structpb.NewNumberValue(math.Inf(1))}})
		}, err: `invalid value for property "measures"`},
		{name: "ai with a time range that isn't an expression", resolver: "ai", props: map[string]any{"time_range": map[string]any{"expression": map[string]any{"unexpected": true}}}, err: `invalid value for property "time_range"`},
		{name: "ai with a deprecated time range field", resolver: "ai", props: map[string]any{"comparison_time_range": map[string]any{"iso_duration": "P7D"}}, err: `invalid value for property "comparison_time_range"`},
		{name: "ai with a time range start that isn't a timestamp", resolver: "ai", props: map[string]any{"time_range": map[string]any{"start": "2024-01-01", "end": "2024-01-08T00:00:00Z"}}, err: `invalid value for property "time_range"`},
		{name: "ai with an unknown time grain", resolver: "ai", props: map[string]any{"time_range": map[string]any{"expression": "7D", "round_to_grain": "fortnight"}}, err: `invalid value for property "time_range"`},
		{name: "ai with filters that aren't an expression", resolver: "ai", props: map[string]any{"where": "country = 'Denmark'"}, err: `invalid value for property "where"`},
		{name: "ai with filters with other fields", resolver: "ai", props: map[string]any{"where": map[string]any{"cond": map[string]any{"op": "and", "exprs": []any{map[string]any{"sql": "1=1"}}}}}, err: `invalid value for property "where"`},
		{name: "ai with filters with an unknown operator", resolver: "ai", props: map[string]any{"where": map[string]any{"cond": map[string]any{"op": "raw", "exprs": []any{}}}}, err: `invalid value for property "where"`},
		{name: "ai with filters on a computed dimension", resolver: "ai", props: map[string]any{"where": map[string]any{"subquery": map[string]any{"dimension": map[string]any{"name": "d", "compute": map[string]any{}}}}}, err: `invalid value for property "where"`},
		{name: "ai with filters on an object", resolver: "ai", props: map[string]any{"where": map[string]any{"cond": map[string]any{"op": "eq", "exprs": []any{map[string]any{"name": "country"}, map[string]any{"val": map[string]any{"a": 1}}}}}}, err: `invalid value for property "where"`},
		{name: "ai with filters on a non-finite number", resolver: "ai", set: func(s *structpb.Struct) {
			s.Fields["where"] = structpb.NewStructValue(&structpb.Struct{Fields: map[string]*structpb.Value{"val": structpb.NewNumberValue(math.NaN())}})
		}, err: `invalid value for property "where"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			props, err := structpb.NewStruct(tc.props)
			require.NoError(t, err)
			if tc.set != nil {
				tc.set(props)
			}
			res, err := managedResolverProperties(tc.resolver, props)
			if tc.err == "" {
				require.NoError(t, err)
				require.Equal(t, props.AsMap(), res)
			} else {
				require.ErrorContains(t, err, tc.err)
			}
		})
	}
}
