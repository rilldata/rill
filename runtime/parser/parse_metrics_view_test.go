package parser

import (
	"context"
	"strings"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestMetricsViewDimensionLookup(t *testing.T) {
	files := map[string]string{
		// rill.yaml
		`rill.yaml`: ``,
		// model m1
		`models/m1.sql`: `SELECT 1 AS id`,
		// model m2
		`models/m2.sql`: `SELECT 1 AS id, 2 AS value`,
		// metrics view
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
dimensions:
- name: foo
  expression: id
  lookup_table: default.m2 # Expect ref to m2 after stripping the schema prefix since it is a model in the same project
  lookup_key_column: id
  lookup_value_column: value
  lookup_group_by_key: true
- name: bar
  expression: id
  lookup_table: ext # Expect no ref since it is not a known model (assumed to be a pre-existing table)
  lookup_key_column: id
  lookup_value_column: value
measures:
- name: count
  expression: COUNT(*)
`,
	}

	resources := []*Resource{
		// model m1
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
			Paths: []string{"/models/m1.sql"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				InputConnector:  "duckdb",
				InputProperties: must(structpb.NewStruct(map[string]any{"sql": strings.TrimSpace(files["models/m1.sql"])})),
				OutputConnector: "duckdb",
				ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		// model m2
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "m2"},
			Paths: []string{"/models/m2.sql"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				InputConnector:  "duckdb",
				InputProperties: must(structpb.NewStruct(map[string]any{"sql": strings.TrimSpace(files["models/m2.sql"])})),
				OutputConnector: "duckdb",
				ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		// metrics view
		{
			Name: ResourceName{Kind: ResourceKindMetricsView, Name: "mv1"},
			// Note: Expecting a ref to m2 since it's used as a lookup table and exists as a model in the same project.
			Refs:  []ResourceName{{Kind: ResourceKindModel, Name: "m1"}, {Kind: ResourceKindModel, Name: "m2"}},
			Paths: []string{"/metrics_views/mv1.yaml"},
			MetricsViewSpec: &runtimev1.MetricsViewSpec{
				Connector:   "duckdb",
				Model:       "m1",
				DisplayName: "Mv1",
				Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
					{
						Name:              "foo",
						DisplayName:       "Foo",
						Expression:        "id",
						LookupTable:       "default.m2",
						LookupKeyColumn:   "id",
						LookupValueColumn: "value",
						LookupGroupByKey:  proto.Bool(true),
					},
					{
						Name:              "bar",
						DisplayName:       "Bar",
						Expression:        "id",
						LookupTable:       "ext",
						LookupKeyColumn:   "id",
						LookupValueColumn: "value",
					},
				},
				Measures: []*runtimev1.MetricsViewSpec_Measure{
					{
						Name:        "count",
						DisplayName: "Count",
						Expression:  "COUNT(*)",
						Type:        runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE,
					},
				},
			},
		},
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestMetricsViewLookupGroupByKeyRequiresLookup(t *testing.T) {
	files := map[string]string{
		`rill.yaml`:     ``,
		`models/m1.sql`: `SELECT 1 AS id`,
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
dimensions:
- name: foo
  column: id
  lookup_group_by_key: true
- name: bar
  column: id
  lookup_group_by_key: false
measures:
- name: count
  expression: COUNT(*)
`,
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Len(t, p.Errors, 1)
	require.Equal(t, "/metrics_views/mv1.yaml", p.Errors[0].FilePath)
	require.Contains(t, p.Errors[0].Message, "lookup_group_by_key requires lookup_table, lookup_key_column and lookup_value_column")
}

func TestMetricsViewDimensionSmallestTimeGrain(t *testing.T) {
	files := map[string]string{
		// rill.yaml
		`rill.yaml`: ``,
		// model m1
		`models/m1.sql`: `SELECT 1 AS id, '2025-01-01T00:00:00Z'::TIMESTAMP AS ts1, '2025-01-01'::DATE AS ts2`,
		// metrics view
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
timeseries: ts1
smallest_time_grain: hour
dimensions:
- column: id
- column: ts2
  smallest_time_grain: day
measures:
- name: count
  expression: COUNT(*)
`,
	}

	resources := []*Resource{
		// model m1
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
			Paths: []string{"/models/m1.sql"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				InputConnector:  "duckdb",
				InputProperties: must(structpb.NewStruct(map[string]any{"sql": strings.TrimSpace(files["models/m1.sql"])})),
				OutputConnector: "duckdb",
				ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		// metrics view
		{
			Name: ResourceName{Kind: ResourceKindMetricsView, Name: "mv1"},
			// Note: Expecting a ref to m2 since it's used as a lookup table and exists as a model in the same project.
			Refs:  []ResourceName{{Kind: ResourceKindModel, Name: "m1"}},
			Paths: []string{"/metrics_views/mv1.yaml"},
			MetricsViewSpec: &runtimev1.MetricsViewSpec{
				Connector:         "duckdb",
				Model:             "m1",
				DisplayName:       "Mv1",
				TimeDimension:     "ts1",
				SmallestTimeGrain: runtimev1.TimeGrain_TIME_GRAIN_HOUR,
				Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
					{
						Name:        "ts1",
						DisplayName: "Ts1",
						Column:      "ts1",
					},
					{
						Name:        "id",
						DisplayName: "Id",
						Column:      "id",
					},
					{
						Name:              "ts2",
						DisplayName:       "Ts2",
						Column:            "ts2",
						SmallestTimeGrain: runtimev1.TimeGrain_TIME_GRAIN_DAY,
					},
				},
				Measures: []*runtimev1.MetricsViewSpec_Measure{
					{
						Name:        "count",
						DisplayName: "Count",
						Expression:  "COUNT(*)",
						Type:        runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE,
					},
				},
			},
		},
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestMetricsViewTags(t *testing.T) {
	files := map[string]string{
		// rill.yaml
		`rill.yaml`: ``,
		// model m1
		`models/m1.sql`: `SELECT 1 AS id, 'test' AS category`,
		// metrics view with tags
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
dimensions:
- name: dim_with_tags
  column: id
  tags:
    - dimension
    - primary
    - test
- name: dim_without_tags
  column: category
- name: dim_with_empty_tags
  column: id
  tags: []
measures:
- name: measure_with_tags
  expression: COUNT(*)
  tags:
    - measure
    - count
    - test
- name: measure_without_tags
  expression: SUM(id)
- name: measure_with_empty_tags
  expression: AVG(id)
  tags: []
tag_order:
  - test
  - " count "
`,
	}

	resources := []*Resource{
		// model m1
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
			Paths: []string{"/models/m1.sql"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				InputConnector:  "duckdb",
				InputProperties: must(structpb.NewStruct(map[string]any{"sql": strings.TrimSpace(files["models/m1.sql"])})),
				OutputConnector: "duckdb",
				ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		// metrics view
		{
			Name:  ResourceName{Kind: ResourceKindMetricsView, Name: "mv1"},
			Refs:  []ResourceName{{Kind: ResourceKindModel, Name: "m1"}},
			Paths: []string{"/metrics_views/mv1.yaml"},
			MetricsViewSpec: &runtimev1.MetricsViewSpec{
				Connector:   "duckdb",
				Model:       "m1",
				DisplayName: "Mv1",
				Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
					{
						Name:        "dim_with_tags",
						DisplayName: "Dim With Tags",
						Column:      "id",
						Tags:        []string{"dimension", "primary", "test"},
					},
					{
						Name:        "dim_without_tags",
						DisplayName: "Dim Without Tags",
						Column:      "category",
					},
					{
						Name:        "dim_with_empty_tags",
						DisplayName: "Dim With Empty Tags",
						Column:      "id",
						Tags:        []string{},
					},
				},
				Measures: []*runtimev1.MetricsViewSpec_Measure{
					{
						Name:        "measure_with_tags",
						DisplayName: "Measure With Tags",
						Expression:  "COUNT(*)",
						Type:        runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE,
						Tags:        []string{"measure", "count", "test"},
					},
					{
						Name:        "measure_without_tags",
						DisplayName: "Measure Without Tags",
						Expression:  "SUM(id)",
						Type:        runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE,
					},
					{
						Name:        "measure_with_empty_tags",
						DisplayName: "Measure With Empty Tags",
						Expression:  "AVG(id)",
						Type:        runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE,
						Tags:        []string{},
					},
				},
				TagOrder: []string{"test", "count"},
			},
		},
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)

	mv := p.Resources[ResourceName{Kind: ResourceKindMetricsView, Name: "mv1"}]
	require.NotNil(t, mv)
	require.NotNil(t, mv.MetricsViewSpec)

	require.Len(t, mv.MetricsViewSpec.Dimensions, 3)
	require.Equal(t, []string{"dimension", "primary", "test"}, mv.MetricsViewSpec.Dimensions[0].Tags)
	require.Nil(t, mv.MetricsViewSpec.Dimensions[1].Tags)
	require.Equal(t, []string{}, mv.MetricsViewSpec.Dimensions[2].Tags)

	require.Len(t, mv.MetricsViewSpec.Measures, 3)
	require.Equal(t, []string{"measure", "count", "test"}, mv.MetricsViewSpec.Measures[0].Tags)
	require.Nil(t, mv.MetricsViewSpec.Measures[1].Tags)
	require.Equal(t, []string{}, mv.MetricsViewSpec.Measures[2].Tags)
}

func TestMetricsViewTagOrderErrors(t *testing.T) {
	cases := map[string]string{
		"tag_order: [test, test]": `tag "test" is listed more than once in "tag_order"`,
		"tag_order: [test, ' ']":  `"tag_order" must not contain empty tags`,
	}
	for tagOrder, wantErr := range cases {
		t.Run(tagOrder, func(t *testing.T) {
			files := map[string]string{
				`rill.yaml`:     ``,
				`models/m1.sql`: `SELECT 1 AS id`,
				`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
measures:
- name: count
  expression: COUNT(*)
  tags: [test]
` + tagOrder,
			}
			p, err := Parse(context.Background(), makeRepo(t, files), "", "", "duckdb", true)
			require.NoError(t, err)
			require.Len(t, p.Errors, 1)
			require.Contains(t, p.Errors[0].Message, wantErr)
		})
	}
}

func TestValidateQueryAttributes(t *testing.T) {
	tests := []struct {
		name    string
		attrs   map[string]string
		wantErr bool
		errMsg  string
	}{
		{
			name:    "valid simple attributes",
			attrs:   map[string]string{"partner_id": "acme_corp", "region": "us-west"},
			wantErr: false,
		},
		{
			name:    "valid with underscores and hyphens",
			attrs:   map[string]string{"partner_id": "value1", "user-role": "admin", "app.env": "prod"},
			wantErr: false,
		},
		{
			name:    "valid with dots in key",
			attrs:   map[string]string{"app.environment": "production"},
			wantErr: false,
		},
		{
			name:    "valid with template",
			attrs:   map[string]string{"partner_id": "{{ .user.partner_id }}"},
			wantErr: false,
		},
		{
			name:    "empty attributes map",
			attrs:   map[string]string{},
			wantErr: false,
		},
		{
			name:    "nil attributes map",
			attrs:   nil,
			wantErr: false,
		},
		{
			name:    "empty key",
			attrs:   map[string]string{"": "value"},
			wantErr: true,
		},
		{
			name:    "invalid key with spaces",
			attrs:   map[string]string{"partner id": "value"},
			wantErr: true,
			errMsg:  "contains invalid characters",
		},
		{
			name:    "invalid key with special chars",
			attrs:   map[string]string{"partner@id": "value"},
			wantErr: true,
			errMsg:  "contains invalid characters",
		},
		{
			name:    "invalid key with SQL injection",
			attrs:   map[string]string{"partner'; DROP TABLE users--": "value"},
			wantErr: true,
			errMsg:  "contains invalid characters",
		},
		{
			name:    "template with dangerous pattern should pass",
			attrs:   map[string]string{"query": "{{ .user.custom_query }}"},
			wantErr: false,
		},
		{
			name:    "mixed safe and template values",
			attrs:   map[string]string{"env": "production", "partner_id": "{{ .user.partner_id }}"},
			wantErr: false,
		},
		{
			name:    "valid uppercase key",
			attrs:   map[string]string{"PARTNER_ID": "value"},
			wantErr: false,
		},
		{
			name:    "valid numeric in key",
			attrs:   map[string]string{"partner_id_123": "value"},
			wantErr: false,
		},
		{
			name:    "simple alphanumeric",
			attrs:   map[string]string{"partner_id": ""},
			wantErr: false,
		},
		{
			name:    "with hyphen",
			attrs:   map[string]string{"partner-id": ""},
			wantErr: false,
		},
		{
			name:    "with dot",
			attrs:   map[string]string{"app.environment": ""},
			wantErr: false,
		},
		{
			name:    "with numbers",
			attrs:   map[string]string{"key123": ""},
			wantErr: false,
		},
		{
			name:    "uppercase",
			attrs:   map[string]string{"PARTNER_ID": ""},
			wantErr: false,
		},
		{
			name:    "mixed case",
			attrs:   map[string]string{"PartnerId": ""},
			wantErr: false,
		},
		{
			name:    "empty string",
			attrs:   map[string]string{"": ""},
			wantErr: true,
		},
		{
			name:    "with space",
			attrs:   map[string]string{"partner id": ""},
			wantErr: true,
		},
		{
			name:    "with special char",
			attrs:   map[string]string{"partner@id": ""},
			wantErr: true,
		},
		{
			name:    "with slash",
			attrs:   map[string]string{"partner/id": ""},
			wantErr: true,
		},
		{
			name:    "with quotes",
			attrs:   map[string]string{"partner'id": ""},
			wantErr: true,
		},
		{
			name:    "with semicolon",
			attrs:   map[string]string{"partner;id": ""},
			wantErr: true,
		},
		{
			name:    "unicode",
			attrs:   map[string]string{"партнер": ""},
			wantErr: true,
		},
		{
			name:    "emoji",
			attrs:   map[string]string{"partner🎉": ""},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateQueryAttributes(tt.attrs)
			if tt.wantErr {
				require.Error(t, err)
				if tt.errMsg != "" {
					require.Contains(t, err.Error(), tt.errMsg)
				}
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestMetricsViewRollups(t *testing.T) {
	files := map[string]string{
		`rill.yaml`:               ``,
		`models/m1.sql`:           `SELECT 1 AS id, 'a' AS publisher, 'b' AS domain`,
		`models/rollup_daily.sql`: `SELECT 1 AS id`,
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
timeseries: id
dimensions:
- name: publisher
  column: publisher
- name: domain
  column: domain
measures:
- name: total_impressions
  expression: "SUM(impressions)"
- name: total_clicks
  expression: "SUM(clicks)"
rollups:
  - model: rollup_daily
    time_grain: day
    dimensions:
      - publisher
      - domain
    measures:
      - total_impressions
      - total_clicks
`,
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Empty(t, p.Errors)

	// Find the metrics view resource
	var mvSpec *runtimev1.MetricsViewSpec
	for _, r := range p.Resources {
		if r.Name.Kind == ResourceKindMetricsView && r.Name.Name == "mv1" {
			mvSpec = r.MetricsViewSpec
			break
		}
	}
	require.NotNil(t, mvSpec)
	require.Len(t, mvSpec.Rollups, 1)

	rollup := mvSpec.Rollups[0]
	require.Equal(t, "rollup_daily", rollup.Model)
	require.Equal(t, runtimev1.TimeGrain_TIME_GRAIN_DAY, rollup.TimeGrain)
	require.Equal(t, []string{"publisher", "domain"}, rollup.Dimensions)
	require.Equal(t, []string{"total_impressions", "total_clicks"}, rollup.Measures)
	require.Nil(t, rollup.DimensionsSelector)
	require.Nil(t, rollup.MeasuresSelector)
}

func TestMetricsViewRollupsStarSelector(t *testing.T) {
	files := map[string]string{
		`rill.yaml`:               ``,
		`models/m1.sql`:           `SELECT 1 AS id, 'a' AS publisher`,
		`models/rollup_daily.sql`: `SELECT 1 AS id`,
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
timeseries: id
dimensions:
- name: publisher
  column: publisher
measures:
- name: total_impressions
  expression: "SUM(impressions)"
rollups:
  - model: rollup_daily
    time_grain: day
    dimensions: "*"
    measures: "*"
`,
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Empty(t, p.Errors)

	var mvSpec *runtimev1.MetricsViewSpec
	for _, r := range p.Resources {
		if r.Name.Kind == ResourceKindMetricsView && r.Name.Name == "mv1" {
			mvSpec = r.MetricsViewSpec
			break
		}
	}
	require.NotNil(t, mvSpec)
	require.Len(t, mvSpec.Rollups, 1)

	rollup := mvSpec.Rollups[0]
	// '*' cannot be resolved at parse time; should produce selectors
	require.Empty(t, rollup.Dimensions)
	require.Empty(t, rollup.Measures)
	require.NotNil(t, rollup.DimensionsSelector)
	require.NotNil(t, rollup.MeasuresSelector)
}

func TestMetricsViewRollupsExcludeSelector(t *testing.T) {
	files := map[string]string{
		`rill.yaml`:               ``,
		`models/m1.sql`:           `SELECT 1 AS id, 'a' AS publisher`,
		`models/rollup_daily.sql`: `SELECT 1 AS id`,
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
timeseries: id
dimensions:
- name: publisher
  column: publisher
measures:
- name: total_impressions
  expression: "SUM(impressions)"
- name: total_clicks
  expression: "SUM(clicks)"
rollups:
  - model: rollup_daily
    time_grain: day
    dimensions:
      - publisher
    measures:
      exclude:
        - total_clicks
`,
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Empty(t, p.Errors)

	var mvSpec *runtimev1.MetricsViewSpec
	for _, r := range p.Resources {
		if r.Name.Kind == ResourceKindMetricsView && r.Name.Name == "mv1" {
			mvSpec = r.MetricsViewSpec
			break
		}
	}
	require.NotNil(t, mvSpec)
	require.Len(t, mvSpec.Rollups, 1)

	rollup := mvSpec.Rollups[0]
	require.Equal(t, []string{"publisher"}, rollup.Dimensions)
	// Exclude selector cannot be resolved at parse time
	require.Empty(t, rollup.Measures)
	require.NotNil(t, rollup.MeasuresSelector)
}

func TestMetricsViewRollupsRequiredTimeGrain(t *testing.T) {
	files := map[string]string{
		`rill.yaml`:               ``,
		`models/m1.sql`:           `SELECT 1 AS id, 'a' AS publisher`,
		`models/rollup_daily.sql`: `SELECT 1 AS id`,
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
timeseries: id
dimensions:
- name: publisher
  column: publisher
measures:
- name: total_impressions
  expression: "SUM(impressions)"
rollups:
  - model: rollup_daily
    dimensions:
      - publisher
    measures:
      - total_impressions
`,
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.NotEmpty(t, p.Errors)
	require.Contains(t, p.Errors[0].Message, `"time_grain" is required`)
}

func TestMetricsViewRollupsValidation(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "missing timeseries",
			yaml: `
type: metrics_view
version: 1
model: m1
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
rollups:
  - model: r1
    time_grain: day
    measures:
      - count
`,
			wantErr: `rollups require a "timeseries" to be defined`,
		},
		{
			name: "missing model",
			yaml: `
type: metrics_view
version: 1
model: m1
timeseries: id
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
rollups:
  - time_grain: day
    measures:
      - count
`,
			wantErr: `"model" is required`,
		},
		{
			name: "invalid time_grain",
			yaml: `
type: metrics_view
version: 1
model: m1
timeseries: id
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
rollups:
  - model: r1
    time_grain: fortnight
    measures:
      - count
`,
			wantErr: `invalid "time_grain"`,
		},
		{
			name: "dimension not in metrics view",
			yaml: `
type: metrics_view
version: 1
model: m1
timeseries: id
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
rollups:
  - model: r1
    time_grain: day
    dimensions:
      - nonexistent
    measures:
      - count
`,
			wantErr: `dimension "nonexistent" does not exist`,
		},
		{
			name: "measure not in metrics view",
			yaml: `
type: metrics_view
version: 1
model: m1
timeseries: id
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
rollups:
  - model: r1
    time_grain: day
    measures:
      - nonexistent
`,
			wantErr: `measure "nonexistent" does not exist`,
		},
		{
			name: "invalid timezone",
			yaml: `
type: metrics_view
version: 1
model: m1
timeseries: id
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
rollups:
  - model: r1
    time_grain: day
    time_zone: Not/A_Timezone
    measures:
      - count
`,
			wantErr: `invalid "time_zone"`,
		},
		{
			name: "invalid rollup data_time_range",
			yaml: `
type: metrics_view
version: 1
model: m1
timeseries: id
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
rollups:
  - model: r1
    time_grain: day
    measures:
      - count
    data_time_range: "not a rilltime"
`,
			wantErr: `invalid "data_time_range"`,
		},
		{
			name: "invalid metrics view data_time_range",
			yaml: `
type: metrics_view
version: 1
model: m1
timeseries: id
data_time_range: "garbage"
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
`,
			wantErr: `invalid "data_time_range"`,
		},
		{
			name: "unbounded metrics view data_time_range (inf)",
			yaml: `
type: metrics_view
version: 1
model: m1
timeseries: id
data_time_range: "inf"
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
`,
			wantErr: `must have a bounded start`,
		},
		{
			name: "unbounded metrics view data_time_range (earliest to now)",
			yaml: `
type: metrics_view
version: 1
model: m1
timeseries: id
data_time_range: "earliest to now"
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
`,
			wantErr: `must have a bounded start`,
		},
		{
			name: "unbounded rollup data_time_range (inf)",
			yaml: `
type: metrics_view
version: 1
model: m1
timeseries: id
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
rollups:
  - model: r1
    time_grain: day
    measures:
      - count
    data_time_range: "inf"
`,
			wantErr: `must have a bounded start`,
		},
		{
			name: "base_time_grain without timeseries",
			yaml: `
type: metrics_view
version: 1
model: m1
base_time_grain: day
measures:
- name: count
  expression: "COUNT(*)"
`,
			wantErr: `"base_time_grain" requires a "timeseries" to be defined`,
		},
		{
			name: "base_time_zone without base_time_grain",
			yaml: `
type: metrics_view
version: 1
model: m1
timeseries: id
base_time_zone: America/New_York
measures:
- name: count
  expression: "COUNT(*)"
`,
			wantErr: `"base_time_zone" requires "base_time_grain" to be set`,
		},
		{
			name: "invalid base_time_zone",
			yaml: `
type: metrics_view
version: 1
model: m1
timeseries: id
base_time_grain: day
base_time_zone: Mars/Olympus
measures:
- name: count
  expression: "COUNT(*)"
`,
			wantErr: `invalid "base_time_zone"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{
				`rill.yaml`:              ``,
				`models/m1.sql`:          `SELECT 1 AS id`,
				`metrics_views/mv1.yaml`: tt.yaml,
			}
			ctx := context.Background()
			repo := makeRepo(t, files)
			p, err := Parse(ctx, repo, "", "", "duckdb", true)
			require.NoError(t, err)
			require.NotEmpty(t, p.Errors)
			require.Contains(t, p.Errors[0].Message, tt.wantErr)
		})
	}
}

func TestMetricsViewAnnotationsValidation(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "annotation with neither model nor table",
			yaml: `
type: metrics_view
version: 1
model: m1
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
annotations:
- name: releases
`,
			wantErr: `must set a value for either the "model" field or the "table" field for annotation`,
		},
		{
			name: "annotation with both model and table",
			yaml: `
type: metrics_view
version: 1
model: m1
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
annotations:
- name: releases
  model: a1
  table: a1
`,
			wantErr: `cannot set both the "model" field and the "table" field for annotation`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{
				`rill.yaml`:              ``,
				`models/m1.sql`:          `SELECT 1 AS id, 'a' AS publisher`,
				`metrics_views/mv1.yaml`: tt.yaml,
			}
			ctx := context.Background()
			repo := makeRepo(t, files)
			p, err := Parse(ctx, repo, "", "", "duckdb", true)
			require.NoError(t, err)
			require.NotEmpty(t, p.Errors)
			require.Contains(t, p.Errors[0].Message, tt.wantErr)
		})
	}
}

func TestMetricsViewAnnotationsOnDerivedMetricsView(t *testing.T) {
	// Annotations declare their own model/table, so they must be accepted on a
	// parent-based derived metrics view even though it has no model/table itself.
	files := map[string]string{
		`rill.yaml`:     ``,
		`models/m1.sql`: `SELECT 1 AS id, 'a' AS publisher`,
		`models/a1.sql`: `SELECT 1 AS id`,
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
`,
		`metrics_views/mv2.yaml`: `
type: metrics_view
version: 1
parent: mv1
annotations:
- name: releases
  model: a1
`,
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Empty(t, p.Errors)

	mv2 := p.Resources[ResourceName{Kind: ResourceKindMetricsView, Name: "mv2"}]
	require.NotNil(t, mv2)
	require.Len(t, mv2.MetricsViewSpec.Annotations, 1)
	require.Equal(t, "releases", mv2.MetricsViewSpec.Annotations[0].Name)
	require.Equal(t, "a1", mv2.MetricsViewSpec.Annotations[0].Model)
}

func TestMetricsViewDerivedOverrides(t *testing.T) {
	files := map[string]string{
		`rill.yaml`:     ``,
		`models/m1.sql`: `SELECT now() AS ts, 'DK' AS country, 1 AS revenue`,
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
timeseries: ts
dimensions:
- column: country
measures:
- name: revenue
  expression: SUM(revenue)
  format_preset: humanize
- name: orders
  expression: COUNT(*)
`,
		// No version, so it emits an explore.
		`metrics_views/mv2.yaml`: `
type: metrics_view
parent: mv1
timeseries: ts
dimensions:
# A YAML merge key works like inline keys.
- <<: {name: country, display_name: Market}
  tags: [geo]
measures:
- name: revenue
  display_name: Net revenue
  description: Revenue after refunds
  format_d3: ",.2f"
  format_d3_locale:
    currency: ["", " kr"]
  lower_is_better: true
  valid_percent_of_total: true
`,
	}

	p, err := Parse(context.Background(), makeRepo(t, files), "", "", "duckdb", true)
	require.NoError(t, err)
	require.Empty(t, p.Errors)

	// The spec holds only the overridden keys; the executor merges them over the parent's fields.
	mv2 := p.Resources[ResourceName{Kind: ResourceKindMetricsView, Name: "mv2"}].MetricsViewSpec
	require.Equal(t, []*runtimev1.MetricsViewSpec_Dimension{
		{Name: "country", DisplayName: "Market", Tags: []string{"geo"}},
	}, mv2.Dimensions)
	require.Equal(t, []*runtimev1.MetricsViewSpec_Measure{{
		Name:                "revenue",
		DisplayName:         "Net revenue",
		Description:         "Revenue after refunds",
		FormatD3:            ",.2f",
		FormatD3Locale:      must(structpb.NewStruct(map[string]any{"currency": []any{"", " kr"}})),
		LowerIsBetter:       true,
		ValidPercentOfTotal: true,
	}}, mv2.Measures)

	// The emitted explore selects every field of the merged metrics view, not just the overridden ones.
	e2 := p.Resources[ResourceName{Kind: ResourceKindExplore, Name: "mv2"}].ExploreSpec
	require.Empty(t, e2.Dimensions)
	require.Empty(t, e2.Measures)
	require.Equal(t, &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}}, e2.DimensionsSelector)
	require.Equal(t, &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}}, e2.MeasuresSelector)
}

func TestMetricsViewDerivedOverrideErrors(t *testing.T) {
	cases := []struct {
		name    string
		env     string
		yaml    string
		wantErr string
	}{
		{
			name:    "dimension column",
			yaml:    "dimensions:\n- name: country\n  column: country",
			wantErr: `dimension "country": cannot set "column" in a derived metrics view, which can only override these keys of its parent's dimensions: display_name, description, tags`,
		},
		{
			name:    "dimension expression",
			yaml:    "dimensions:\n- name: country\n  expression: upper(country)",
			wantErr: `dimension "country": cannot set "expression"`,
		},
		{
			name:    "dimension type",
			yaml:    "dimensions:\n- name: country\n  type: geo",
			wantErr: `dimension "country": cannot set "type"`,
		},
		{
			name:    "dimension key with a zero value",
			yaml:    "dimensions:\n- name: country\n  unnest: false",
			wantErr: `dimension "country": cannot set "unnest"`,
		},
		{
			name:    "deprecated label",
			yaml:    "dimensions:\n- name: country\n  label: Market",
			wantErr: `dimension "country": cannot set "label"`,
		},
		{
			name:    "measure expression",
			yaml:    "measures:\n- name: revenue\n  expression: SUM(revenue) * 2",
			wantErr: `measure "revenue": cannot set "expression" in a derived metrics view, which can only override these keys of its parent's measures: display_name, description, tags, format_preset, format_d3, format_d3_locale, lower_is_better, valid_percent_of_total`,
		},
		{
			name:    "measure type",
			yaml:    "measures:\n- name: revenue\n  type: simple",
			wantErr: `measure "revenue": cannot set "type"`,
		},
		{
			name:    "measure window",
			yaml:    "measures:\n- name: revenue\n  window: time",
			wantErr: `measure "revenue": cannot set "window"`,
		},
		{
			name:    "measure per",
			yaml:    "measures:\n- name: revenue\n  per: country",
			wantErr: `measure "revenue": cannot set "per"`,
		},
		{
			name:    "measure requires",
			yaml:    "measures:\n- name: revenue\n  requires: [country]",
			wantErr: `measure "revenue": cannot set "requires"`,
		},
		{
			name:    "flag turned off",
			yaml:    "measures:\n- name: revenue\n  lower_is_better: false",
			wantErr: `measure "revenue": cannot set "lower_is_better" to false in a derived metrics view, which can override a value set by its parent but not clear it`,
		},
		{
			name:    "empty description",
			yaml:    "dimensions:\n- name: country\n  description: ''",
			wantErr: `dimension "country": cannot set "description" to an empty value`,
		},
		{
			name:    "empty locale",
			yaml:    "measures:\n- name: revenue\n  format_d3_locale: {}",
			wantErr: `measure "revenue": cannot set "format_d3_locale" to an empty value`,
		},
		{
			name:    "empty tags",
			yaml:    "measures:\n- name: revenue\n  tags: []",
			wantErr: `measure "revenue": cannot set "tags" to an empty value`,
		},
		{
			name:    "both formats",
			yaml:    "measures:\n- name: revenue\n  format_preset: humanize\n  format_d3: ',.2f'",
			wantErr: `measure "revenue": cannot set both "format_preset" and "format_d3"`,
		},
		{
			name:    "preset with a locale",
			yaml:    "measures:\n- name: revenue\n  format_preset: humanize\n  format_d3_locale: {decimal: ','}",
			wantErr: `measure "revenue": cannot set both "format_preset" and "format_d3_locale"`,
		},
		{
			name:    "missing name",
			yaml:    "measures:\n- display_name: Revenue",
			wantErr: `measures[0]: must set "name" to the parent measure it overrides`,
		},
		{
			name:    "overridden twice",
			yaml:    "dimensions:\n- name: country\n  display_name: Market\n- name: Country\n  description: Country code",
			wantErr: `dimension "Country" is overridden more than once`,
		},
		{
			name:    "merged key",
			yaml:    "measures:\n- <<: {name: revenue, expression: SUM(revenue)}",
			wantErr: `measure "revenue": cannot set "expression"`,
		},
		{
			name:    "environment override",
			env:     "dev",
			yaml:    "measures:\n- name: revenue\n  display_name: Revenue\ndev:\n  measures:\n  - name: revenue\n    expression: SUM(revenue) * 2",
			wantErr: `measure "revenue": cannot set "expression"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				`rill.yaml`:     ``,
				`models/m1.sql`: `SELECT 'DK' AS country, 1 AS revenue`,
				`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- name: revenue
  expression: SUM(revenue)
`,
				`metrics_views/mv2.yaml`: "type: metrics_view\nversion: 1\nparent: mv1\n" + tc.yaml,
			}
			p, err := Parse(context.Background(), makeRepo(t, files), "", tc.env, "duckdb", true)
			require.NoError(t, err)
			require.Len(t, p.Errors, 1)
			require.Equal(t, "/metrics_views/mv2.yaml", p.Errors[0].FilePath)
			require.Contains(t, p.Errors[0].Message, tc.wantErr)
		})
	}
}

func TestMetricsViewDataTimeRangeBounded(t *testing.T) {
	// Bounded ranges (relative and absolute) must pass validation; only an unbounded start is rejected.
	for _, expr := range []string{"-90d to now", "-1Y to now", "2020-01-01 to now", "-3M to -1M"} {
		t.Run(expr, func(t *testing.T) {
			yaml := `
type: metrics_view
version: 1
model: m1
timeseries: id
data_time_range: "` + expr + `"
dimensions:
- name: publisher
  column: publisher
measures:
- name: count
  expression: "COUNT(*)"
rollups:
  - model: r1
    time_grain: day
    measures:
      - count
    data_time_range: "` + expr + `"
`
			files := map[string]string{
				`rill.yaml`:              ``,
				`models/m1.sql`:          `SELECT 1 AS id`,
				`models/r1.sql`:          `SELECT 1 AS id`,
				`metrics_views/mv1.yaml`: yaml,
			}
			p, err := Parse(context.Background(), makeRepo(t, files), "", "", "duckdb", true)
			require.NoError(t, err)
			require.Empty(t, p.Errors)
		})
	}
}

func TestMetricsViewMaxQueryTimeRange(t *testing.T) {
	mvBody := func(maxRange string) string {
		s := `
type: metrics_view
version: 1
model: m1
dimensions:
- name: foo
  column: id
measures:
- name: count
  expression: COUNT(*)
`
		if maxRange != "" {
			s += "max_query_time_range: " + maxRange + "\n"
		}
		return s
	}

	t.Run("valid", func(t *testing.T) {
		files := map[string]string{
			`rill.yaml`:              ``,
			`models/m1.sql`:          `SELECT 1 AS id`,
			`metrics_views/mv1.yaml`: mvBody("P90D"),
		}
		ctx := context.Background()
		repo := makeRepo(t, files)
		p, err := Parse(ctx, repo, "", "", "duckdb", true)
		require.NoError(t, err)
		require.Empty(t, p.Errors)

		var mv *runtimev1.MetricsViewSpec
		for _, r := range p.Resources {
			if r.MetricsViewSpec != nil {
				mv = r.MetricsViewSpec
				break
			}
		}
		require.NotNil(t, mv)
		require.Equal(t, "P90D", mv.MaxQueryTimeRange)
	})

	for _, bad := range []string{"garbage", "rill-PM", "inf", "PT12H", "PT1H30M", "P1DT6H"} {
		t.Run("invalid_"+bad, func(t *testing.T) {
			files := map[string]string{
				`rill.yaml`:              ``,
				`models/m1.sql`:          `SELECT 1 AS id`,
				`metrics_views/mv1.yaml`: mvBody(bad),
			}
			ctx := context.Background()
			repo := makeRepo(t, files)
			p, err := Parse(ctx, repo, "", "", "duckdb", true)
			require.NoError(t, err)
			require.NotEmpty(t, p.Errors)
			require.Contains(t, p.Errors[0].Message, "max_query_time_range")
		})
	}
}

func TestMetricsViewDataTimeRange(t *testing.T) {
	files := map[string]string{
		`rill.yaml`:               ``,
		`models/m1.sql`:           `SELECT 1 AS id, 'a' AS publisher`,
		`models/rollup_daily.sql`: `SELECT 1 AS id`,
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
timeseries: id
data_time_range: -5Y to now
dimensions:
- name: publisher
  column: publisher
measures:
- name: total_impressions
  expression: "SUM(impressions)"
rollups:
  - model: rollup_daily
    time_grain: day
    data_time_range: -1Y to now
    dimensions:
      - publisher
    measures:
      - total_impressions
`,
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Empty(t, p.Errors)

	var mvSpec *runtimev1.MetricsViewSpec
	for _, r := range p.Resources {
		if r.Name.Kind == ResourceKindMetricsView && r.Name.Name == "mv1" {
			mvSpec = r.MetricsViewSpec
			break
		}
	}
	require.NotNil(t, mvSpec)
	require.Equal(t, "-5Y to now", mvSpec.DataTimeRange)
	require.Len(t, mvSpec.Rollups, 1)
	require.Equal(t, "-1Y to now", mvSpec.Rollups[0].DataTimeRange)
}

func TestMetricsViewInlineExploreFieldSelectors(t *testing.T) {
	mvYAML := func(explore string) string {
		return `
type: metrics_view
version: 1
model: m1
dimensions:
- name: foo
  expression: id
measures:
- name: count
  expression: COUNT(*)
` + explore
	}

	files := map[string]string{
		`rill.yaml`:     ``,
		`models/m1.sql`: `SELECT 1 AS id`,
		// No selectors: defaults to all dimensions and measures
		`metrics_views/mv1.yaml`: mvYAML(`
explore: {}
`),
		// Star and exclude selectors
		`metrics_views/mv2.yaml`: mvYAML(`
explore:
  dimensions: '*'
  measures:
    exclude: count
`),
		// List and expression selectors
		`metrics_views/mv3.yaml`: mvYAML(`
explore:
  dimensions: [foo]
  measures:
    regex: 'count.*'
`),
		// A null explore does not enable the inline explore
		`metrics_views/mv4.yaml`: mvYAML(`
explore:
`),
		// An explicitly skipped explore is not emitted either
		`metrics_views/mv5.yaml`: mvYAML(`
explore:
  skip: true
`),
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Empty(t, p.Errors)

	explores := map[string]*runtimev1.ExploreSpec{}
	for _, r := range p.Resources {
		if r.Name.Kind == ResourceKindExplore {
			explores[r.Name.Name] = r.ExploreSpec
		}
	}
	require.Len(t, explores, 3)

	e1 := explores["mv1"]
	require.True(t, e1.DefinedInMetricsView)
	require.Equal(t, "mv1", e1.MetricsView)
	require.Empty(t, e1.Dimensions)
	require.Equal(t, &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}}, e1.DimensionsSelector)
	require.Empty(t, e1.Measures)
	require.Equal(t, &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}}, e1.MeasuresSelector)

	e2 := explores["mv2"]
	require.True(t, e2.DefinedInMetricsView)
	require.Equal(t, &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}}, e2.DimensionsSelector)
	require.Equal(t, &runtimev1.FieldSelector{Invert: true, Selector: &runtimev1.FieldSelector_Fields{Fields: &runtimev1.StringListValue{Values: []string{"count"}}}}, e2.MeasuresSelector)

	e3 := explores["mv3"]
	require.True(t, e3.DefinedInMetricsView)
	require.Equal(t, []string{"foo"}, e3.Dimensions)
	require.Nil(t, e3.DimensionsSelector)
	require.Equal(t, &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_Regex{Regex: "count.*"}}, e3.MeasuresSelector)
}

func TestMetricsViewExactExpression(t *testing.T) {
	ctx := context.Background()

	t.Run("parsed into the spec", func(t *testing.T) {
		repo := makeRepo(t, map[string]string{
			`rill.yaml`:     ``,
			`models/m1.sql`: `SELECT 1 AS user_id`,
			`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
measures:
- name: users
  expression: approx_count_distinct(user_id)
  exact_expression: count(DISTINCT user_id)
- name: records
  expression: count(*)
`,
		})
		p, err := Parse(ctx, repo, "", "", "duckdb", true)
		require.NoError(t, err)
		require.Empty(t, p.Errors)

		mv := p.Resources[ResourceName{Kind: ResourceKindMetricsView, Name: "mv1"}]
		require.NotNil(t, mv)
		require.Len(t, mv.MetricsViewSpec.Measures, 2)
		require.Equal(t, "approx_count_distinct(user_id)", mv.MetricsViewSpec.Measures[0].Expression)
		require.Equal(t, "count(DISTINCT user_id)", mv.MetricsViewSpec.Measures[0].ExactExpression)
		require.Empty(t, mv.MetricsViewSpec.Measures[1].ExactExpression)
	})

	t.Run("requires expression", func(t *testing.T) {
		repo := makeRepo(t, map[string]string{
			`rill.yaml`:     ``,
			`models/m1.sql`: `SELECT 1 AS user_id`,
			`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
measures:
- name: users
  exact_expression: count(DISTINCT user_id)
`,
		})
		p, err := Parse(ctx, repo, "", "", "duckdb", true)
		require.NoError(t, err)
		require.NotEmpty(t, p.Errors)
		require.Contains(t, p.Errors[0].Message, `"exact_expression" can only be set if "expression" is set`)
	})

	t.Run("only on simple measures without a window", func(t *testing.T) {
		for name, measure := range map[string]string{
			"derived": `
- name: users_per_record
  requires: [records]
  expression: records / 2
  exact_expression: records / 2
`,
			"window": `
- name: running_users
  expression: approx_count_distinct(user_id)
  exact_expression: count(DISTINCT user_id)
  window:
    order: ts
`,
		} {
			t.Run(name, func(t *testing.T) {
				repo := makeRepo(t, map[string]string{
					`rill.yaml`:     ``,
					`models/m1.sql`: `SELECT 1 AS user_id, now() AS ts`,
					`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
timeseries: ts
measures:
- name: records
  expression: count(*)
` + measure,
				})
				p, err := Parse(ctx, repo, "", "", "duckdb", true)
				require.NoError(t, err)
				require.NotEmpty(t, p.Errors)
				require.Contains(t, p.Errors[0].Message, `"exact_expression" can only be set on simple measures without a window`)
			})
		}
	})
}

func TestParseTimeGrains(t *testing.T) {
	// Spellings and normalization: duplicates are dropped and the list is sorted from fine to coarse.
	grains, err := parseTimeGrains([]string{"day", "10 minutes", "hour", "6h", "10m", "D"}, runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED)
	require.NoError(t, err)
	require.Equal(t, []runtimev1.TimeGrain{
		runtimev1.TimeGrain_TIME_GRAIN_10_MINUTE,
		runtimev1.TimeGrain_TIME_GRAIN_HOUR,
		runtimev1.TimeGrain_TIME_GRAIN_6_HOUR,
		runtimev1.TimeGrain_TIME_GRAIN_DAY,
	}, grains)

	// Not set vs explicitly empty.
	grains, err = parseTimeGrains(nil, runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED)
	require.NoError(t, err)
	require.Nil(t, grains)
	_, err = parseTimeGrains([]string{}, runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED)
	require.ErrorContains(t, err, "must not be empty")

	// Rejections.
	_, err = parseTimeGrains([]string{"7m"}, runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED)
	require.ErrorContains(t, err, "unsupported time grain")
	_, err = parseTimeGrains([]string{"millisecond"}, runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED)
	require.ErrorContains(t, err, `must be at least "second"`)
	_, err = parseTimeGrains([]string{"10m", "day"}, runtimev1.TimeGrain_TIME_GRAIN_HOUR)
	require.ErrorContains(t, err, `smaller than "smallest_time_grain"`)
	_, err = parseTimeGrains([]string{"fortnight"}, runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED)
	require.ErrorContains(t, err, "invalid time grain")

	// Multiples are rejected wherever only standard grains make sense.
	_, err = parseStandardTimeGrain("10m")
	require.ErrorContains(t, err, `can only be listed in "time_grains"`)
	tg, err := parseStandardTimeGrain("hour")
	require.NoError(t, err)
	require.Equal(t, runtimev1.TimeGrain_TIME_GRAIN_HOUR, tg)
}

func TestParseMetricsViewTimeGrains(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`:     ``,
		`models/m1.sql`: `SELECT 1 AS id, '2025-01-01T00:00:00Z'::TIMESTAMP AS ts`,
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
timeseries: ts
smallest_time_grain: minute
time_grains: [day, 10m, hour, 30m]
dimensions:
- column: id
measures:
- name: count
  expression: COUNT(*)
`,
		`metrics_views/mv2.yaml`: `
type: metrics_view
version: 1
model: m1
timeseries: ts
smallest_time_grain: 10m
dimensions:
- column: id
measures:
- name: count
  expression: COUNT(*)
`,
	})

	p, err := Parse(ctx, repo, "", "", "duckdb", false)
	require.NoError(t, err)

	mv1 := p.Resources[ResourceName{Kind: ResourceKindMetricsView, Name: "mv1"}]
	require.NotNil(t, mv1)
	require.Equal(t, []runtimev1.TimeGrain{
		runtimev1.TimeGrain_TIME_GRAIN_10_MINUTE,
		runtimev1.TimeGrain_TIME_GRAIN_30_MINUTE,
		runtimev1.TimeGrain_TIME_GRAIN_HOUR,
		runtimev1.TimeGrain_TIME_GRAIN_DAY,
	}, mv1.MetricsViewSpec.TimeGrains)

	// A multiple is not a valid smallest_time_grain.
	require.Len(t, p.Errors, 1)
	require.Equal(t, "/metrics_views/mv2.yaml", p.Errors[0].FilePath)
	require.Contains(t, p.Errors[0].Message, `can only be listed in "time_grains"`)
}
