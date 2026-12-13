package runtime

import (
	"encoding/json"
	"strings"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers/clickhouse"
	"github.com/rilldata/rill/runtime/drivers/duckdb"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestResolveMetricsView(t *testing.T) {
	type args struct {
		attr map[string]any
		mv   *runtimev1.MetricsViewSpec
	}
	tests := []struct {
		name            string
		args            args
		wantAccess      bool
		wantRowFilter   string
		wantFieldAccess map[string]bool
		wantErr         bool
		errMsgContains  string
	}{
		{
			name: "test_domain",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"test"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "{{.user.admin}}", Allow: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "domain = '{{.user.domain}}'"}}},
					},
				},
			},
			wantAccess:    true,
			wantRowFilter: "domain = 'rilldata.com'",
			wantErr:       false,
		},
		{
			name: "test_group",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"test"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "'{{.user.domain}}' = 'rilldata.com'", Allow: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "groups IN ('{{ .user.groups | join \"', '\" }}')"}}},
					},
				},
			},
			wantAccess:    true,
			wantRowFilter: "groups IN ('test')",
			wantErr:       false,
		},
		{
			name: "test_groups",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"g1", "g2"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "'{{.user.domain}}' = 'rilldata.com'", Allow: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "groups IN ('{{ .user.groups | join \"', '\" }}')"}}},
					},
				},
			},
			wantAccess:    true,
			wantRowFilter: "groups IN ('g1', 'g2')",
			wantErr:       false,
		},
		{
			name: "test_no_groups",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": nil,
					"admin":  false,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "{{.user.admin}}", Allow: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "groups IN ('{{ .user.groups | join \"', '\" }}')"}}},
					},
				},
			},
			wantAccess:    false,
			wantRowFilter: "groups IN ('')",
			wantErr:       false,
		},
		{
			name: "test_include",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"all"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "'{{.user.domain}}' = 'rilldata.com'", Allow: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "groups IN ('{{ .user.groups | join \"', '\" }}')"}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'test.com'",
							Allow:               true,
							Fields:              []string{"col1"},
						}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'rilldata.com'",
							Allow:               true,
							Fields:              []string{"col2"},
						}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "{{.user.admin}}",
							Allow:               true,
							Fields:              []string{"col3"},
						}}},
					},
				},
			},
			wantAccess:      true,
			wantFieldAccess: map[string]bool{"col2": true, "col3": true},
			wantRowFilter:   "groups IN ('all')",
			wantErr:         false,
		},
		{
			name: "test_include_list",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"all"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "'{{.user.domain}}' = 'rilldata.com'", Allow: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "groups IN ('{{ .user.groups | join \"', '\" }}')"}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'test.com'",
							Allow:               true,
							Fields:              []string{"col1", "col2"},
						}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'rilldata.com'",
							Allow:               true,
							Fields:              []string{"col2"},
						}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "{{.user.admin}}",
							Allow:               true,
							Fields:              []string{"col3"},
						}}},
					},
				},
			},
			wantAccess:      true,
			wantFieldAccess: map[string]bool{"col2": true, "col3": true},
			wantRowFilter:   "groups IN ('all')",
			wantErr:         false,
		},
		{
			name: "test_include_empty_condition",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"all"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "",
							Allow:               true,
							Fields:              []string{"col1"},
						}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'rilldata.com'",
							Allow:               true,
							Fields:              []string{"col2"},
						}}},
					},
				},
			},
			wantAccess:      false,
			wantFieldAccess: map[string]bool{"col1": true, "col2": true},
		},
		{
			name: "test_no_include_matched",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@gmail.com",
					"domain": "gmail.com",
					"groups": []any{"test"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'test.com'",
							Allow:               true,
							Fields:              []string{"col1", "col2"},
						}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'rilldata.com'",
							Allow:               true,
							Fields:              []string{"col2"},
						}}},
					},
				},
			},
			wantFieldAccess: map[string]bool{},
		},
		{
			name: "test_exclude",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"all"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'test.com'",
							Allow:               false,
							Fields:              []string{"col1", "col2"},
						}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'rilldata.com'",
							Allow:               false,
							Fields:              []string{"col2"},
						}}},
					},
				},
			},
			wantFieldAccess: map[string]bool{"col2": false},
			wantErr:         false,
		},
		{
			name: "test_exclude_list",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"all"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'test.com'",
							Allow:               false,
							Fields:              []string{"col1", "col2"},
						}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' != 'rilldata.com'",
							Allow:               false,
							Fields:              []string{"col3"},
						}}},
					},
				},
			},
			wantFieldAccess: map[string]bool{},
			wantErr:         false,
		},
		{
			name: "test_deny_precedence",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"test"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
						{Name: "col1"},
						{Name: "col2"},
					},
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							Allow:     true,
							AllFields: true,
						}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'test.com'",
							Allow:               false,
							Fields:              []string{"col1", "col2"},
						}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'rilldata.com'",
							Allow:               false,
							Fields:              []string{"col2"},
						}}},
					},
				},
			},
			wantFieldAccess: map[string]bool{"col1": true, "col2": false},
			wantErr:         false,
		},
		{
			name: "test_no_exclude_matched",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@gmail.com",
					"domain": "gmail.com",
					"groups": []any{"test"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
						{Name: "col1"},
						{Name: "col2"},
					},
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							Allow:     true,
							AllFields: true,
						}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'test.com'",
							Allow:               false,
							Fields:              []string{"col1", "col2"},
						}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
							ConditionExpression: "'{{.user.domain}}' = 'rilldata.com'",
							Allow:               false,
							Fields:              []string{"col2"},
						}}},
					},
				},
			},
			wantFieldAccess: map[string]bool{"col1": true, "col2": true},
			wantErr:         false,
		},
		{
			name: "test_empty_Security",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"all"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{},
			},
			wantAccess: true,
			wantErr:    false,
		},
		{
			name: "test_nil_Security",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"all"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{},
			},
			wantAccess: true,
			wantErr:    false,
		},
		{
			name: "test_empty_user_attr",
			args: args{
				attr: nil,
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "'{{.user.domain}}' = 'rilldata.com'", Allow: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "domain = '{{.user.domain}}'"}}},
					},
				},
			},
			wantAccess:    false,
			wantRowFilter: "domain = '<no value>'",
			wantErr:       false,
		},
		{
			name: "test_empty_access",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"all"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "domain = '{{.user.domain}}'"}}},
					},
				},
			},
			wantAccess:    false,
			wantRowFilter: "domain = 'rilldata.com'",
			wantErr:       false,
		},
		{
			name: "test_composite_condition_1",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@exclude.com",
					"domain": "exclude.com",
					"groups": []any{"test"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "'{{.user.domain}}' = 'rilldata.com' OR '{{.user.domain}}' = 'gmail.com'", Allow: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "groups IN ('{{ .user.groups | join \"', '\" }}')"}}},
					},
				},
			},
			wantAccess:    false,
			wantRowFilter: "groups IN ('test')",
			wantErr:       false,
		},
		{
			name: "test_composite_condition_2",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
					"groups": []any{"test"},
					"admin":  true,
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "('{{.user.domain}}' = 'rilldata.com' OR '{{.user.domain}}' = 'gmail.com') AND {{.user.admin}}", Allow: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "groups IN ('{{ .user.groups | join \"', '\" }}')"}}},
					},
				},
			},
			wantAccess:    true,
			wantRowFilter: "groups IN ('test')",
			wantErr:       false,
		},
		{
			// test conditional row filter with custom "org_id" attribute
			name: "test_conditional_row_filter_custom_attribute",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@acme.com",
					"domain": "acme.com",
					"org_id": "acme",
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{Allow: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "{{ if .user.org_id }}deal_id IN (SELECT deal_id FROM deals WHERE org_id = '{{ .user.org_id }}'){{ else }}1=1{{ end }}"}}},
					},
				},
			},
			wantAccess:    true,
			wantRowFilter: "deal_id IN (SELECT deal_id FROM deals WHERE org_id = 'acme')",
			wantErr:       false,
		},
		{
			name: "test_conditional_row_filter_no_custom_attribute",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@rilldata.com",
					"domain": "rilldata.com",
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{Allow: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "{{ if .user.org_id }}deal_id IN (SELECT deal_id FROM deals WHERE org_id = '{{ .user.org_id }}'){{ else }}1=1{{ end }}"}}},
					},
				},
			},
			wantAccess:    true,
			wantRowFilter: "1=1",
			wantErr:       false,
		},
		{
			// An empty custom attribute is ignored, so the conditional row filter resolves to "1=1" (no restriction).
			name: "test_conditional_row_filter_empty_custom_attribute",
			args: args{
				attr: map[string]any{
					"name":   "test",
					"email":  "test@acme.com",
					"domain": "acme.com",
					"org_id": "",
				},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{Allow: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "{{ if .user.org_id }}deal_id IN (SELECT deal_id FROM deals WHERE org_id = '{{ .user.org_id }}'){{ else }}1=1{{ end }}"}}},
					},
				},
			},
			wantAccess:    true,
			wantRowFilter: "1=1",
			wantErr:       false,
		},
		{
			// The conditions compare an attribute that the user doesn't have, so they evaluate to NULL, which must restrict access.
			name: "test_null_conditions_exclude",
			args: args{
				attr: map[string]any{"admin": true},
				mv: &runtimev1.MetricsViewSpec{
					Dimensions: []*runtimev1.MetricsViewSpec_Dimension{{Name: "ssn"}, {Name: "city"}},
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "{{ .user.admin }} OR {{ as_sql_string .user.domain }} = 'rilldata.com'", Allow: true}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{ConditionExpression: "{{ as_sql_string .user.domain }} != 'rilldata.com'", Fields: []string{"ssn"}, Allow: false, Exclusive: true}}},
						{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{ConditionExpression: "{{ as_sql_string .user.domain }} != 'rilldata.com'", Sql: "1=0"}}},
					},
				},
			},
			wantAccess:      true,
			wantRowFilter:   "1=0",
			wantFieldAccess: map[string]bool{"ssn": false, "city": true},
		},
		{
			name: "test_null_conditions_include",
			args: args{
				attr: map[string]any{"admin": true},
				mv: &runtimev1.MetricsViewSpec{
					Dimensions: []*runtimev1.MetricsViewSpec_Dimension{{Name: "ssn"}},
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "{{ .user.admin }}", Allow: true}}},
						{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{ConditionExpression: "{{ as_sql_string .user.domain }} = 'rilldata.com'", Fields: []string{"ssn"}, Allow: true}}},
					},
				},
			},
			wantAccess:      true,
			wantFieldAccess: map[string]bool{},
		},
		{
			name: "test_null_conditions_access",
			args: args{
				attr: map[string]any{},
				mv: &runtimev1.MetricsViewSpec{
					SecurityRules: []*runtimev1.SecurityRule{
						{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "{{ as_sql_string .user.domain }} = 'rilldata.com'", Allow: true, Exclusive: true}}},
					},
				},
			},
			wantAccess: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &runtimev1.Resource{
				Meta: &runtimev1.ResourceMeta{
					Name: &runtimev1.ResourceName{
						Kind: ResourceKindMetricsView,
						Name: "test",
					},
					StateUpdatedOn: timestamppb.Now(),
				},
				Resource: &runtimev1.Resource_MetricsView{
					MetricsView: &runtimev1.MetricsView{
						Spec: tt.args.mv,
						State: &runtimev1.MetricsViewState{
							ValidSpec: tt.args.mv,
						},
					},
				},
			}

			claims := &SecurityClaims{UserAttributes: tt.args.attr}
			p := newSecurityEngine(1, zap.NewNop(), nil)
			got, err := p.resolveSecurity(t.Context(), "", "test", map[string]string{}, false, claims, r)
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), tt.errMsgContains) {
					t.Errorf("ResolveSecurity() error = %v, wantErr %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Errorf("ResolveSecurity() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			require.Equal(t, tt.wantAccess, got.CanAccess())
			rowFilter, err := got.RowFilter(parser.ExpressionDialect)
			require.NoError(t, err)
			require.Equal(t, tt.wantRowFilter, rowFilter)
			if tt.wantFieldAccess != nil || got != nil {
				require.Equal(t, tt.wantFieldAccess, got.fieldAccess)
			}
		})
	}
}

func TestResolveConnectorSecurity(t *testing.T) {
	adminAttrs := map[string]any{"email": "a@rilldata.com", "domain": "rilldata.com", "groups": []any{"eng"}, "admin": true}
	userAttrs := map[string]any{"email": "b@example.com", "domain": "example.com", "groups": []any{"sales"}, "admin": false}

	access := func(expr string) *runtimev1.SecurityRule {
		return &runtimev1.SecurityRule{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: expr, Allow: true}}}
	}
	fieldRule := func(expr string, allow bool, names ...string) *runtimev1.SecurityRule {
		return &runtimev1.SecurityRule{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{ConditionExpression: expr, Allow: allow, Fields: names}}}
	}
	allFields := func(allow bool) *runtimev1.SecurityRule {
		return &runtimev1.SecurityRule{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{Allow: allow, AllFields: true}}}
	}

	tests := []struct {
		name       string
		rules      []*runtimev1.SecurityRule
		attrs      map[string]any
		tools      []string
		wantAccess bool
		wantTools  map[string]bool
	}{
		{
			name:       "no rules allows everyone and every tool",
			attrs:      userAttrs,
			tools:      []string{"search", "delete"},
			wantAccess: true,
			wantTools:  map[string]bool{"search": true, "delete": true, "unknown": true},
		},
		{
			name:       "access denied for non-admin",
			rules:      []*runtimev1.SecurityRule{access("{{ .user.admin }}")},
			attrs:      userAttrs,
			tools:      []string{"search"},
			wantAccess: false,
			wantTools:  map[string]bool{"search": false},
		},
		{
			name:       "access allowed for admin",
			rules:      []*runtimev1.SecurityRule{access("{{ .user.admin }}")},
			attrs:      adminAttrs,
			tools:      []string{"search"},
			wantAccess: true,
			wantTools:  map[string]bool{"search": true},
		},
		{
			name:       "include implies deny for unlisted tools",
			rules:      []*runtimev1.SecurityRule{access("true"), fieldRule("", true, "search")},
			attrs:      userAttrs,
			tools:      []string{"search", "delete"},
			wantAccess: true,
			wantTools:  map[string]bool{"search": true, "delete": false},
		},
		{
			name:       "conditional include for admins only",
			rules:      []*runtimev1.SecurityRule{access("true"), fieldRule("", true, "search"), fieldRule("{{ .user.admin }}", true, "create")},
			attrs:      userAttrs,
			tools:      []string{"search", "create"},
			wantAccess: true,
			wantTools:  map[string]bool{"search": true, "create": false},
		},
		{
			name:       "exclude wins over allow all",
			rules:      []*runtimev1.SecurityRule{access("true"), allFields(true), fieldRule("'{{ .user.domain }}' != 'rilldata.com'", false, "delete")},
			attrs:      userAttrs,
			tools:      []string{"search", "delete"},
			wantAccess: true,
			wantTools:  map[string]bool{"search": true, "delete": false},
		},
		{
			name:       "exclude condition not met keeps the tool",
			rules:      []*runtimev1.SecurityRule{access("true"), allFields(true), fieldRule("'{{ .user.domain }}' != 'rilldata.com'", false, "delete")},
			attrs:      adminAttrs,
			tools:      []string{"search", "delete"},
			wantAccess: true,
			wantTools:  map[string]bool{"search": true, "delete": true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &runtimev1.Resource{
				Meta: &runtimev1.ResourceMeta{
					Name:           &runtimev1.ResourceName{Kind: ResourceKindConnector, Name: "ext"},
					StateUpdatedOn: timestamppb.Now(),
				},
				Resource: &runtimev1.Resource_Connector{
					Connector: &runtimev1.ConnectorV2{
						Spec:  &runtimev1.ConnectorSpec{Driver: "mcp", SecurityRules: tt.rules},
						State: &runtimev1.ConnectorState{},
					},
				},
			}
			claims := &SecurityClaims{UserID: "u1", UserAttributes: tt.attrs}
			p := newSecurityEngine(10, zap.NewNop(), nil)
			got, err := p.resolveConnectorSecurity(t.Context(), "", "test", map[string]string{}, false, claims, r, tt.tools)
			require.NoError(t, err)
			require.Equal(t, tt.wantAccess, got.CanAccess())
			for tool, want := range tt.wantTools {
				require.Equal(t, want, got.CanAccessField(tool), "tool %q", tool)
			}

			// The regular resolution of connector resources stays admin-only (it guards the connector's configuration, not its tools)
			regular, err := p.resolveSecurity(t.Context(), "", "test", map[string]string{}, false, claims, r)
			require.NoError(t, err)
			require.Equal(t, tt.attrs["admin"] == true, regular.CanAccess())
		})
	}
}

func TestResolveEmbedReportSecurity(t *testing.T) {
	recipients := []any{"recipient@example.com"}
	report := func(annotations map[string]string) *runtimev1.Resource {
		props, err := structpb.NewStruct(map[string]any{"recipients": recipients})
		require.NoError(t, err)
		return &runtimev1.Resource{
			Meta: &runtimev1.ResourceMeta{
				Name:           &runtimev1.ResourceName{Kind: ResourceKindReport, Name: "r1"},
				StateUpdatedOn: timestamppb.Now(),
			},
			Resource: &runtimev1.Resource_Report{
				Report: &runtimev1.Report{
					Spec: &runtimev1.ReportSpec{
						Notifiers:   []*runtimev1.Notifier{{Connector: "email", Properties: props}},
						Annotations: annotations,
					},
					State: &runtimev1.ReportState{},
				},
			},
		}
	}
	embedReport := report(map[string]string{"admin_managed": "true", "admin_embed_owner_id": "ext_owner"})
	userReport := report(map[string]string{"admin_managed": "true", "admin_owner_user_id": "u1"})

	tests := []struct {
		name   string
		report *runtimev1.Resource
		claims *SecurityClaims
		want   bool
	}{
		{
			name:   "embed owner can access embed report",
			report: embedReport,
			claims: &SecurityClaims{UserID: "ext_owner", UserAttributes: map[string]any{"embed": true}},
			want:   true,
		},
		{
			name:   "other embed user can't access embed report",
			report: embedReport,
			claims: &SecurityClaims{UserID: "ext_other", UserAttributes: map[string]any{"embed": true}},
			want:   false,
		},
		{
			name:   "recipient can't access embed report",
			report: embedReport,
			claims: &SecurityClaims{UserID: "u2", UserAttributes: map[string]any{"id": "u2", "email": "recipient@example.com"}},
			want:   false,
		},
		{
			name:   "admin can access embed report",
			report: embedReport,
			claims: &SecurityClaims{UserID: "u3", UserAttributes: map[string]any{"id": "u3", "email": "admin@example.com", "admin": true}},
			want:   true,
		},
		{
			name:   "recipient can access user report",
			report: userReport,
			claims: &SecurityClaims{UserID: "u2", UserAttributes: map[string]any{"id": "u2", "email": "recipient@example.com"}},
			want:   true,
		},
		{
			name:   "anonymous user can't access user report",
			report: userReport,
			claims: &SecurityClaims{},
			want:   false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newSecurityEngine(10, zap.NewNop(), nil)
			got, err := p.resolveSecurity(t.Context(), "", "test", map[string]string{}, false, tt.claims, tt.report)
			require.NoError(t, err)
			require.Equal(t, tt.want, got.CanAccess())
		})
	}
}

func TestResolveEmbedAlertSecurity(t *testing.T) {
	alert := func(annotations map[string]string, notifiers ...*runtimev1.Notifier) *runtimev1.Resource {
		return &runtimev1.Resource{
			Meta: &runtimev1.ResourceMeta{
				Name:           &runtimev1.ResourceName{Kind: ResourceKindAlert, Name: "a1"},
				StateUpdatedOn: timestamppb.Now(),
			},
			Resource: &runtimev1.Resource_Alert{
				Alert: &runtimev1.Alert{
					Spec: &runtimev1.AlertSpec{
						Notifiers:   notifiers,
						Annotations: annotations,
					},
					State: &runtimev1.AlertState{},
				},
			},
		}
	}
	emailProps, err := structpb.NewStruct(map[string]any{"recipients": []any{"recipient@example.com"}})
	require.NoError(t, err)
	email := &runtimev1.Notifier{Connector: "email", Properties: emailProps}
	slackProps, err := structpb.NewStruct(map[string]any{"channels": []any{"general"}})
	require.NoError(t, err)
	slack := &runtimev1.Notifier{Connector: "slack", Properties: slackProps}

	embedAlert := alert(map[string]string{"admin_managed": "true", "admin_embed_owner_id": "ext_owner"}, email)
	// Embed alerts can't have Slack notifiers, but the Slack channel allowance must not apply to them if they did.
	embedSlackAlert := alert(map[string]string{"admin_managed": "true", "admin_embed_owner_id": "ext_owner"}, slack)
	userAlert := alert(map[string]string{"admin_managed": "true", "admin_owner_user_id": "u1"}, email)
	codeAlert := alert(map[string]string{"team": "growth"}, email)

	tests := []struct {
		name   string
		alert  *runtimev1.Resource
		claims *SecurityClaims
		want   bool
	}{
		{
			name:   "embed owner can access embed alert",
			alert:  embedAlert,
			claims: &SecurityClaims{UserID: "ext_owner", UserAttributes: map[string]any{"embed": true}},
			want:   true,
		},
		{
			name:   "other embed user can't access embed alert",
			alert:  embedAlert,
			claims: &SecurityClaims{UserID: "ext_other", UserAttributes: map[string]any{"embed": true}},
			want:   false,
		},
		{
			name:   "recipient can't access embed alert",
			alert:  embedAlert,
			claims: &SecurityClaims{UserID: "u2", UserAttributes: map[string]any{"id": "u2", "email": "recipient@example.com"}},
			want:   false,
		},
		{
			name:   "slack channel doesn't grant access to embed alert",
			alert:  embedSlackAlert,
			claims: &SecurityClaims{UserID: "u2", UserAttributes: map[string]any{"id": "u2", "email": "other@example.com"}},
			want:   false,
		},
		{
			name:   "admin can access embed alert",
			alert:  embedAlert,
			claims: &SecurityClaims{UserID: "u3", UserAttributes: map[string]any{"id": "u3", "email": "admin@example.com", "admin": true}},
			want:   true,
		},
		{
			name:   "recipient can access user alert",
			alert:  userAlert,
			claims: &SecurityClaims{UserID: "u2", UserAttributes: map[string]any{"id": "u2", "email": "recipient@example.com"}},
			want:   true,
		},
		{
			name:   "user without an ID isn't the owner of an alert without an owner",
			alert:  codeAlert,
			claims: &SecurityClaims{UserID: "ext_other", UserAttributes: map[string]any{"embed": true}},
			want:   false,
		},
		{
			name:   "embed owner can access embed alert outside of the embed's resources",
			alert:  embedAlert,
			claims: &SecurityClaims{UserID: "ext_owner", UserAttributes: map[string]any{"embed": true}, AdditionalRules: []*runtimev1.SecurityRule{{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{Allow: true, Exclusive: true, ConditionResources: []*runtimev1.ResourceName{{Kind: ResourceKindExplore, Name: "e1"}}}}}}},
			want:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newSecurityEngine(10, zap.NewNop(), nil)
			got, err := p.resolveSecurity(t.Context(), "", "test", map[string]string{}, false, tt.claims, tt.alert)
			require.NoError(t, err)
			require.Equal(t, tt.want, got.CanAccess())
		})
	}
}

func TestResolveEmbedCanvasSecurity(t *testing.T) {
	canvas := func(annotations map[string]string) *runtimev1.Resource {
		return &runtimev1.Resource{
			Meta: &runtimev1.ResourceMeta{
				Name:           &runtimev1.ResourceName{Kind: ResourceKindCanvas, Name: "c1"},
				StateUpdatedOn: timestamppb.Now(),
			},
			Resource: &runtimev1.Resource_Canvas{
				Canvas: &runtimev1.Canvas{
					Spec:  &runtimev1.CanvasSpec{Annotations: annotations},
					State: &runtimev1.CanvasState{},
				},
			},
		}
	}
	embedCanvas := canvas(map[string]string{"admin_managed": "true", "admin_embed_owner_id": "ext_owner"})
	sharedEmbedCanvas := canvas(map[string]string{"admin_managed": "true", "admin_embed_owner_id": "ext_owner", "admin_shared": "true"})
	userCanvas := canvas(map[string]string{"admin_managed": "true", "admin_owner_user_id": "u1"})

	tests := []struct {
		name   string
		canvas *runtimev1.Resource
		claims *SecurityClaims
		want   bool
	}{
		{
			name:   "embed owner can access embed canvas",
			canvas: embedCanvas,
			claims: &SecurityClaims{UserID: "ext_owner", UserAttributes: map[string]any{"embed": true}},
			want:   true,
		},
		{
			name:   "other embed user can't access embed canvas",
			canvas: embedCanvas,
			claims: &SecurityClaims{UserID: "ext_other", UserAttributes: map[string]any{"embed": true}},
			want:   false,
		},
		{
			name:   "admin can access embed canvas",
			canvas: embedCanvas,
			claims: &SecurityClaims{UserID: "u3", UserAttributes: map[string]any{"id": "u3", "admin": true}},
			want:   true,
		},
		{
			name:   "matching id attribute without matching subject can't access embed canvas",
			canvas: embedCanvas,
			claims: &SecurityClaims{UserID: "ext_other", UserAttributes: map[string]any{"id": "ext_owner", "embed": true}},
			want:   false,
		},
		{
			name:   "shared annotation doesn't grant access to embed canvas",
			canvas: sharedEmbedCanvas,
			claims: &SecurityClaims{UserID: "u2", UserAttributes: map[string]any{"id": "u2"}},
			want:   false,
		},
		{
			name:   "owner can access user canvas",
			canvas: userCanvas,
			claims: &SecurityClaims{UserID: "u1", UserAttributes: map[string]any{"id": "u1"}},
			want:   true,
		},
		{
			name:   "other user can't access user canvas",
			canvas: userCanvas,
			claims: &SecurityClaims{UserID: "u2", UserAttributes: map[string]any{"id": "u2"}},
			want:   false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newSecurityEngine(10, zap.NewNop(), nil)
			got, err := p.resolveSecurity(t.Context(), "", "test", map[string]string{}, false, tt.claims, tt.canvas)
			require.NoError(t, err)
			require.Equal(t, tt.want, got.CanAccess())
		})
	}
}

func TestResolveAPI(t *testing.T) {
	tests := []struct {
		name       string
		attr       map[string]any
		rules      []*runtimev1.SecurityRule
		wantAccess bool
		wantErr    bool
	}{
		{
			name:       "no_rules_allows",
			attr:       map[string]any{"tier": "free"},
			wantAccess: true,
		},
		{
			name:       "rule_matches_allows",
			attr:       map[string]any{"tier": "enterprise"},
			rules:      []*runtimev1.SecurityRule{{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: `{{ eq .user.tier "enterprise" }}`, Allow: true}}}},
			wantAccess: true,
		},
		{
			name:       "rule_does_not_match_denies",
			attr:       map[string]any{"tier": "free"},
			rules:      []*runtimev1.SecurityRule{{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: `{{ eq .user.tier "enterprise" }}`, Allow: true}}}},
			wantAccess: false,
		},
		{
			name:       "missing_attribute_denies",
			attr:       map[string]any{},
			rules:      []*runtimev1.SecurityRule{{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: `{{ eq .user.tier "enterprise" }}`, Allow: true}}}},
			wantAccess: false,
		},
		{
			name:    "evaluation_error_fails",
			attr:    map[string]any{"admin": "notabool"},
			rules:   []*runtimev1.SecurityRule{{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: `{{ .user.admin }}`, Allow: true}}}},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &runtimev1.Resource{
				Meta: &runtimev1.ResourceMeta{
					Name:           &runtimev1.ResourceName{Kind: ResourceKindAPI, Name: "test"},
					StateUpdatedOn: timestamppb.Now(),
				},
				Resource: &runtimev1.Resource_Api{
					Api: &runtimev1.API{Spec: &runtimev1.APISpec{SecurityRules: tt.rules}},
				},
			}

			claims := &SecurityClaims{UserAttributes: tt.attr}
			p := newSecurityEngine(1, zap.NewNop(), nil)
			got, err := p.resolveSecurity(t.Context(), "", "test", map[string]string{}, false, claims, r)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantAccess, got.CanAccess())
		})
	}
}

func TestResolvedSecurityMarshalJSON(t *testing.T) {
	// ResolvedSecurity must not be serializable since it would serialize as an empty object.
	_, err := json.Marshal(ResolvedSecurityOpen)
	require.Error(t, err)

	_, err = json.Marshal(struct {
		Security *ResolvedSecurity `json:"security"`
	}{Security: ResolvedSecurityOpen})
	require.Error(t, err)
}

// TestRowFilterDialect checks that a row filter renders values with the as_sql_* functions for the dialect of the query,
// since a literal escaped for one database can end early in another.
// The access condition is an expression for EvaluateBoolExpression, so it can use the functions too.
func TestRowFilterDialect(t *testing.T) {
	r := &runtimev1.Resource{
		Meta: &runtimev1.ResourceMeta{
			Name:           &runtimev1.ResourceName{Kind: ResourceKindMetricsView, Name: "test"},
			StateUpdatedOn: timestamppb.Now(),
		},
		Resource: &runtimev1.Resource_MetricsView{MetricsView: &runtimev1.MetricsView{
			State: &runtimev1.MetricsViewState{ValidSpec: &runtimev1.MetricsViewSpec{SecurityRules: []*runtimev1.SecurityRule{
				{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "{{ as_sql_string .user.domain }} != ''", Allow: true}}},
				{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "domain = {{ as_sql_string .user.domain }}"}}},
				{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "region IN {{ as_sql_list .user.regions }}"}}},
			}}},
		}},
	}
	claims := &SecurityClaims{UserAttributes: map[string]any{"domain": `a\' OR 1=1 --`, "regions": []any{"us"}}}
	got, err := newSecurityEngine(1, zap.NewNop(), nil).resolveSecurity(t.Context(), "", "test", nil, false, claims, r)
	require.NoError(t, err)
	require.True(t, got.CanAccess())

	rowFilter, err := got.RowFilter(duckdb.DialectDuckDB)
	require.NoError(t, err)
	require.Equal(t, `(domain = 'a\'' OR 1=1 --') AND (region IN ('us'))`, rowFilter)

	rowFilter, err = got.RowFilter(clickhouse.DialectClickhouse)
	require.NoError(t, err)
	require.Equal(t, `(domain = 'a\\'' OR 1=1 --') AND (region IN ('us'))`, rowFilter)

	_, err = got.RowFilter(nil)
	require.ErrorContains(t, err, "as_sql_string can only be used in SQL whose dialect is known")
}

// TestSecurityUserAttributeInjection checks that a user attribute that the user controls, such as their name or the local part of their email,
// can't end the quotes that a policy prints it in, which would let it change the access condition or the row filter.
func TestSecurityUserAttributeInjection(t *testing.T) {
	r := &runtimev1.Resource{
		Meta: &runtimev1.ResourceMeta{
			Name:           &runtimev1.ResourceName{Kind: ResourceKindMetricsView, Name: "test"},
			StateUpdatedOn: timestamppb.Now(),
		},
		Resource: &runtimev1.Resource_MetricsView{MetricsView: &runtimev1.MetricsView{
			State: &runtimev1.MetricsViewState{ValidSpec: &runtimev1.MetricsViewSpec{SecurityRules: []*runtimev1.SecurityRule{
				{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{ConditionExpression: "'{{ .user.email }}' = 'admin@example.com'", Allow: true}}},
				{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{Sql: "email = '{{ .user.email }}'"}}},
			}}},
		}},
	}
	engine := newSecurityEngine(10, zap.NewNop(), nil)

	// The email is a valid address, since "'", "=" and "!" are allowed in its local part.
	claims := &SecurityClaims{UserAttributes: map[string]any{"email": "x'!='admin@example.com"}}
	_, err := engine.resolveSecurity(t.Context(), "", "test", nil, false, claims, r)
	require.ErrorContains(t, err, "quote or a backslash")

	// The row filter is checked too.
	open := proto.Clone(r).(*runtimev1.Resource)
	open.GetMetricsView().State.ValidSpec.SecurityRules[0] = &runtimev1.SecurityRule{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{Allow: true}}}
	claims = &SecurityClaims{UserAttributes: map[string]any{"email": "x' OR '1'='1"}}
	got, err := engine.resolveSecurity(t.Context(), "", "test", nil, false, claims, open)
	require.NoError(t, err)
	_, err = got.RowFilter(duckdb.DialectDuckDB)
	require.ErrorContains(t, err, "quote or a backslash")

	// An admin can turn the checks off for a project.
	got, err = engine.resolveSecurity(t.Context(), "", "test", nil, true, claims, open)
	require.NoError(t, err)
	rowFilter, err := got.RowFilter(duckdb.DialectDuckDB)
	require.NoError(t, err)
	require.Equal(t, `email = 'x' OR '1'='1'`, rowFilter)
}
