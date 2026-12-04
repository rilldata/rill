package server

import (
	"strings"
	"testing"

	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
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

// TestValidateManagedResolver checks that alerts and reports created through the admin service only use the "ai" resolver,
// with the properties the dialogs and the AI tools set.
func TestValidateManagedResolver(t *testing.T) {
	cases := []struct {
		name     string
		resolver string
		props    map[string]any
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
				"where":      map[string]any{"cond": map[string]any{"op": "eq", "exprs": []any{map[string]any{"name": "country"}, map[string]any{"val": "Denmark"}}}},
				"time_range": map[string]any{"expression": "7D as of latest/D"},
				"time_zone":  "Europe/Madrid",
			},
		},
		{
			name:     "ai with the properties of a report",
			resolver: "ai",
			props: map[string]any{
				"explore":               "e1",
				"time_range":            map[string]any{"expression": "7D as of latest/D"},
				"comparison_time_range": map[string]any{"expression": "7D as of latest/D offset -1P"},
			},
		},
		{name: "ai without properties", resolver: "ai"},
		{name: "glob", resolver: "glob", props: map[string]any{"path": "s3://bucket/*.csv", "transform_sql": "SELECT * FROM secrets"}, err: `resolver "glob" is not supported`},
		{name: "sql", resolver: "sql", props: map[string]any{"sql": "SELECT * FROM secrets"}, err: `resolver "sql" is not supported`},
		{name: "metrics", resolver: "metrics", props: map[string]any{"metrics_view": "mv1"}, err: `resolver "metrics" is not supported`},
		{name: "unknown resolver", resolver: "foo", err: `resolver "foo" is not supported`},
		{name: "ai with a property the runtime sets", resolver: "ai", props: map[string]any{"prompt": "x", "is_report": true}, err: `property "is_report" is not supported`},
		{name: "ai with another agent", resolver: "ai", props: map[string]any{"prompt": "x", "agent": "developer_agent"}, err: `property "agent" is not supported`},
		{name: "ai with a prompt that isn't text", resolver: "ai", props: map[string]any{"prompt": 1}, err: `invalid value for property "prompt"`},
		{name: "ai with measures that aren't names", resolver: "ai", props: map[string]any{"measures": []any{"revenue", 1}}, err: `invalid value for property "measures"`},
		{name: "ai with filters that aren't an expression", resolver: "ai", props: map[string]any{"where": "country = 'Denmark'"}, err: `invalid value for property "where"`},
		{name: "ai with a prompt at the length limit", resolver: "ai", props: map[string]any{"prompt": strings.Repeat("é", managedAIPromptMaxLength)}},
		{name: "ai with a prompt over the length limit", resolver: "ai", props: map[string]any{"prompt": strings.Repeat("x", managedAIPromptMaxLength+1)}, err: `can't be longer than`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			props, err := structpb.NewStruct(tc.props)
			require.NoError(t, err)
			err = validateManagedResolver(tc.resolver, props)
			if tc.err == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.err)
			}
		})
	}
}
