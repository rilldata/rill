package parser

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	_ "github.com/rilldata/rill/runtime/drivers/file"
)

func TestRillYAML(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: `
display_name: Hello world
description: This project says hello to the world

connectors:
- name: my-s3
  type: s3
  defaults:
    region: us-east-1

env:
  foo: bar

mock_users:
- email: foo@bar.com
  custom_attribute: yeah
`,
	})

	res, err := ParseRillYAML(ctx, repo, "")
	require.NoError(t, err)

	require.Equal(t, res.DisplayName, "Hello world")
	require.Equal(t, res.Description, "This project says hello to the world")

	require.Len(t, res.Connectors, 1)
	require.Equal(t, "my-s3", res.Connectors[0].Name)
	require.Equal(t, "s3", res.Connectors[0].Type)
	require.Len(t, res.Connectors[0].Defaults, 1)
	require.Equal(t, "us-east-1", res.Connectors[0].Defaults["region"])

	require.Len(t, res.Variables, 1)
	require.Equal(t, "foo", res.Variables[0].Name)
	require.Equal(t, "bar", res.Variables[0].Default)
}

func TestRillYAMLEmbedOpenURL(t *testing.T) {
	ctx := context.Background()

	// Not set by default
	repo := makeRepo(t, map[string]string{`rill.yaml`: ``})
	res, err := ParseRillYAML(ctx, repo, "")
	require.NoError(t, err)
	require.Empty(t, res.EmbedOpenURL)

	repo = makeRepo(t, map[string]string{`rill.yaml`: `
embeds:
  open_url: https://app.acme.com/analytics/open?tenant=foo
`})
	res, err = ParseRillYAML(ctx, repo, "")
	require.NoError(t, err)
	require.Equal(t, "https://app.acme.com/analytics/open?tenant=foo", res.EmbedOpenURL)

	// Must be an absolute http(s) URL
	repo = makeRepo(t, map[string]string{`rill.yaml`: `
embeds:
  open_url: /analytics/open
`})
	p, err := Parse(ctx, repo, "", "", "duckdb", false)
	require.NoError(t, err)
	require.Len(t, p.Errors, 1)
	require.Contains(t, p.Errors[0].Message, `invalid property "embeds.open_url"`)
}

func TestRillYAMLFeatures(t *testing.T) {
	tt := []struct {
		yaml    string
		want    map[string]string
		wantErr bool
	}{
		{
			yaml: ` `,
			want: map[string]string{},
		},
		{
			yaml:    `features: 10`,
			wantErr: true,
		},
		{
			yaml: `features: []`,
			want: map[string]string{},
		},
		{
			yaml: `features: {}`,
			want: map[string]string{},
		},
		{
			yaml: `
features:
  foo: true
  bar: false
`,
			want: map[string]string{"foo": "true", "bar": "false"},
		},
		{
			yaml: `
features:
- foo
- bar
`,
			want: map[string]string{"foo": "true", "bar": "true"},
		},
		{
			yaml: `
features:
  templated_embed: '{{ .user.embed }}'
  templated_user: '{{ eq (.user.domain) "rilldata.com" }}'
`,
			want: map[string]string{"templated_embed": "{{ .user.embed }}", "templated_user": "{{ eq (.user.domain) \"rilldata.com\" }}"},
		},
		{
			yaml: `
features:
  invalid: '{{'
`,
			wantErr: true,
		},
		{
			yaml: `
features:
  snake_case: true
  camelCase: false
`,
			want: map[string]string{"snake_case": "true", "camel_case": "false"},
		},
	}

	for i, tc := range tt {
		t.Run(fmt.Sprintf("case=%d", i), func(t *testing.T) {
			ctx := context.Background()
			repo := makeRepo(t, map[string]string{
				`rill.yaml`: tc.yaml,
			})

			res, err := ParseRillYAML(ctx, repo, "")
			if tc.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tc.want, res.FeatureFlags)
		})
	}
}

func TestComplete(t *testing.T) {
	files := map[string]string{
		// rill.yaml
		`rill.yaml`: ``,
		// init.sql
		`init.sql`: `
{{ configure "max_version" 2 }}
INSTALL 'hello';
`,
		// source s1
		`sources/s1.yaml`: `
connector: s3
path: hello
`,
		// source s2
		`sources/s2.sql`: `
-- @connector: postgres
-- @refresh.cron: 0 0 * * *
SELECT 1
`,
		// model m1
		`models/m1.sql`: `
SELECT 1
`,
		// model m2
		`models/m2.sql`: `
SELECT * FROM m1
`,
		`models/m2.yaml`: `
materialize: true
`,
		// dashboard d1
		`metrics/d1.yaml`: `
version: 1
type: metrics_view
model: m2
dimensions:
  - name: a
    column: a
measures:
  - name: b
    expression: count(*)
    format_d3: "0,0"
    format_d3_locale:
        currency: ["£", ""]
first_day_of_week: 7
first_month_of_year: 3
`,
		// explore e1
		`explores/e1.yaml`: `
type: explore
display_name: E1
metrics_view: d1
measures:
  - b
time_ranges:
  - P2W
  - range: P4W
  - range: P2M
    comparison_offsets:
      - P1M
      - offset: P4M
        range: P2M
defaults:
  time_range: P4W
`,
		// migration c1
		`custom/c1.yml`: `
type: migration
max_version: 3
sql: |
  CREATE TABLE a(a integer);
`,
		// model c2
		`custom/c2.sql`: `
{{ configure "type" "model" }}
{{ configure "materialize" true }}
SELECT * FROM {{ ref "m2" }}
`,
		// connector s3
		`connectors/s3.yaml`: `
type: connector
region: us-east-1
driver: s3
dev:
  bucket: "my-bucket-dev"
prod:
  bucket: "my-bucket-prod"
`,
		// connector postgres
		`connectors/postgres.yaml`: `
driver: postgres
database: postgres
schema: default
`,
	}

	timeRange := "P4W"
	resources := []*Resource{
		// init.sql
		{
			Name:  ResourceName{Kind: ResourceKindMigration, Name: "init"},
			Paths: []string{"/init.sql"},
			MigrationSpec: &runtimev1.MigrationSpec{
				Connector: "duckdb",
				Version:   2,
				Sql:       strings.TrimSpace(files["init.sql"]),
			},
		},
		// source s1
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "s1"},
			Paths: []string{"/sources/s1.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindConnector, Name: "s3"}},
			ModelSpec: &runtimev1.ModelSpec{
				InputConnector:   "s3",
				OutputConnector:  "duckdb",
				InputProperties:  must(structpb.NewStruct(map[string]any{"path": "hello"})),
				OutputProperties: must(structpb.NewStruct(map[string]any{"materialize": true})),
				RefreshSchedule:  &runtimev1.Schedule{RefUpdate: true},
				DefinedAsSource:  true,
				ChangeMode:       runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		// source s2
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "s2"},
			Paths: []string{"/sources/s2.sql"},
			Refs:  []ResourceName{{Kind: ResourceKindConnector, Name: "postgres"}},
			ModelSpec: &runtimev1.ModelSpec{
				InputConnector:   "postgres",
				OutputConnector:  "duckdb",
				InputProperties:  must(structpb.NewStruct(map[string]any{"sql": strings.TrimSpace(files["sources/s2.sql"])})),
				OutputProperties: must(structpb.NewStruct(map[string]any{"materialize": true})),
				RefreshSchedule:  &runtimev1.Schedule{RefUpdate: true, Cron: "0 0 * * *"},
				DefinedAsSource:  true,
				ChangeMode:       runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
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
			Refs:  []ResourceName{{Kind: ResourceKindModel, Name: "m1"}},
			Paths: []string{"/models/m2.yaml", "/models/m2.sql"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule:  &runtimev1.Schedule{RefUpdate: true},
				InputConnector:   "duckdb",
				InputProperties:  must(structpb.NewStruct(map[string]any{"sql": strings.TrimSpace(files["models/m2.sql"])})),
				OutputConnector:  "duckdb",
				OutputProperties: must(structpb.NewStruct(map[string]any{"materialize": true})),
				ChangeMode:       runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		// dashboard d1
		{
			Name:  ResourceName{Kind: ResourceKindMetricsView, Name: "d1"},
			Refs:  []ResourceName{{Kind: ResourceKindModel, Name: "m2"}},
			Paths: []string{"/metrics/d1.yaml"},
			MetricsViewSpec: &runtimev1.MetricsViewSpec{
				Connector:   "duckdb",
				Model:       "m2",
				DisplayName: "D1",
				Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
					{Name: "a", DisplayName: "A", Column: "a"},
				},
				Measures: []*runtimev1.MetricsViewSpec_Measure{
					{
						Name:           "b",
						DisplayName:    "B",
						Expression:     "count(*)",
						Type:           runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE,
						FormatD3:       "0,0",
						FormatD3Locale: must(structpb.NewStruct(map[string]any{"currency": []any{"£", ""}})),
					},
				},
				FirstDayOfWeek:   7,
				FirstMonthOfYear: 3,
			},
		},
		// explore e1
		{
			Name:  ResourceName{Kind: ResourceKindExplore, Name: "e1"},
			Refs:  []ResourceName{{Kind: ResourceKindMetricsView, Name: "d1"}},
			Paths: []string{"/explores/e1.yaml"},
			ExploreSpec: &runtimev1.ExploreSpec{
				DisplayName:        "E1",
				MetricsView:        "d1",
				DimensionsSelector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}},
				Measures:           []string{"b"},
				TimeRanges: []*runtimev1.ExploreTimeRange{
					{Range: "P2W"},
					{Range: "P4W"},
					{
						Range: "P2M",
						ComparisonTimeRanges: []*runtimev1.ExploreComparisonTimeRange{
							{Offset: "P1M"},
							{Offset: "P4M", Range: "P2M"},
						},
					},
				},
				AllowCustomTimeRange: true,
				DefaultPreset: &runtimev1.ExplorePreset{
					DimensionsSelector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}},
					MeasuresSelector:   &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}},
					TimeRange:          &timeRange,
					ComparisonMode:     runtimev1.ExploreComparisonMode_EXPLORE_COMPARISON_MODE_NONE,
				},
			},
		},
		// migration c1
		{
			Name:  ResourceName{Kind: ResourceKindMigration, Name: "c1"},
			Paths: []string{"/custom/c1.yml"},
			MigrationSpec: &runtimev1.MigrationSpec{
				Connector: "duckdb",
				Version:   3,
				Sql:       "CREATE TABLE a(a integer);",
			},
		},
		// model c2
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "c2"},
			Refs:  []ResourceName{{Kind: ResourceKindModel, Name: "m2"}},
			Paths: []string{"/custom/c2.sql"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				InputConnector:  "duckdb",
				InputProperties: must(structpb.NewStruct(map[string]any{
					"sql": strings.TrimSpace(files["custom/c2.sql"]),
				})),
				OutputConnector:  "duckdb",
				OutputProperties: must(structpb.NewStruct(map[string]any{"materialize": true})),
				ChangeMode:       runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		// postgres
		{
			Name:  ResourceName{Kind: ResourceKindConnector, Name: "postgres"},
			Paths: []string{"/connectors/postgres.yaml"},
			ConnectorSpec: &runtimev1.ConnectorSpec{
				Driver:     "postgres",
				Properties: must(structpb.NewStruct(map[string]any{"database": "postgres", "schema": "default"})),
			},
		},
		// s3
		{
			Name:  ResourceName{Kind: ResourceKindConnector, Name: "s3"},
			Paths: []string{"/connectors/s3.yaml"},
			ConnectorSpec: &runtimev1.ConnectorSpec{
				Driver:     "s3",
				Properties: must(structpb.NewStruct(map[string]any{"region": "us-east-1"})),
			},
		},
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestLocationError(t *testing.T) {
	files := map[string]string{
		// rill.yaml
		`rill.yaml`: ``,
		// source s1
		`sources/s1.yaml`: `
connector: s3
path: hello
  world: foo
`,
		// model m1
		`/models/m1.sql`: `
-- @materialize: true
SELECT *

FRO m1
`,
	}

	errors := []*runtimev1.ParseError{
		{
			Message:       " mapping values are not allowed in this context",
			FilePath:      "/sources/s1.yaml",
			StartLocation: &runtimev1.CharLocation{Line: 4},
		},
		{
			Message:       "syntax error at or near \"m1\"",
			FilePath:      "/models/m1.sql",
			StartLocation: &runtimev1.CharLocation{Line: 5},
		},
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, nil, errors)
}

func TestFileSizeLimits(t *testing.T) {
	// padTo pads a file with a trailing comment line until it is size bytes long.
	padTo := func(data string, size int) string {
		return data + "#" + strings.Repeat("x", size-len(data)-1)
	}
	metricsView := `
type: metrics_view
model: m
measures:
  - expression: count(*)
`
	skill := `---
description: Large skill.
---

`

	repo := makeRepo(t, map[string]string{
		`rill.yaml`:                 ``,
		`metrics/large.yaml`:        padTo(metricsView, 200<<10),
		`metrics/too_large.yaml`:    padTo(metricsView, 600<<10),
		`skills/too-large/SKILL.md`: padTo(skill, 200<<10),
	})
	p, err := Parse(t.Context(), repo, "", "", "duckdb", true)
	require.NoError(t, err)

	// Project files can be up to 512 KB
	require.Contains(t, p.Resources, ResourceName{Kind: ResourceKindMetricsView, Name: "large"}.Normalized())
	require.NotContains(t, p.Resources, ResourceName{Kind: ResourceKindMetricsView, Name: "too_large"}.Normalized())

	// Skills keep a lower limit of 128 KB since they're loaded into the AI's context
	require.NotContains(t, p.Resources, ResourceName{Kind: ResourceKindSkill, Name: "too-large"}.Normalized())

	errs := make(map[string]string)
	for _, e := range p.Errors {
		errs[e.FilePath] = e.Message
	}
	require.Len(t, errs, 2)
	require.Contains(t, errs["/metrics/too_large.yaml"], "exceeds max size of 524288 bytes")
	require.Contains(t, errs["/skills/too-large/SKILL.md"], "exceeds max size of 131072 bytes")
}

func TestReparse(t *testing.T) {
	// Prepare
	ctx := context.Background()

	// Create empty project
	repo := makeRepo(t, map[string]string{`rill.yaml`: ``})
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, nil, nil)

	// Add a source
	putRepo(t, repo, map[string]string{
		`sources/s1.yaml`: `
connector: s3
path: hello
`,
	})
	s1 := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "s1"},
		Paths: []string{"/sources/s1.yaml"},
		ModelSpec: &runtimev1.ModelSpec{
			InputConnector:   "s3",
			OutputConnector:  "duckdb",
			InputProperties:  must(structpb.NewStruct(map[string]any{"path": "hello"})),
			OutputProperties: must(structpb.NewStruct(map[string]any{"materialize": true})),
			RefreshSchedule:  &runtimev1.Schedule{RefUpdate: true},
			DefinedAsSource:  true,
			ChangeMode:       runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}
	diff, err := p.Reparse(ctx, s1.Paths)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{s1}, nil)
	require.Equal(t, &Diff{
		Added: []ResourceName{s1.Name},
	}, diff)

	// Add a model
	putRepo(t, repo, map[string]string{
		`models/m1.sql`: `
SELECT * FROM foo
`,
	})
	m1 := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
		Paths: []string{"/models/m1.sql"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT * FROM foo"})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}
	diff, err = p.Reparse(ctx, m1.Paths)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{s1, m1}, nil)
	require.Equal(t, &Diff{
		Added: []ResourceName{m1.Name},
	}, diff)

	// Annotate the model with a YAML file
	putRepo(t, repo, map[string]string{
		`models/m1.yaml`: `
materialize: true
`,
	})
	m1.Paths = []string{"/models/m1.sql", "/models/m1.yaml"}
	m1.ModelSpec.OutputProperties = must(structpb.NewStruct(map[string]any{"materialize": true}))
	diff, err = p.Reparse(ctx, []string{"/models/m1.yaml"})
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{s1, m1}, nil)
	require.Equal(t, &Diff{
		Modified: []ResourceName{m1.Name},
	}, diff)

	// Modify the model's SQL
	putRepo(t, repo, map[string]string{
		`models/m1.sql`: `
SELECT * FROM bar
`,
	})
	m1.ModelSpec.InputProperties = must(structpb.NewStruct(map[string]any{"sql": "SELECT * FROM bar"}))
	diff, err = p.Reparse(ctx, []string{"/models/m1.sql"})
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{s1, m1}, nil)
	require.Equal(t, &Diff{
		Modified: []ResourceName{m1.Name},
	}, diff)

	// Rename the model to collide with the source
	putRepo(t, repo, map[string]string{
		`models/m1.sql`: `
-- @name: s1
SELECT * FROM bar
`,
	})
	diff, err = p.Reparse(ctx, []string{"/models/m1.sql"})
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{s1}, []*runtimev1.ParseError{
		{
			Message:  "name collision",
			FilePath: "/models/m1.sql",
		},
		{
			Message:  "name collision",
			FilePath: "/models/m1.yaml",
		},
	})
	require.Equal(t, &Diff{
		Deleted: []ResourceName{m1.Name},
	}, diff)

	// Put m1 back and add a syntax error in the source
	putRepo(t, repo, map[string]string{
		`models/m1.sql`: `
SELECT * FROM bar
`,
		`sources/s1.yaml`: `
connector: s3
path: hello
  world: path
`,
	})
	diff, err = p.Reparse(ctx, []string{"/models/m1.sql", "/sources/s1.yaml"})
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{m1}, []*runtimev1.ParseError{{
		Message:       "mapping values are not allowed in this context", // note: approximate string match
		FilePath:      "/sources/s1.yaml",
		StartLocation: &runtimev1.CharLocation{Line: 4},
	}})
	require.Equal(t, &Diff{
		Added:   []ResourceName{m1.Name},
		Deleted: []ResourceName{s1.Name},
	}, diff)

	// Delete the source
	deleteRepo(t, repo, s1.Paths[0])
	diff, err = p.Reparse(ctx, s1.Paths)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{m1}, nil)
	require.Equal(t, &Diff{}, diff)
}

func TestReparseSourceModelCollision(t *testing.T) {
	// Create project with model m1
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`models/m1.sql`: `
SELECT 10
		`,
	})
	m1 := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
		Paths: []string{"/models/m1.sql"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT 10"})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{m1}, nil)

	// Add colliding source m1
	putRepo(t, repo, map[string]string{
		`sources/m1.yaml`: `
connector: s3
path: hello
`,
	})
	s1 := &Resource{
		Name:  ResourceName{Kind: ResourceKindSource, Name: "m1"},
		Paths: []string{"/sources/m1.yaml"},
	}
	diff, err := p.Reparse(ctx, s1.Paths)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{m1}, []*runtimev1.ParseError{
		{
			Message:  "name collision",
			FilePath: "/sources/m1.yaml",
		},
	})
	require.Equal(t, &Diff{
		Added:   nil,
		Deleted: nil,
	}, diff)

	// Remove colliding source, verify model is restored
	deleteRepo(t, repo, "/sources/m1.yaml")
	diff, err = p.Reparse(ctx, s1.Paths)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{m1}, nil)
	require.Equal(t, &Diff{
		Added:   nil,
		Deleted: nil,
	}, diff)
}

func TestReparseNameCollision(t *testing.T) {
	// Create project with model m1
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`models/m1.sql`: `
SELECT 10
		`,
		`models/nested/m1.sql`: `
SELECT 20
		`,
		`models/m2.sql`: `
SELECT * FROM m1
		`,
	})
	m1 := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
		Paths: []string{"/models/m1.sql"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT 10"})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}
	m1Nested := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
		Paths: []string{"/models/nested/m1.sql"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT 20"})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}
	m2 := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "m2"},
		Paths: []string{"/models/m2.sql"},
		Refs:  []ResourceName{{Kind: ResourceKindModel, Name: "m1"}},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT * FROM m1"})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{m1, m2}, []*runtimev1.ParseError{
		{
			Message:  "name collision",
			FilePath: "/models/nested/m1.sql",
			External: true,
		},
	})

	// Remove colliding model, verify things still work
	deleteRepo(t, repo, "/models/m1.sql")
	diff, err := p.Reparse(ctx, m1.Paths)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{m1Nested, m2}, nil)
	require.Equal(t, &Diff{
		Modified: []ResourceName{m1.Name, m2.Name}, // m2 due to ref re-inference
	}, diff)
}

func TestReparseRillYAML(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{})

	mdl := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
		Paths: []string{"/models/m1.sql"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT 10"})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}
	perr := &runtimev1.ParseError{
		Message:  "rill.yaml not found",
		FilePath: "/rill.yaml",
	}

	// Parse empty project. Expect rill.yaml error.
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Nil(t, p.RillYAML)
	requireResourcesAndErrors(t, p, nil, []*runtimev1.ParseError{perr})

	// Add rill.yaml. Expect success.
	putRepo(t, repo, map[string]string{
		`rill.yaml`: ``,
	})
	diff, err := p.Reparse(ctx, []string{"/rill.yaml"})
	require.NoError(t, err)
	require.True(t, diff.Reloaded)
	require.NotNil(t, p.RillYAML)
	requireResourcesAndErrors(t, p, nil, nil)

	// Remove rill.yaml and add a model. Expect reloaded.
	deleteRepo(t, repo, "/rill.yaml")
	putRepo(t, repo, map[string]string{"/models/m1.sql": "SELECT 10"})
	diff, err = p.Reparse(ctx, []string{"/rill.yaml", "/models/m1.sql"})
	require.NoError(t, err)
	require.True(t, diff.Reloaded)
	require.Nil(t, p.RillYAML)
	requireResourcesAndErrors(t, p, []*Resource{mdl}, []*runtimev1.ParseError{perr})

	// Edit model. Expect nothing to happen because rill.yaml is still broken.
	putRepo(t, repo, map[string]string{"/models/m1.sql": "SELECT 20"})
	diff, err = p.Reparse(ctx, []string{"/models/m1.sql"})
	require.NoError(t, err)
	require.Equal(t, &Diff{Skipped: true}, diff)
	require.Nil(t, p.RillYAML)
	requireResourcesAndErrors(t, p, []*Resource{mdl}, []*runtimev1.ParseError{perr})

	// Fix rill.yaml. Expect reloaded.
	mdl.ModelSpec.InputProperties = must(structpb.NewStruct(map[string]any{"sql": "SELECT 20"}))
	putRepo(t, repo, map[string]string{"/rill.yaml": ""})
	diff, err = p.Reparse(ctx, []string{"/rill.yaml"})
	require.NoError(t, err)
	require.True(t, diff.Reloaded)
	require.NotNil(t, p.RillYAML)
	requireResourcesAndErrors(t, p, []*Resource{mdl}, nil)
}

func TestRefInferrence(t *testing.T) {
	// Create model referencing "bar"
	foo := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "foo"},
		Paths: []string{"/models/foo.sql"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT * FROM bar"})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		// rill.yaml
		`rill.yaml`: ``,
		// model foo
		`models/foo.sql`: `SELECT * FROM bar`,
	})
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{foo}, nil)

	// Add model "bar"
	foo.Refs = []ResourceName{{Kind: ResourceKindModel, Name: "bar"}}
	bar := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "bar"},
		Paths: []string{"/models/bar.sql"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT * FROM baz"})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}
	putRepo(t, repo, map[string]string{
		`models/bar.sql`: `SELECT * FROM baz`,
	})
	diff, err := p.Reparse(ctx, []string{"/models/bar.sql"})
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{foo, bar}, nil)
	require.Equal(t, &Diff{
		Added:    []ResourceName{bar.Name},
		Modified: []ResourceName{foo.Name},
	}, diff)

	// Remove "bar"
	foo.Refs = nil
	deleteRepo(t, repo, bar.Paths[0])
	diff, err = p.Reparse(ctx, []string{"/models/bar.sql"})
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{foo}, nil)
	require.Equal(t, &Diff{
		Modified: []ResourceName{foo.Name},
		Deleted:  []ResourceName{bar.Name},
	}, diff)
}

func TestConnectorRef(t *testing.T) {
	ctx := context.Background()
	files := map[string]string{
		// rill.yaml
		`rill.yaml`: ``,
		// connector duckdb
		`connectors/duckdb.yaml`: `
driver: duckdb
`,
		// model m1
		`models/m1.sql`: `
SELECT 1
`,
	}
	resources := []*Resource{
		// m1
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
			Paths: []string{"/models/m1.sql"},
			Refs:  []ResourceName{{Kind: ResourceKindConnector, Name: "duckdb"}},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				InputConnector:  "duckdb",
				InputProperties: must(structpb.NewStruct(map[string]any{"sql": strings.TrimSpace(files["models/m1.sql"])})),
				OutputConnector: "duckdb",
				ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		// duckdb connector
		{
			Name:  ResourceName{Kind: ResourceKindConnector, Name: "duckdb"},
			Paths: []string{"/connectors/duckdb.yaml"},
			ConnectorSpec: &runtimev1.ConnectorSpec{
				Driver: "duckdb",
			},
		},
	}
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestConnectorDeletion(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`connectors/duckdb.yaml`: `
type: connector
driver: duckdb
`,
		`models/m1.sql`: `SELECT 1`,
	})

	// Initial parse - model should ref the connector
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)

	m1 := p.Resources[ResourceName{Kind: ResourceKindModel, Name: "m1"}]
	require.NotNil(t, m1)
	require.Contains(t, m1.Refs, ResourceName{Kind: ResourceKindConnector, Name: "duckdb"})

	// Delete the connector file
	deleteRepo(t, repo, "/connectors/duckdb.yaml")

	// Reparse - model should no longer ref the deleted connector
	diff, err := p.Reparse(ctx, []string{"/connectors/duckdb.yaml"})
	require.NoError(t, err)
	require.Contains(t, diff.Deleted, ResourceName{Kind: ResourceKindConnector, Name: "duckdb"})
	require.Contains(t, diff.Modified, ResourceName{Kind: ResourceKindModel, Name: "m1"}, "model should be modified when connector is deleted")

	m1Updated := p.Resources[ResourceName{Kind: ResourceKindModel, Name: "m1"}]
	require.NotNil(t, m1Updated)
	require.NotContains(t, m1Updated.Refs, ResourceName{Kind: ResourceKindConnector, Name: "duckdb"}, "model should not ref deleted connector")
}

func TestConnectorTemplatedPropertiesOrder(t *testing.T) {
	// The project parser compares specs with proto.Equal to detect changes,
	// so re-parsing an unchanged connector must return its templated properties in the same order.
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`connectors/clickhouse.yaml`: `
type: connector
driver: clickhouse
mode: readwrite
dsn: "{{ .env.dsn }}"
write_dsn: "{{ .env.write_dsn }}"
password: "{{ .env.password }}"
`,
	})

	// Parse several times since an unstable order only shows up on some runs
	for range 20 {
		p, err := Parse(ctx, repo, "", "", "duckdb", true)
		require.NoError(t, err)
		r := p.Resources[ResourceName{Kind: ResourceKindConnector, Name: "clickhouse"}]
		require.NotNil(t, r)
		require.Equal(t, []string{"dsn", "password", "write_dsn"}, r.ConnectorSpec.TemplatedProperties)
	}
}

func BenchmarkReparse(b *testing.B) {
	ctx := context.Background()
	files := map[string]string{
		// rill.yaml
		`rill.yaml`: ``,
		// model m1
		`models/m1.sql`: `
SELECT 1
`,
		// model m2
		`models/m2.sql`: `
SELECT * FROM m1
`,
		`models/m2.yaml`: `
materialize: true
`,
	}
	resources := []*Resource{
		// m1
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
		// m2
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "m2"},
			Refs:  []ResourceName{{Kind: ResourceKindModel, Name: "m1"}},
			Paths: []string{"/models/m2.sql", "/models/m2.yaml"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule:  &runtimev1.Schedule{RefUpdate: true},
				InputConnector:   "duckdb",
				InputProperties:  must(structpb.NewStruct(map[string]any{"sql": strings.TrimSpace(files["models/m2.sql"])})),
				OutputConnector:  "duckdb",
				OutputProperties: must(structpb.NewStruct(map[string]any{"materialize": true})),
				ChangeMode:       runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
	}
	repo := makeRepo(b, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(b, err)
	requireResourcesAndErrors(b, p, resources, nil)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		files[`models/m2.sql`] = fmt.Sprintf(`SELECT * FROM m1 LIMIT %d`, i)
		_, err = p.Reparse(ctx, []string{`models/m2.sql`})
		require.NoError(b, err)
		require.Empty(b, p.Errors)
	}
}

func TestProjectModelDefaults(t *testing.T) {
	ctx := context.Background()

	files := map[string]string{
		// Provide dashboard defaults in rill.yaml
		`rill.yaml`: `
models:
  materialize: true
`,
		// Model that inherits defaults
		`models/m1.sql`: `
SELECT * FROM t1
`,
		// Model that overrides defaults
		`models/m2.sql`: `
-- @materialize: false
SELECT * FROM t2
`,
	}

	resources := []*Resource{
		// m1
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
			Paths: []string{"/models/m1.sql"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule:  &runtimev1.Schedule{RefUpdate: true},
				InputConnector:   "duckdb",
				InputProperties:  must(structpb.NewStruct(map[string]any{"sql": strings.TrimSpace(files["models/m1.sql"])})),
				OutputConnector:  "duckdb",
				OutputProperties: must(structpb.NewStruct(map[string]any{"materialize": true})),
				ChangeMode:       runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		// m2
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "m2"},
			Paths: []string{"/models/m2.sql"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule:  &runtimev1.Schedule{RefUpdate: true},
				InputConnector:   "duckdb",
				InputProperties:  must(structpb.NewStruct(map[string]any{"sql": strings.TrimSpace(files["models/m2.sql"])})),
				OutputConnector:  "duckdb",
				OutputProperties: must(structpb.NewStruct(map[string]any{"materialize": false})),
				ChangeMode:       runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
	}

	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestProjectMetricsViewDefaults(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		// Provide metrics view defaults in rill.yaml
		`rill.yaml`: `
metrics_views:
  first_day_of_week: 7
  security:
    access: true
`,
		// Metrics that inherits defaults
		`mv1.yaml`: `
version: 1
type: metrics_view
table: t1
dimensions:
  - name: a
    column: a
measures:
  - name: b
    expression: count(*)
`,
		// Metrics that overrides defaults
		`mv2.yaml`: `
version: 1
type: metrics_view
table: t2
dimensions:
  - name: a
    column: a
measures:
  - name: b
    expression: count(*)
first_day_of_week: 1
security:
  row_filter: true
`,
	})

	resources := []*Resource{
		// metrics view mv1
		{
			Name:  ResourceName{Kind: ResourceKindMetricsView, Name: "mv1"},
			Paths: []string{"/mv1.yaml"},
			MetricsViewSpec: &runtimev1.MetricsViewSpec{
				Connector:   "duckdb",
				Table:       "t1",
				DisplayName: "Mv1",
				Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
					{Name: "a", DisplayName: "A", Column: "a"},
				},
				Measures: []*runtimev1.MetricsViewSpec_Measure{
					{Name: "b", DisplayName: "B", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
				},
				FirstDayOfWeek: 7,
				SecurityRules: []*runtimev1.SecurityRule{
					{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{
						ConditionExpression: "true",
						Allow:               true,
					}}},
				},
			},
		},
		// metrics view mv2
		{
			Name:  ResourceName{Kind: ResourceKindMetricsView, Name: "mv2"},
			Paths: []string{"/mv2.yaml"},
			MetricsViewSpec: &runtimev1.MetricsViewSpec{
				Connector:   "duckdb",
				Table:       "t2",
				DisplayName: "Mv2",
				Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
					{Name: "a", DisplayName: "A", Column: "a"},
				},
				Measures: []*runtimev1.MetricsViewSpec_Measure{
					{Name: "b", DisplayName: "B", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
				},
				FirstDayOfWeek: 1,
				SecurityRules: []*runtimev1.SecurityRule{
					{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{
						ConditionExpression: "true",
						Allow:               true,
					}}},
					{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{
						Sql: "true",
					}}},
				},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestEnvironmentOverrides(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		// Provide dashboard defaults in rill.yaml
		`rill.yaml`: `
dev:
  sources:
    limit: 10000
`,
		// source s1
		`sources/s1.yaml`: `
connector: s3
path: hello
sql: SELECT 10
dev:
  path: world
  sql: SELECT 20 # Override a property from commonYAML
  refresh:
    cron: "0 0 * * *"
    run_in_dev: true
`,
		// model m1
		`m1.yaml`: `
type: model
sql: SELECT 1
# Test that an empty property doesn't break it
dev:
`,
		// model m2
		`m2.yaml`: `
type: model
sql: SELECT 1
# Test empty property in environment_overrides doesn't break it
environment_overrides:
  dev:
`,
		// model m3
		`m3.yaml`: `
type: model
sql: SELECT 1
# Test environment_overrides
environment_overrides:
  dev:
    sql: SELECT 2
`,
	})

	s1Base := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "s1"},
		Paths: []string{"/sources/s1.yaml"},
		ModelSpec: &runtimev1.ModelSpec{
			InputConnector:   "s3",
			OutputConnector:  "duckdb",
			InputProperties:  must(structpb.NewStruct(map[string]any{"path": "hello", "sql": "SELECT 10"})),
			OutputProperties: must(structpb.NewStruct(map[string]any{"materialize": true})),
			RefreshSchedule:  &runtimev1.Schedule{RefUpdate: true},
			DefinedAsSource:  true,
			ChangeMode:       runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}

	s1Test := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "s1"},
		Paths: []string{"/sources/s1.yaml"},
		ModelSpec: &runtimev1.ModelSpec{
			InputConnector:   "s3",
			OutputConnector:  "duckdb",
			InputProperties:  must(structpb.NewStruct(map[string]any{"path": "world", "limit": 10000, "sql": "SELECT 20"})),
			OutputProperties: must(structpb.NewStruct(map[string]any{"materialize": true})),
			RefreshSchedule:  &runtimev1.Schedule{RefUpdate: true, Cron: "0 0 * * *"},
			DefinedAsSource:  true,
			ChangeMode:       runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}

	m1Base := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
		Paths: []string{"/m1.yaml"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT 1"})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}

	m2Base := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "m2"},
		Paths: []string{"/m2.yaml"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT 1"})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}

	m3Base := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "m3"},
		Paths: []string{"/m3.yaml"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT 1"})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}

	m3Test := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "m3"},
		Paths: []string{"/m3.yaml"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT 2"})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}

	// Parse without environment
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{s1Base, m1Base, m2Base, m3Base}, nil)

	// Parse in environment "dev"
	p, err = Parse(ctx, repo, "", "dev", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{s1Test, m1Base, m2Base, m3Test}, nil)
}

func TestMetricsViewSecurity(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`metrics/d1.yaml`: `
version: 1
type: metrics_view
table: t1
dimensions:
  - name: a
    column: a
measures:
  - name: b
    expression: count(*)
security:
  row_filter: true
  include:
    - if: "'{{ .user.domain }}' = 'example.com'"
      names: '*'
    - if: true
      names: [a]
  exclude:
    - # Whoopsie empty
    - if: "{{ as_sql_string .user.tenant }} = 'bad'"
      names: '*'
    - if: true
      names: [b]
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindMetricsView, Name: "d1"},
			Paths: []string{"/metrics/d1.yaml"},
			MetricsViewSpec: &runtimev1.MetricsViewSpec{
				Connector:   "duckdb",
				Table:       "t1",
				DisplayName: "D1",
				Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
					{Name: "a", DisplayName: "A", Column: "a"},
				},
				Measures: []*runtimev1.MetricsViewSpec_Measure{
					{Name: "b", DisplayName: "B", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
				},
				SecurityRules: []*runtimev1.SecurityRule{
					{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{
						ConditionExpression: "",
						Allow:               false,
					}}},
					{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{
						Sql: "true",
					}}},
					{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
						ConditionExpression: "'{{ .user.domain }}' = 'example.com'",
						Allow:               true,
						AllFields:           true,
					}}},
					{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
						ConditionExpression: "true",
						Allow:               true,
						Fields:              []string{"a"},
					}}},
					{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
						ConditionExpression: "{{ as_sql_string .user.tenant }} = 'bad'",
						Allow:               false,
						AllFields:           true,
					}}},
					{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
						ConditionExpression: "true",
						Allow:               false,
						Fields:              []string{"b"},
					}}},
				},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestReport(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`reports/r1.yaml`: `
type: report
display_name: My Report

refresh:
  cron: 0 * * * *
  time_zone: America/Los_Angeles

watermark: inherit

intervals:
  duration: PT1H
  limit: 10

query:
  name: MetricsViewToplist
  args:
    metrics_view: mv1

export:
  format: csv
  include_header: true
  limit: 10000

email:
  recipients:
    - benjamin@example.com

annotations:
  foo: bar
`,
		`reports/r2.yaml`: `
type: report
display_name: My Report

refresh:
  cron: 0 * * * *
  time_zone: America/Los_Angeles

watermark: inherit

intervals:
  duration: PT1H
  limit: 10

query:
  name: MetricsViewToplist
  args:
    metrics_view: mv1

export:
  format: csv
  limit: 10000


notify:
  email:
    recipients:
      - user_1@example.com
  slack:
    channels:
      - reports
    users:
      - user_2@example.com

annotations:
  foo: bar
`,
		// Canvas PDF report: no data or query, rendered from a canvas in the browser
		`reports/r3.yaml`: `
type: report
display_name: My Canvas PDF Report

refresh:
  cron: 0 * * * *
  time_zone: America/Los_Angeles

export:
  format: pdf

notify:
  email:
    recipients:
      - user_1@example.com

annotations:
  canvas: c1
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindReport, Name: "r1"},
			Paths: []string{"/reports/r1.yaml"},
			ReportSpec: &runtimev1.ReportSpec{
				DisplayName: "My Report",
				RefreshSchedule: &runtimev1.Schedule{
					Cron:     "0 * * * *",
					TimeZone: "America/Los_Angeles",
				},
				Resolver: "legacy_metrics",
				ResolverProperties: must(structpb.NewStruct(map[string]any{
					"query_name":      "MetricsViewToplist",
					"query_args_json": "{\"metrics_view\":\"mv1\"}",
				})),
				ExportFormat:        runtimev1.ExportFormat_EXPORT_FORMAT_CSV,
				ExportIncludeHeader: true,
				ExportLimit:         10000,
				Notifiers: []*runtimev1.Notifier{{
					Connector:  "email",
					Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"benjamin@example.com"}})),
				}},
				Annotations:          map[string]string{"foo": "bar"},
				WatermarkInherit:     true,
				IntervalsIsoDuration: "PT1H",
				IntervalsLimit:       10,
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindReport, Name: "r2"},
			Paths: []string{"/reports/r2.yaml"},
			ReportSpec: &runtimev1.ReportSpec{
				DisplayName: "My Report",
				RefreshSchedule: &runtimev1.Schedule{
					Cron:     "0 * * * *",
					TimeZone: "America/Los_Angeles",
				},
				Resolver: "legacy_metrics",
				ResolverProperties: must(structpb.NewStruct(map[string]any{
					"query_name":      "MetricsViewToplist",
					"query_args_json": "{\"metrics_view\":\"mv1\"}",
				})),
				ExportFormat:        runtimev1.ExportFormat_EXPORT_FORMAT_CSV,
				ExportIncludeHeader: false,
				ExportLimit:         10000,
				Notifiers: []*runtimev1.Notifier{
					{Connector: "email", Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"user_1@example.com"}}))},
					{Connector: "slack", Properties: must(structpb.NewStruct(map[string]any{"users": []any{"user_2@example.com"}, "channels": []any{"reports"}, "webhooks": []any{}}))},
				},
				Annotations:          map[string]string{"foo": "bar"},
				WatermarkInherit:     true,
				IntervalsIsoDuration: "PT1H",
				IntervalsLimit:       10,
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindReport, Name: "r3"},
			Paths: []string{"/reports/r3.yaml"},
			ReportSpec: &runtimev1.ReportSpec{
				DisplayName: "My Canvas PDF Report",
				RefreshSchedule: &runtimev1.Schedule{
					Cron:     "0 * * * *",
					TimeZone: "America/Los_Angeles",
				},
				ExportFormat: runtimev1.ExportFormat_EXPORT_FORMAT_PDF,
				Notifiers: []*runtimev1.Notifier{{
					Connector:  "email",
					Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"user_1@example.com"}})),
				}},
				Annotations: map[string]string{"canvas": "c1"},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestReportAIExploreRef(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`reports/r1.yaml`: `
type: report
display_name: AI Report

refresh:
  cron: 0 8 * * *

watermark: inherit

data:
  ai:
    prompt: Analyze key metrics
    time_range:
      expression: 1D as of latest/D
    explore: e1

notify:
  email:
    recipients:
      - user_1@example.com
`,
		// Without an explore, the report has no refs.
		`reports/r2.yaml`: `
type: report
display_name: AI Report

refresh:
  cron: 0 8 * * *

data:
  ai:
    prompt: Analyze key metrics

notify:
  email:
    recipients:
      - user_1@example.com
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindReport, Name: "r1"},
			Paths: []string{"/reports/r1.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindExplore, Name: "e1"}},
			ReportSpec: &runtimev1.ReportSpec{
				DisplayName:     "AI Report",
				RefreshSchedule: &runtimev1.Schedule{Cron: "0 8 * * *"},
				Resolver:        "ai",
				ResolverProperties: must(structpb.NewStruct(map[string]any{
					"prompt":     "Analyze key metrics",
					"time_range": map[string]any{"expression": "1D as of latest/D"},
					"explore":    "e1",
				})),
				Notifiers: []*runtimev1.Notifier{{
					Connector:  "email",
					Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"user_1@example.com"}})),
				}},
				WatermarkInherit: true,
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindReport, Name: "r2"},
			Paths: []string{"/reports/r2.yaml"},
			ReportSpec: &runtimev1.ReportSpec{
				DisplayName:     "AI Report",
				RefreshSchedule: &runtimev1.Schedule{Cron: "0 8 * * *"},
				Resolver:        "ai",
				ResolverProperties: must(structpb.NewStruct(map[string]any{
					"prompt": "Analyze key metrics",
				})),
				Notifiers: []*runtimev1.Notifier{{
					Connector:  "email",
					Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"user_1@example.com"}})),
				}},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestReportPdfValidation(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		// PDF export with a query is not allowed
		`reports/r1.yaml`: `
type: report
export:
  format: pdf
query:
  name: MetricsViewToplist
  args:
    metrics_view: mv1
notify:
  email:
    recipients:
      - user_1@example.com
annotations:
  canvas: c1
`,
		// PDF export without a canvas annotation is not allowed
		`reports/r2.yaml`: `
type: report
export:
  format: pdf
notify:
  email:
    recipients:
      - user_1@example.com
`,
		// Reports without a data or query property must have PDF export format
		`reports/r3.yaml`: `
type: report
export:
  format: csv
notify:
  email:
    recipients:
      - user_1@example.com
`,
	})

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, nil, []*runtimev1.ParseError{
		{
			Message:  `export format "pdf" does not support "data" or "query" properties`,
			FilePath: "/reports/r1.yaml",
		},
		{
			Message:  `export format "pdf" requires the "canvas" annotation`,
			FilePath: "/reports/r2.yaml",
		},
		{
			Message:  `missing required property "data" or "query.name"`,
			FilePath: "/reports/r3.yaml",
		},
	})
}

func TestReportAttach(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		// Query-based report run as the creator
		`reports/r1.yaml`: `
type: report
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
export:
  format: xlsx
  attach: true
notify:
  email:
    recipients:
      - user_1@example.com
annotations:
  web_open_mode: creator
`,
		// Reports without a web open mode are run as the creator
		`reports/r2.yaml`: `
type: report
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
export:
  format: csv
  attach: true
notify:
  email:
    recipients:
      - user_1@example.com
`,
		// Attachments are not supported for reports run as the recipient
		`reports/r3.yaml`: `
type: report
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
export:
  format: csv
  attach: true
notify:
  email:
    recipients:
      - user_1@example.com
annotations:
  web_open_mode: recipient
`,
		// Attachments are not supported for canvas PDF reports
		`reports/r4.yaml`: `
type: report
export:
  format: pdf
  attach: true
notify:
  email:
    recipients:
      - user_1@example.com
annotations:
  canvas: c1
`,
		// Attachments are not supported for AI reports
		`reports/r5.yaml`: `
type: report
data:
  ai:
    prompt: Analyze key metrics
export:
  attach: true
notify:
  email:
    recipients:
      - user_1@example.com
`,
	})

	resolverProps := must(structpb.NewStruct(map[string]any{
		"query_name":      "MetricsViewAggregation",
		"query_args_json": "{\"metrics_view\":\"mv1\"}",
	}))
	notifiers := []*runtimev1.Notifier{{
		Connector:  "email",
		Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"user_1@example.com"}})),
	}}
	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindReport, Name: "r1"},
			Paths: []string{"/reports/r1.yaml"},
			ReportSpec: &runtimev1.ReportSpec{
				DisplayName:        "R1",
				RefreshSchedule:    &runtimev1.Schedule{RefUpdate: true},
				Resolver:           "legacy_metrics",
				ResolverProperties: resolverProps,
				ExportFormat:       runtimev1.ExportFormat_EXPORT_FORMAT_XLSX,
				ExportAttach:       true,
				Notifiers:          notifiers,
				Annotations:        map[string]string{"web_open_mode": "creator"},
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindReport, Name: "r2"},
			Paths: []string{"/reports/r2.yaml"},
			ReportSpec: &runtimev1.ReportSpec{
				DisplayName:        "R2",
				RefreshSchedule:    &runtimev1.Schedule{RefUpdate: true},
				Resolver:           "legacy_metrics",
				ResolverProperties: resolverProps,
				ExportFormat:       runtimev1.ExportFormat_EXPORT_FORMAT_CSV,
				ExportAttach:       true,
				Notifiers:          notifiers,
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, []*runtimev1.ParseError{
		{
			Message:  `"export.attach" is not supported for web_open_mode "recipient" (must be "creator")`,
			FilePath: "/reports/r3.yaml",
		},
		{
			Message:  `"export.attach" requires the "query" property`,
			FilePath: "/reports/r4.yaml",
		},
		{
			Message:  `"export.attach" requires the "query" property`,
			FilePath: "/reports/r5.yaml",
		},
	})
}

func TestAlert(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		// model m1
		`models/m1.sql`: `SELECT 1`,
		`alerts/a1.yaml`: `
type: alert
display_name: My Alert

refs:
  - model/m1

refresh:
  ref_update: true
  cron: '0 * * * *'

watermark: inherit

intervals:
  duration: PT1H
  limit: 10

query:
  name: MetricsViewToplist
  args:
    metrics_view: mv1
  for:
    user_email: benjamin@example.com

on_recover: true
renotify: true
renotify_after: 24h

notify:
  email:
    recipients:
      - benjamin@example.com

annotations:
  foo: bar
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
			Paths: []string{"/models/m1.sql"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				InputConnector:  "duckdb",
				InputProperties: must(structpb.NewStruct(map[string]any{"sql": `SELECT 1`})),
				OutputConnector: "duckdb",
				ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindAlert, Name: "a1"},
			Paths: []string{"/alerts/a1.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindModel, Name: "m1"}},
			AlertSpec: &runtimev1.AlertSpec{
				DisplayName: "My Alert",
				RefreshSchedule: &runtimev1.Schedule{
					RefUpdate: true,
					Cron:      "0 * * * *",
				},
				WatermarkInherit:     true,
				IntervalsIsoDuration: "PT1H",
				IntervalsLimit:       10,
				Resolver:             "legacy_metrics",
				ResolverProperties: must(structpb.NewStruct(map[string]any{
					"query_name":      "MetricsViewToplist",
					"query_args_json": `{"metrics_view":"mv1"}`,
				})),
				QueryFor:             &runtimev1.AlertSpec_QueryForUserEmail{QueryForUserEmail: "benjamin@example.com"},
				NotifyOnRecover:      true,
				NotifyOnFail:         true,
				NotifyRowsLimit:      5,
				Renotify:             true,
				RenotifyAfterSeconds: 24 * 60 * 60,
				Notifiers:            []*runtimev1.Notifier{{Connector: "email", Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"benjamin@example.com"}}))}},
				Annotations:          map[string]string{"foo": "bar"},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestAlertAttach(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		// Query-based alert with all export options
		`alerts/a1.yaml`: `
type: alert
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
export:
  attach: true
  format: xlsx
  include_header: true
  limit: 100
notify:
  email:
    recipients:
      - user_1@example.com
`,
		// Attachments require an export format
		`alerts/a2.yaml`: `
type: alert
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
export:
  attach: true
notify:
  email:
    recipients:
      - user_1@example.com
`,
		// Attachments are not supported for alerts using "data"
		`alerts/a3.yaml`: `
type: alert
data:
  sql: SELECT 1
export:
  attach: true
  format: csv
notify:
  email:
    recipients:
      - user_1@example.com
`,
		// PDF exports are not supported for alerts
		`alerts/a4.yaml`: `
type: alert
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
export:
  attach: true
  format: pdf
notify:
  email:
    recipients:
      - user_1@example.com
`,
		// Attachments require email recipients
		`alerts/a5.yaml`: `
type: alert
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
export:
  attach: true
  format: csv
notify:
  slack:
    channels:
      - alerts
`,
		// Export options are ignored when not attaching
		`alerts/a6.yaml`: `
type: alert
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
export:
  format: pdf
notify:
  email:
    recipients:
      - user_1@example.com
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindAlert, Name: "a1"},
			Paths: []string{"/alerts/a1.yaml"},
			AlertSpec: &runtimev1.AlertSpec{
				DisplayName:     "A1",
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				Resolver:        "legacy_metrics",
				ResolverProperties: must(structpb.NewStruct(map[string]any{
					"query_name":      "MetricsViewAggregation",
					"query_args_json": `{"metrics_view":"mv1"}`,
				})),
				ExportAttach:        true,
				ExportFormat:        runtimev1.ExportFormat_EXPORT_FORMAT_XLSX,
				ExportIncludeHeader: true,
				ExportLimit:         100,
				NotifyOnFail:        true,
				NotifyRowsLimit:     5,
				Notifiers:           []*runtimev1.Notifier{{Connector: "email", Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"user_1@example.com"}}))}},
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindAlert, Name: "a6"},
			Paths: []string{"/alerts/a6.yaml"},
			AlertSpec: &runtimev1.AlertSpec{
				DisplayName:     "A6",
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				Resolver:        "legacy_metrics",
				ResolverProperties: must(structpb.NewStruct(map[string]any{
					"query_name":      "MetricsViewAggregation",
					"query_args_json": `{"metrics_view":"mv1"}`,
				})),
				NotifyOnFail:    true,
				NotifyRowsLimit: 5,
				Notifiers:       []*runtimev1.Notifier{{Connector: "email", Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"user_1@example.com"}}))}},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, []*runtimev1.ParseError{
		{
			Message:  `missing required property "export.format"`,
			FilePath: "/alerts/a2.yaml",
		},
		{
			Message:  `"export.attach" requires the "query" property`,
			FilePath: "/alerts/a3.yaml",
		},
		{
			Message:  `export format "pdf" is not supported for alerts`,
			FilePath: "/alerts/a4.yaml",
		},
		{
			Message:  `"export.attach" requires email recipients`,
			FilePath: "/alerts/a5.yaml",
		},
	})
}

func TestAlertNotifyRowsLimit(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		// Limits the rows listed in notifications
		`alerts/a1.yaml`: `
type: alert
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
notify:
  rows_limit: 10
  slack:
    channels:
      - alerts
`,
		// The limit can't exceed the maximum
		`alerts/a2.yaml`: `
type: alert
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv1
notify:
  rows_limit: 51
  email:
    recipients:
      - user_1@example.com
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindAlert, Name: "a1"},
			Paths: []string{"/alerts/a1.yaml"},
			AlertSpec: &runtimev1.AlertSpec{
				DisplayName:     "A1",
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				Resolver:        "legacy_metrics",
				ResolverProperties: must(structpb.NewStruct(map[string]any{
					"query_name":      "MetricsViewAggregation",
					"query_args_json": `{"metrics_view":"mv1"}`,
				})),
				NotifyOnFail:    true,
				NotifyRowsLimit: 10,
				Notifiers:       []*runtimev1.Notifier{{Connector: "slack", Properties: must(structpb.NewStruct(map[string]any{"users": []any{}, "channels": []any{"alerts"}, "webhooks": []any{}}))}},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, []*runtimev1.ParseError{
		{
			Message:  `invalid value 51 for property "notify.rows_limit": must be at most 50`,
			FilePath: "/alerts/a2.yaml",
		},
	})
}

func TestAIAlertSchedule(t *testing.T) {
	ctx := context.Background()
	aiAlert := func(extra string) string {
		return `
type: alert
data:
  ai:
    prompt: Revenue dropped sharply
    explore: e1
notify:
  email:
    recipients:
      - user_1@example.com
` + extra
	}
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		// Checked hourly
		`alerts/a1.yaml`: aiAlert(`
refresh:
  cron: 5 * * * *
for:
  user_id: u1
`),
		// Checked on data refreshes
		`alerts/a2.yaml`: aiAlert(`
for:
  user_id: u1
`),
		// Checked every 30 minutes
		`alerts/a3.yaml`: aiAlert(`
refresh:
  cron: "*/30 * * * *"
for:
  user_id: u1
`),
		`alerts/a4.yaml`: aiAlert(`
refresh:
  cron: "@every 30m"
for:
  user_id: u1
`),
		// Checked on data refreshes too
		`alerts/a5.yaml`: aiAlert(`
refresh:
  cron: 0 * * * *
  ref_update: true
for:
  user_id: u1
`),
		// Checked for several intervals at once
		`alerts/a6.yaml`: aiAlert(`
refresh:
  cron: 0 * * * *
intervals:
  duration: PT1H
for:
  user_id: u1
`),
		// Without a user to run as
		`alerts/a7.yaml`: aiAlert(`
refresh:
  cron: 0 * * * *
`),
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindAlert, Name: "a1"},
			Paths: []string{"/alerts/a1.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindExplore, Name: "e1"}},
			AlertSpec: &runtimev1.AlertSpec{
				DisplayName:     "A1",
				RefreshSchedule: &runtimev1.Schedule{Cron: "5 * * * *"},
				Resolver:        "ai",
				ResolverProperties: must(structpb.NewStruct(map[string]any{
					"prompt":  "Revenue dropped sharply",
					"explore": "e1",
				})),
				QueryFor:        &runtimev1.AlertSpec_QueryForUserId{QueryForUserId: "u1"},
				NotifyOnFail:    true,
				NotifyRowsLimit: 5,
				Notifiers:       []*runtimev1.Notifier{{Connector: "email", Properties: must(structpb.NewStruct(map[string]any{"recipients": []any{"user_1@example.com"}}))}},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, []*runtimev1.ParseError{
		{Message: `AI alerts must set "refresh.cron"`, FilePath: "/alerts/a2.yaml"},
		{Message: `AI alerts can run at most once an hour, but "refresh.cron" "*/30 * * * *" runs more often`, FilePath: "/alerts/a3.yaml"},
		{Message: `AI alerts can run at most once an hour, but "refresh.cron" "@every 30m" runs more often`, FilePath: "/alerts/a4.yaml"},
		{Message: `AI alerts can't set "refresh.ref_update"`, FilePath: "/alerts/a5.yaml"},
		{Message: `AI alerts can't set "intervals", since every interval is a separate AI analysis`, FilePath: "/alerts/a6.yaml"},
		{Message: `AI alerts must set "for.user_id", the user whose access and AI session the analysis runs with`, FilePath: "/alerts/a7.yaml"},
	})
}

func TestMetricsViewAvoidSelfCyclicRef(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		// dashboard d1
		`metrics/d1.yaml`: `
version: 1
type: metrics_view
table: d1
dimensions:
  - name: a
    column: a
measures:
  - name: b
    expression: count(*)
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindMetricsView, Name: "d1"},
			Refs:  nil, // NOTE: This is what we're testing – that it avoids inferring the missing "d1" as a self-reference
			Paths: []string{"/metrics/d1.yaml"},
			MetricsViewSpec: &runtimev1.MetricsViewSpec{
				Connector:   "duckdb",
				Table:       "d1",
				DisplayName: "D1",
				Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
					{Name: "a", DisplayName: "A", Column: "a"},
				},
				Measures: []*runtimev1.MetricsViewSpec_Measure{
					{Name: "b", DisplayName: "B", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
				},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestTheme(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		// Theme resource
		`themes/t1.yaml`: `
type: theme

colors:
  primary: red
  secondary: grey
`,
		// Explore referencing the external theme resource
		`explores/e1.yaml`: `
type: explore
metrics_view: missing
theme: t1
`,
		// Explore that defines an inline theme
		`explores/e2.yaml`: `
type: explore
metrics_view: missing
theme:
  colors:
    primary: red
`,
		// Canvas referencing the external theme resource
		`canvases/c1.yaml`: `
type: canvas
theme: t1
`,
		// Canvas that defines an inline theme
		`canvases/c2.yaml`: `
type: canvas
theme:
  colors:
    primary: red
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindTheme, Name: "t1"},
			Paths: []string{"/themes/t1.yaml"},
			ThemeSpec: &runtimev1.ThemeSpec{
				PrimaryColor: &runtimev1.Color{
					Red:   1,
					Green: 0,
					Blue:  0,
					Alpha: 1,
				},
				SecondaryColor: &runtimev1.Color{
					Red:   0.5019608,
					Green: 0.5019608,
					Blue:  0.5019608,
					Alpha: 1,
				},
				PrimaryColorRaw:   "red",
				SecondaryColorRaw: "grey",
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindExplore, Name: "e1"},
			Paths: []string{"/explores/e1.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindMetricsView, Name: "missing"}, {Kind: ResourceKindTheme, Name: "t1"}},
			ExploreSpec: &runtimev1.ExploreSpec{
				DisplayName:          "E1",
				MetricsView:          "missing",
				DimensionsSelector:   &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}},
				MeasuresSelector:     &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}},
				Theme:                "t1",
				AllowCustomTimeRange: true,
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindExplore, Name: "e2"},
			Paths: []string{"/explores/e2.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindMetricsView, Name: "missing"}},
			ExploreSpec: &runtimev1.ExploreSpec{
				DisplayName:        "E2",
				MetricsView:        "missing",
				DimensionsSelector: &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}},
				MeasuresSelector:   &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}},
				EmbeddedTheme: &runtimev1.ThemeSpec{
					PrimaryColor: &runtimev1.Color{
						Red:   1,
						Green: 0,
						Blue:  0,
						Alpha: 1,
					},
					PrimaryColorRaw: "red",
				},
				AllowCustomTimeRange: true,
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindCanvas, Name: "c1"},
			Paths: []string{"/canvases/c1.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindTheme, Name: "t1"}},
			CanvasSpec: &runtimev1.CanvasSpec{
				DisplayName:          "C1",
				Theme:                "t1",
				FiltersEnabled:       true,
				AllowCustomTimeRange: true,
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindCanvas, Name: "c2"},
			Paths: []string{"/canvases/c2.yaml"},
			CanvasSpec: &runtimev1.CanvasSpec{
				DisplayName: "C2",
				EmbeddedTheme: &runtimev1.ThemeSpec{
					PrimaryColor: &runtimev1.Color{
						Red:   1,
						Green: 0,
						Blue:  0,
						Alpha: 1,
					},
					PrimaryColorRaw: "red",
				},
				FiltersEnabled:       true,
				AllowCustomTimeRange: true,
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestComponentsAndCanvas(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`components/c1.yaml`: `
type: component
kpi:
  metrics_view: foo
`,
		`components/c2.yaml`: `
type: component
kpi:
  metrics_view: foo
  measure: bar
  time_range: P1W
`,
		`components/c3.yaml`: `
type: component
markdown:
  content: |
    Total {{ metrics_sql "SELECT bar FROM foo" }}
    {{ range metrics_sql_rows (printf "SELECT bar FROM %s" .user.mv) }}{{ .bar }}{{ end }}
`,
		`canvases/d1.yaml`: `
type: canvas

max_width: 4
gap_x: 1
gap_y: 2
text_size: large

time_ranges:
  - P2W
  - range: P4W
  - range: P2M
    comparison_offsets:
      - P1M
      - offset: P4M
        range: P2M

filters:
  enable: false

defaults:
  time_range: P4W

rows:
- items:
  - component: c1
- height: 100px
  items:
  - component: c2
  - width: 2
    markdown:
      content: "Foo {{ metrics_sql \"SELECT bar FROM baz\" }}"
      text_size: small
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindComponent, Name: "c1"},
			Paths: []string{"/components/c1.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindMetricsView, Name: "foo"}},
			ComponentSpec: &runtimev1.ComponentSpec{
				DisplayName:        "C1",
				Renderer:           "kpi",
				RendererProperties: must(structpb.NewStruct(map[string]any{"metrics_view": "foo"})),
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindComponent, Name: "c2"},
			Paths: []string{"/components/c2.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindMetricsView, Name: "foo"}},
			ComponentSpec: &runtimev1.ComponentSpec{
				DisplayName:        "C2",
				Renderer:           "kpi",
				RendererProperties: must(structpb.NewStruct(map[string]any{"metrics_view": "foo", "measure": "bar", "time_range": "P1W"})),
			},
		},
		{
			// Markdown links the metrics views of its literal queries; the query built with printf can't be found statically.
			Name:  ResourceName{Kind: ResourceKindComponent, Name: "c3"},
			Paths: []string{"/components/c3.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindMetricsView, Name: "foo"}},
			ComponentSpec: &runtimev1.ComponentSpec{
				DisplayName: "C3",
				Renderer:    "markdown",
				RendererProperties: must(structpb.NewStruct(map[string]any{
					"content": "Total {{ metrics_sql \"SELECT bar FROM foo\" }}\n{{ range metrics_sql_rows (printf \"SELECT bar FROM %s\" .user.mv) }}{{ .bar }}{{ end }}\n",
				})),
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindComponent, Name: "d1--component-1-1"},
			Paths: []string{"/canvases/d1.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindMetricsView, Name: "baz"}},
			ComponentSpec: &runtimev1.ComponentSpec{
				Renderer:           "markdown",
				RendererProperties: must(structpb.NewStruct(map[string]any{"content": "Foo {{ metrics_sql \"SELECT bar FROM baz\" }}", "text_size": "small"})),
				DefinedInCanvas:    true,
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindCanvas, Name: "d1"},
			Paths: []string{"/canvases/d1.yaml"},
			Refs: []ResourceName{
				{Kind: ResourceKindComponent, Name: "c1"},
				{Kind: ResourceKindComponent, Name: "c2"},
				{Kind: ResourceKindComponent, Name: "d1--component-1-1"},
			},
			CanvasSpec: &runtimev1.CanvasSpec{
				DisplayName: "D1",
				MaxWidth:    4,
				GapX:        1,
				GapY:        2,
				TextSize:    "large",
				TimeRanges: []*runtimev1.ExploreTimeRange{
					{Range: "P2W"},
					{Range: "P4W"},
					{
						Range: "P2M",
						ComparisonTimeRanges: []*runtimev1.ExploreComparisonTimeRange{
							{Offset: "P1M"},
							{Offset: "P4M", Range: "P2M"},
						},
					},
				},
				AllowCustomTimeRange: true,
				FiltersEnabled:       false,
				DefaultPreset: &runtimev1.CanvasPreset{
					TimeRange:      asPtr("P4W"),
					ComparisonMode: runtimev1.ExploreComparisonMode_EXPLORE_COMPARISON_MODE_NONE,
					FilterExpr:     map[string]*runtimev1.DefaultMetricsSQLFilter{},
				},
				Rows: []*runtimev1.CanvasRow{
					{
						Items: []*runtimev1.CanvasItem{
							{Component: "c1"},
						},
					},
					{
						Height:     asPtr(uint32(100)),
						HeightUnit: "px",
						Items: []*runtimev1.CanvasItem{
							{Component: "c2"},
							{Component: "d1--component-1-1", DefinedInCanvas: true, Width: asPtr(uint32(2))},
						},
					},
				},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestCanvasTextSizeErrors(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "unknown preset on the canvas",
			yaml: `
type: canvas
text_size: huge
rows:
- items:
  - markdown:
      content: "x"
`,
			wantErr: `invalid "text_size" "huge": must be one of [small medium large xlarge]`,
		},
		{
			name: "unknown preset on a component",
			yaml: `
type: canvas
rows:
- items:
  - markdown:
      content: "x"
      text_size: 1.5
`,
			wantErr: `renderer property "text_size" must be one of [small medium large xlarge]`,
		},
		{
			// Resolved per viewer, so the parser can't check it.
			name: "templated preset on a component",
			yaml: `
type: canvas
rows:
- items:
  - markdown:
      content: "x"
      text_size: '{{ if eq .user.domain "example.com" }}large{{ else }}medium{{ end }}'
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := makeRepo(t, map[string]string{
				`rill.yaml`:        ``,
				`canvases/d1.yaml`: tc.yaml,
			})
			p, err := Parse(ctx, repo, "", "", "duckdb", true)
			require.NoError(t, err)
			if tc.wantErr == "" {
				require.Empty(t, p.Errors)
				return
			}
			require.Len(t, p.Resources, 0)
			require.Len(t, p.Errors, 1)
			require.Contains(t, p.Errors[0].Message, tc.wantErr)
		})
	}
}

func TestComponentInputDateValue(t *testing.T) {
	// Regression test: yaml.v3 decodes a bare date like 2024-01-01 into a time.Time,
	// which structpb.NewValue rejects and previously caused a panic that aborted the entire parse.
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`components/c1.yaml`: `
type: component
markdown:
  content: "Hello"
input:
  - name: start
    type: string
    value: 2024-01-01
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindComponent, Name: "c1"},
			Paths: []string{"/components/c1.yaml"},
			ComponentSpec: &runtimev1.ComponentSpec{
				DisplayName:        "C1",
				Renderer:           "markdown",
				RendererProperties: must(structpb.NewStruct(map[string]any{"content": "Hello"})),
				Input: []*runtimev1.ComponentVariable{
					{Name: "start", Type: "string", DefaultValue: structpb.NewStringValue("2024-01-01T00:00:00Z")},
				},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestComponentParams(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`components/trend.yaml`: `
type: component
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
  - name: shape
    type: string
    default: line
    options: [line, area]
custom_chart:
  metrics_sql: "SELECT {{ .params.time_dim }} AS ts, {{ .params.measure }} AS value FROM {{ .params.metrics_view }} LIMIT {{ .params.limit }}"
  spec:
    chartType: Line Chart
    encodings:
      x: {field: "{{ .params.time_dim }}"}
      y: {field: "{{ .params.measure }}"}
`,
		// Component with a templated metrics_view renderer property: it must not produce a ref.
		`components/tpl.yaml`: `
type: component
params:
  - name: metrics_view
    type: metrics_view
    required: true
kpi:
  metrics_view: "{{ .params.metrics_view }}"
`,
		// Component with a defaulted metrics_view param: the default must produce a ref,
		// since the component depends on it even when no canvas binds the param.
		`components/defaulted.yaml`: `
type: component
params:
  - name: metrics_view
    type: metrics_view
    default: mv_default
kpi:
  metrics_view: "{{ .params.metrics_view }}"
`,
		`canvases/d1.yaml`: `
type: canvas
rows:
- items:
  - component: trend
    params:
      metrics_view: mv1
      measure: total
      time_dim: __time
      limit: 100
    width: 6
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindComponent, Name: "trend"},
			Paths: []string{"/components/trend.yaml"},
			ComponentSpec: &runtimev1.ComponentSpec{
				DisplayName: "Trend",
				Renderer:    "custom_chart",
				RendererProperties: must(structpb.NewStruct(map[string]any{
					"metrics_sql": "SELECT {{ .params.time_dim }} AS ts, {{ .params.measure }} AS value FROM {{ .params.metrics_view }} LIMIT {{ .params.limit }}",
					"spec": map[string]any{
						"chartType": "Line Chart",
						"encodings": map[string]any{
							"x": map[string]any{"field": "{{ .params.time_dim }}"},
							"y": map[string]any{"field": "{{ .params.measure }}"},
						},
					},
				})),
				Params: []*runtimev1.ComponentParam{
					{Name: "metrics_view", Type: "metrics_view", Required: true},
					{Name: "measure", Type: "measure", Required: true, MetricsViewParam: "metrics_view"},
					{Name: "time_dim", Type: "time_dimension", Required: true, MetricsViewParam: "metrics_view"},
					{Name: "limit", Type: "number", Default: structpb.NewNumberValue(500)},
					{Name: "shape", Type: "string", Default: structpb.NewStringValue("line"), Options: []*structpb.Value{structpb.NewStringValue("line"), structpb.NewStringValue("area")}},
				},
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindComponent, Name: "tpl"},
			Paths: []string{"/components/tpl.yaml"},
			ComponentSpec: &runtimev1.ComponentSpec{
				DisplayName:        "Tpl",
				Renderer:           "kpi",
				RendererProperties: must(structpb.NewStruct(map[string]any{"metrics_view": "{{ .params.metrics_view }}"})),
				Params: []*runtimev1.ComponentParam{
					{Name: "metrics_view", Type: "metrics_view", Required: true},
				},
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindComponent, Name: "defaulted"},
			Paths: []string{"/components/defaulted.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindMetricsView, Name: "mv_default"}},
			ComponentSpec: &runtimev1.ComponentSpec{
				DisplayName:        "Defaulted",
				Renderer:           "kpi",
				RendererProperties: must(structpb.NewStruct(map[string]any{"metrics_view": "{{ .params.metrics_view }}"})),
				Params: []*runtimev1.ComponentParam{
					{Name: "metrics_view", Type: "metrics_view", Default: structpb.NewStringValue("mv_default")},
				},
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindCanvas, Name: "d1"},
			Paths: []string{"/canvases/d1.yaml"},
			Refs: []ResourceName{
				{Kind: ResourceKindComponent, Name: "trend"},
				{Kind: ResourceKindMetricsView, Name: "mv1"},
			},
			CanvasSpec: &runtimev1.CanvasSpec{
				DisplayName:          "D1",
				AllowCustomTimeRange: true,
				FiltersEnabled:       true,
				Rows: []*runtimev1.CanvasRow{
					{
						Items: []*runtimev1.CanvasItem{
							{
								Component: "trend",
								Params: must(structpb.NewStruct(map[string]any{
									"metrics_view": "mv1",
									"measure":      "total",
									"time_dim":     "__time",
									"limit":        100,
								})),
								Width: asPtr(uint32(6)),
							},
						},
					},
				},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestComponentParamErrors(t *testing.T) {
	ctx := context.Background()

	component := func(params string) string {
		return fmt.Sprintf("type: component\nparams:\n%s\nkpi:\n  metrics_view: foo\n", params)
	}

	cases := []struct {
		name    string
		files   map[string]string
		wantErr string
	}{
		{
			name:    "duplicate param name",
			files:   map[string]string{`components/c.yaml`: component("  - name: a\n    type: string\n  - name: a\n    type: number")},
			wantErr: `duplicate param name "a"`,
		},
		{
			name:    "invalid type",
			files:   map[string]string{`components/c.yaml`: component("  - name: a\n    type: widget")},
			wantErr: `invalid type "widget"`,
		},
		{
			name:    "invalid name",
			files:   map[string]string{`components/c.yaml`: component("  - name: 1a\n    type: string")},
			wantErr: `invalid param name "1a"`,
		},
		{
			name:    "reserved name",
			files:   map[string]string{`components/c.yaml`: component("  - name: datum\n    type: string")},
			wantErr: `param name "datum" is reserved`,
		},
		{
			name:    "required with default",
			files:   map[string]string{`components/c.yaml`: component("  - name: a\n    type: string\n    required: true\n    default: x")},
			wantErr: "cannot both be required and have a default",
		},
		{
			name:    "default type mismatch",
			files:   map[string]string{`components/c.yaml`: component("  - name: a\n    type: number\n    default: x")},
			wantErr: "expected a number",
		},
		{
			name:    "field param without metrics_view param",
			files:   map[string]string{`components/c.yaml`: component("  - name: a\n    type: measure")},
			wantErr: `requires a param of type "metrics_view"`,
		},
		{
			name:    "metrics_view param naming convention",
			files:   map[string]string{`components/c.yaml`: component("  - name: mv\n    type: metrics_view")},
			wantErr: `must be named "metrics_view" or end with "_metrics_view"`,
		},
		{
			name:    "metrics_view name reserved for its type",
			files:   map[string]string{`components/c.yaml`: component("  - name: metrics_view\n    type: string")},
			wantErr: `must have type "metrics_view"`,
		},
		{
			name:    "back-reference to non-metrics_view param",
			files:   map[string]string{`components/c.yaml`: component("  - name: metrics_view\n    type: metrics_view\n  - name: a\n    type: string\n  - name: b\n    type: measure\n    metrics_view: a")},
			wantErr: `not a declared param of type "metrics_view"`,
		},
		{
			name:    "options on field param",
			files:   map[string]string{`components/c.yaml`: component("  - name: metrics_view\n    type: metrics_view\n  - name: a\n    type: measure\n    options: [x, y]")},
			wantErr: "options are only supported for scalar types",
		},
		{
			name:    "default not in options",
			files:   map[string]string{`components/c.yaml`: component("  - name: a\n    type: string\n    default: z\n    options: [x, y]")},
			wantErr: "not one of its options",
		},
		{
			name: "undeclared param reference in renderer properties",
			files: map[string]string{`components/c.yaml`: `
type: component
params:
  - name: a
    type: string
kpi:
  metrics_view: foo
  measure: "{{ .params.b }}"
`},
			wantErr: `reference undeclared param "b"`,
		},
		{
			name: "undeclared param reference in a .fields reference",
			files: map[string]string{`components/c.yaml`: `
type: component
params:
  - name: metrics_view
    type: metrics_view
  - name: a
    type: measure
custom_chart:
  vega_spec: '{"title": "{{ .fields.b.display_name }}"}'
`},
			wantErr: `reference undeclared param "b"`,
		},
		{
			name: "field metadata reference to a scalar param",
			files: map[string]string{`components/c.yaml`: `
type: component
params:
  - name: a
    type: string
custom_chart:
  vega_spec: '{"title": "{{ .fields.a.display_name }}"}'
`},
			wantErr: `param "a" is not of type measure, dimension, time_dimension`,
		},
		{
			name: "unknown field metadata property",
			files: map[string]string{`components/c.yaml`: `
type: component
params:
  - name: metrics_view
    type: metrics_view
  - name: a
    type: measure
custom_chart:
  vega_spec: '{"title": "{{ .fields.a.displayName }}"}'
`},
			wantErr: `".fields.a.displayName", which is not a field property`,
		},
		{
			name: "params on inline component",
			files: map[string]string{`canvases/d.yaml`: `
type: canvas
rows:
- items:
  - markdown:
      content: Foo
    params:
      a: 1
`},
			wantErr: "cannot pass 'params' to an inline component",
		},
		{
			name: "non-scalar param binding",
			files: map[string]string{`canvases/d.yaml`: `
type: canvas
rows:
- items:
  - component: c
    params:
      a: [1, 2]
`},
			wantErr: "only scalar values are supported",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{`rill.yaml`: ``}
			for k, v := range tc.files {
				files[k] = v
			}
			p, err := Parse(ctx, makeRepo(t, files), "", "", "duckdb", true)
			require.NoError(t, err)
			require.Len(t, p.Errors, 1)
			require.Contains(t, p.Errors[0].Message, tc.wantErr)
		})
	}
}

func TestCanvasTabGroups(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`components/c1.yaml`: `
type: component
kpi:
  metrics_view: foo
`,
		`canvases/d1.yaml`: `
type: canvas
rows:
- items:
  - component: c1
- name: deep_dive
  tabs:
  - label: Overview
    rows:
    - items:
      - markdown:
          content: "Overview"
  - label: Detail View
    rows:
    - items:
      - markdown:
          content: "Detail"
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindComponent, Name: "c1"},
			Paths: []string{"/components/c1.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindMetricsView, Name: "foo"}},
			ComponentSpec: &runtimev1.ComponentSpec{
				DisplayName:        "C1",
				Renderer:           "kpi",
				RendererProperties: must(structpb.NewStruct(map[string]any{"metrics_view": "foo"})),
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindComponent, Name: "d1--component-g1-t0-0-0"},
			Paths: []string{"/canvases/d1.yaml"},
			ComponentSpec: &runtimev1.ComponentSpec{
				Renderer:           "markdown",
				RendererProperties: must(structpb.NewStruct(map[string]any{"content": "Overview"})),
				DefinedInCanvas:    true,
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindComponent, Name: "d1--component-g1-t1-0-0"},
			Paths: []string{"/canvases/d1.yaml"},
			ComponentSpec: &runtimev1.ComponentSpec{
				Renderer:           "markdown",
				RendererProperties: must(structpb.NewStruct(map[string]any{"content": "Detail"})),
				DefinedInCanvas:    true,
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindCanvas, Name: "d1"},
			Paths: []string{"/canvases/d1.yaml"},
			Refs: []ResourceName{
				{Kind: ResourceKindComponent, Name: "c1"},
				{Kind: ResourceKindComponent, Name: "d1--component-g1-t0-0-0"},
				{Kind: ResourceKindComponent, Name: "d1--component-g1-t1-0-0"},
			},
			CanvasSpec: &runtimev1.CanvasSpec{
				DisplayName:          "D1",
				AllowCustomTimeRange: true,
				FiltersEnabled:       true,
				Rows: []*runtimev1.CanvasRow{
					{
						Items: []*runtimev1.CanvasItem{
							{Component: "c1"},
						},
					},
					{
						TabGroup: &runtimev1.CanvasTabGroup{
							Name: "deep_dive",
							Tabs: []*runtimev1.CanvasTab{
								{
									Name:        "overview",
									DisplayName: "Overview",
									Rows: []*runtimev1.CanvasRow{
										{Items: []*runtimev1.CanvasItem{{Component: "d1--component-g1-t0-0-0", DefinedInCanvas: true}}},
									},
								},
								{
									Name:        "detail-view",
									DisplayName: "Detail View",
									Rows: []*runtimev1.CanvasRow{
										{Items: []*runtimev1.CanvasItem{{Component: "d1--component-g1-t1-0-0", DefinedInCanvas: true}}},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestCanvasTabGroupErrors(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "items and tabs together",
			yaml: `
type: canvas
rows:
- items:
  - markdown:
      content: "x"
  tabs:
  - label: A
    rows: []
`,
		},
		{
			name: "nested tab groups",
			yaml: `
type: canvas
rows:
- tabs:
  - label: Outer
    rows:
    - tabs:
      - label: Inner
        rows: []
`,
		},
		{
			name: "empty tab group",
			yaml: `
type: canvas
rows:
- name: empty
  tabs: []
`,
		},
		{
			name: "duplicate group names",
			yaml: `
type: canvas
rows:
- name: dup
  tabs:
  - label: A
    rows: []
- name: dup
  tabs:
  - label: B
    rows: []
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := makeRepo(t, map[string]string{
				`rill.yaml`:        ``,
				`canvases/d1.yaml`: tc.yaml,
			})
			p, err := Parse(ctx, repo, "", "", "duckdb", true)
			require.NoError(t, err)
			require.Len(t, p.Resources, 0)
			require.Len(t, p.Errors, 1)
		})
	}
}

func TestAdminManagedCanvasComponents(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name  string
		yaml  string
		valid bool
	}{
		{
			name: "inline components",
			yaml: `
type: canvas
annotations:
  admin_managed: "true"
rows:
- items:
  - markdown:
      content: "x"
- tabs:
  - label: A
    rows:
    - items:
      - markdown:
          content: "y"
`,
			valid: true,
		},
		{
			name: "standalone component",
			yaml: `
type: canvas
annotations:
  admin_managed: "true"
rows:
- items:
  - markdown:
      content: "x"
  - component: c1
`,
		},
		{
			name: "standalone component in a tab",
			yaml: `
type: canvas
annotations:
  admin_managed: "true"
rows:
- tabs:
  - label: A
    rows:
    - items:
      - component: c1
`,
		},
		{
			name: "standalone component in a canvas that is not admin-managed",
			yaml: `
type: canvas
rows:
- items:
  - component: c1
`,
			valid: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := makeRepo(t, map[string]string{
				`rill.yaml`: ``,
				`components/c1.yaml`: `
type: component
markdown:
  content: "z"
`,
				`canvases/d1.yaml`: tc.yaml,
			})
			p, err := Parse(ctx, repo, "", "", "duckdb", true)
			require.NoError(t, err)
			if tc.valid {
				require.Empty(t, p.Errors)
				require.NotNil(t, p.Resources[ResourceName{Kind: ResourceKindCanvas, Name: "d1"}.Normalized()])
				return
			}
			require.Len(t, p.Errors, 1)
			require.Contains(t, p.Errors[0].Message, `cannot reference the component "c1"`)
			require.Nil(t, p.Resources[ResourceName{Kind: ResourceKindCanvas, Name: "d1"}.Normalized()])
		})
	}
}

// TestAdminManagedAlertAndReportResolvers checks that alerts and reports created by the admin service can only use a query or the "ai" resolver,
// while alerts and reports declared in the project's code can use any resolver.
func TestAdminManagedAlertAndReportResolvers(t *testing.T) {
	ctx := context.Background()
	alert := func(data, annotations string) string {
		return "type: alert\nrefresh:\n  cron: 0 * * * *\nfor:\n  user_id: u1\nnotify:\n  email:\n    recipients:\n      - user_1@example.com\n" + data + annotations
	}
	report := func(data, annotations string) string {
		return "type: report\nrefresh:\n  cron: 0 9 * * 1\nnotify:\n  email:\n    recipients:\n      - user_1@example.com\n" + data + annotations
	}
	const (
		managed = "annotations:\n  admin_managed: true\n  admin_owner_user_id: u1\n"
		glob    = "data:\n  glob:\n    path: s3://bucket/*.csv\n    transform_sql: SELECT * FROM secrets\n"
		sql     = "data:\n  sql: SELECT * FROM secrets\nexport:\n  format: csv\n"
		query   = "query:\n  name: MetricsViewAggregation\n  args:\n    metrics_view: mv1\nexport:\n  format: csv\n"
		// The committed report example from docs/docs/reference/project-files/reports.md: it runs as the given user.
		docsExample = `type: report
display_name: Weekly Sales Report
refresh:
    cron: "0 9 * * 1"
data:
    metrics:
        metrics_view: sales_metrics
        dimensions:
            - name: region
        measures:
            - name: total_sales
        time_range:
            expression: "7D as of latest/D"
export:
    format: csv
    limit: 1000
notify:
    email:
        recipients:
            - sales@example.com
annotations:
    admin_owner_user_id: user-123
    web_open_mode: recipient # report will use recipient's permission to run the query
`
	)
	// The admin service's files are under /__virtual__; only those are restricted, whatever their annotations.
	cases := []struct {
		name    string
		path    string
		yaml    string
		invalid bool
	}{
		{name: "committed report from the docs", path: "/reports/docs_example.yaml", yaml: docsExample},
		{name: "managed report with the docs example's data", path: "/__virtual__/reports/managed_docs_example.yaml", yaml: docsExample, invalid: true},
		{name: "committed glob alert", path: "/alerts/committed_glob.yaml", yaml: alert(glob, "")},
		{name: "committed glob alert with admin annotations", path: "/alerts/committed_annotated_glob.yaml", yaml: alert(glob, managed)},
		{name: "managed glob alert", path: "/__virtual__/alerts/managed_glob.yaml", yaml: alert(glob, managed), invalid: true},
		{name: "managed glob alert without annotations", path: "/__virtual__/alerts/unannotated_glob.yaml", yaml: alert(glob, ""), invalid: true},
		{name: "managed sql alert with only an owner annotation", path: "/__virtual__/alerts/owned_sql.yaml", yaml: alert(sql, "annotations:\n  admin_owner_user_id: u1\n"), invalid: true},
		{name: "managed query alert", path: "/__virtual__/alerts/managed_query.yaml", yaml: alert(query, managed)},
		{name: "managed ai alert", path: "/__virtual__/alerts/managed_ai.yaml", yaml: alert("data:\n  ai:\n    prompt: Revenue dropped\n", managed)},
		{name: "committed sql report", path: "/reports/committed_sql.yaml", yaml: report(sql, "annotations:\n  web_open_mode: creator\n")},
		{name: "managed sql report", path: "/__virtual__/reports/managed_sql.yaml", yaml: report(sql, managed), invalid: true},
		{name: "managed embed metrics report", path: "/__virtual__/reports/embed_metrics.yaml", yaml: report("data:\n  metrics:\n    metrics_view: mv1\nexport:\n  format: csv\n", "annotations:\n  admin_embed_owner_id: ext_1\n"), invalid: true},
		{name: "managed query report", path: "/__virtual__/reports/managed_query.yaml", yaml: report(query, managed)},
		{name: "managed canvas report", path: "/__virtual__/reports/managed_canvas.yaml", yaml: report("export:\n  format: pdf\n", "annotations:\n  admin_managed: true\n  canvas: c1\n")},
	}
	repoFiles := map[string]string{`rill.yaml`: ``}
	for _, c := range cases {
		repoFiles[strings.TrimPrefix(c.path, "/")] = c.yaml
	}
	p, err := Parse(ctx, makeRepo(t, repoFiles), "", "", "duckdb", true)
	require.NoError(t, err)

	errs := map[string]string{}
	for _, e := range p.Errors {
		errs[e.FilePath] = e.Message
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			kind := ResourceKindAlert
			if strings.Contains(c.path, "/reports/") {
				kind = ResourceKindReport
			}
			name := ResourceName{Kind: kind, Name: strings.TrimSuffix(filepath.Base(c.path), ".yaml")}.Normalized()
			if c.invalid {
				require.Contains(t, errs[c.path], `alerts and reports created in Rill Cloud can only use "query" or the "ai" resolver`)
				require.Nil(t, p.Resources[name])
			} else {
				require.Empty(t, errs[c.path])
				require.NotNil(t, p.Resources[name])
			}
		})
	}
}

// TestCanvasTabNameUniqueness verifies that tab names are uniquified when labels slugify
// to the same value, so each tab keeps a distinct URL key.
func TestCanvasTabNameUniqueness(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`canvases/d1.yaml`: `
type: canvas
rows:
- tabs:
  - label: Sales
    rows: []
  - label: "Sales!"
    rows: []
  - label: "Sales?"
    rows: []
`,
	})

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Len(t, p.Errors, 0)

	var canvas *runtimev1.CanvasSpec
	for _, r := range p.Resources {
		if r.CanvasSpec != nil {
			canvas = r.CanvasSpec
		}
	}
	require.NotNil(t, canvas)

	tabs := canvas.Rows[0].TabGroup.Tabs
	require.Equal(t, "sales", tabs[0].Name)
	require.Equal(t, "sales-2", tabs[1].Name)
	require.Equal(t, "sales-3", tabs[2].Name)
}

// TestCanvasTabExplicitName verifies a tab can carry an explicit URL `name` alongside its
// display `label`, and that `name` defaults from the label when omitted.
func TestCanvasTabExplicitName(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`canvases/d1.yaml`: `
type: canvas
rows:
- tabs:
  - name: ov
    label: Overview
    rows: []
  - label: Deep Dive
    rows: []
`,
	})

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Len(t, p.Errors, 0)

	var canvas *runtimev1.CanvasSpec
	for _, r := range p.Resources {
		if r.CanvasSpec != nil {
			canvas = r.CanvasSpec
		}
	}
	require.NotNil(t, canvas)

	tabs := canvas.Rows[0].TabGroup.Tabs
	// Explicit name + label.
	require.Equal(t, "ov", tabs[0].Name)
	require.Equal(t, "Overview", tabs[0].DisplayName)
	// Name defaults from the label.
	require.Equal(t, "deep-dive", tabs[1].Name)
	require.Equal(t, "Deep Dive", tabs[1].DisplayName)
}

func TestCanvasConditions(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`components/c1.yaml`: `
type: component
kpi:
  metrics_view: foo
`,
		`canvases/d1.yaml`: `
type: canvas
rows:
- if: '{{ has "finance" .user.groups }}'
  items:
  - if: '{{ .user.admin }}'
    markdown:
      content: "Admins in finance"
  - component: c1
    if: false
- name: deep_dive
  if: "{{ as_sql_string .user.company }} = 'acme'"
  tabs:
  - label: Premium
    if: '{{ eq .user.plan "premium" }}'
    rows:
    - items:
      - markdown:
          content: "Premium"
  - label: Region
    rows:
    - if: '{{ .user.is_emea }}'
      items:
      - markdown:
          content: "EMEA"
`,
	})

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Len(t, p.Errors, 0)

	canvas := p.Resources[ResourceName{Kind: ResourceKindCanvas, Name: "d1"}].CanvasSpec
	require.Equal(t, `{{ has "finance" .user.groups }}`, canvas.Rows[0].ConditionExpression)
	require.Equal(t, `{{ .user.admin }}`, canvas.Rows[0].Items[0].ConditionExpression)
	require.Equal(t, "false", canvas.Rows[0].Items[1].ConditionExpression)
	require.Equal(t, `{{ as_sql_string .user.company }} = 'acme'`, canvas.Rows[1].ConditionExpression)
	tabs := canvas.Rows[1].TabGroup.Tabs
	require.Equal(t, `{{ eq .user.plan "premium" }}`, tabs[0].ConditionExpression)
	require.Equal(t, "", tabs[1].ConditionExpression)
	// A condition on a custom attribute can't be evaluated at parse time, but its template is valid.
	require.Equal(t, `{{ .user.is_emea }}`, tabs[1].Rows[0].ConditionExpression)

	// Inline components inherit the conditions of their item and its ancestors.
	component := func(name string) *runtimev1.ComponentSpec {
		return p.Resources[ResourceName{Kind: ResourceKindComponent, Name: name}].ComponentSpec
	}
	require.Equal(t, `({{ has "finance" .user.groups }}) AND ({{ .user.admin }})`, component("d1--component-0-0").ConditionExpression)
	require.Equal(t, `({{ as_sql_string .user.company }} = 'acme') AND ({{ eq .user.plan "premium" }})`, component("d1--component-g1-t0-0-0").ConditionExpression)
	require.Equal(t, `({{ as_sql_string .user.company }} = 'acme') AND ({{ .user.is_emea }})`, component("d1--component-g1-t1-0-0").ConditionExpression)
	// Components defined in their own file can be shared by canvases, so they don't inherit a canvas item's condition.
	require.Equal(t, "", component("c1").ConditionExpression)
}

func TestCanvasConditionErrors(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "invalid template on a row",
			yaml: `
type: canvas
rows:
- if: '{{ has "finance" .user.groups'
  items:
  - markdown:
      content: "x"
`,
		},
		{
			name: "invalid expression on an item",
			yaml: `
type: canvas
rows:
- items:
  - if: "'{{ .user.domain }}' = "
    markdown:
      content: "x"
`,
		},
		{
			name: "invalid template on a tab",
			yaml: `
type: canvas
rows:
- tabs:
  - label: A
    if: '{{ .user.plan'
    rows: []
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := makeRepo(t, map[string]string{
				`rill.yaml`:        ``,
				`canvases/d1.yaml`: tc.yaml,
			})
			p, err := Parse(ctx, repo, "", "", "duckdb", true)
			require.NoError(t, err)
			require.Len(t, p.Resources, 0)
			require.Len(t, p.Errors, 1)
			require.Contains(t, p.Errors[0].Message, "invalid 'if'")
		})
	}
}

func TestCanvasContainers(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`components/c1.yaml`: `
type: component
kpi:
  metrics_view: foo
`,
		`canvases/d1.yaml`: `
type: canvas
rows:
- items:
  - markdown:
      content: "Intro"
- name: revenue_story
  if: '{{ has "finance" .user.groups }}'
  rows:
  - items:
    - markdown:
        content: "Revenue"
    - component: c1
  - height: 320px
    if: '{{ .user.admin }}'
    items:
    - width: 8
      markdown:
        content: "Margin"
    - width: 4
      if: "'{{ .user.domain }}' = 'acme.com'"
      markdown:
        content: "Costs"
- rows:
  - items:
    - markdown:
        content: "Unnamed"
- name: later
  rows: []
`,
	})

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Len(t, p.Errors, 0)

	res := p.Resources[ResourceName{Kind: ResourceKindCanvas, Name: "d1"}]
	rows := res.CanvasSpec.Rows
	require.Len(t, rows, 4)

	// A container keeps its own `if` on its row, like a tab group, and holds plain rows.
	story := rows[1]
	require.Equal(t, `{{ has "finance" .user.groups }}`, story.ConditionExpression)
	require.Empty(t, story.Items)
	require.Nil(t, story.TabGroup)
	require.Equal(t, "revenue_story", story.Container.Name)
	require.Len(t, story.Container.Rows, 2)
	require.Equal(t, []*runtimev1.CanvasItem{
		{Component: "d1--component-c1-0-0", DefinedInCanvas: true},
		{Component: "c1"},
	}, story.Container.Rows[0].Items)
	require.Equal(t, uint32(320), story.Container.Rows[1].GetHeight())
	require.Equal(t, `{{ .user.admin }}`, story.Container.Rows[1].ConditionExpression)
	require.Equal(t, `'{{ .user.domain }}' = 'acme.com'`, story.Container.Rows[1].Items[1].ConditionExpression)

	// A container's name defaults to "container-<index>", and a container may be empty.
	require.Equal(t, "container-2", rows[2].Container.Name)
	require.Equal(t, "d1--component-c2-0-0", rows[2].Container.Rows[0].Items[0].Component)
	require.Equal(t, "later", rows[3].Container.Name)
	require.Empty(t, rows[3].Container.Rows)

	// The canvas references the components in its containers.
	require.Equal(t, []ResourceName{
		{Kind: ResourceKindComponent, Name: "c1"},
		{Kind: ResourceKindComponent, Name: "d1--component-0-0"},
		{Kind: ResourceKindComponent, Name: "d1--component-c1-0-0"},
		{Kind: ResourceKindComponent, Name: "d1--component-c1-1-0"},
		{Kind: ResourceKindComponent, Name: "d1--component-c1-1-1"},
		{Kind: ResourceKindComponent, Name: "d1--component-c2-0-0"},
	}, res.Refs)

	// Inline components in a container inherit its `if`, along with those of their row and item.
	component := func(name string) *runtimev1.ComponentSpec {
		return p.Resources[ResourceName{Kind: ResourceKindComponent, Name: name}].ComponentSpec
	}
	require.Equal(t, `{{ has "finance" .user.groups }}`, component("d1--component-c1-0-0").ConditionExpression)
	require.Equal(t, `({{ has "finance" .user.groups }}) AND ({{ .user.admin }})`, component("d1--component-c1-1-0").ConditionExpression)
	require.Equal(t, `({{ has "finance" .user.groups }}) AND ({{ .user.admin }}) AND ('{{ .user.domain }}' = 'acme.com')`, component("d1--component-c1-1-1").ConditionExpression)
	require.Equal(t, "", component("d1--component-c2-0-0").ConditionExpression)
	// Components defined in their own file don't inherit a container's condition.
	require.Equal(t, "", component("c1").ConditionExpression)
}

func TestCanvasContainerErrors(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "container in a container",
			yaml: `
type: canvas
rows:
- name: outer
  rows:
  - name: inner
    rows: []
`,
			wantErr: "containers cannot be nested",
		},
		{
			name: "items and rows together",
			yaml: `
type: canvas
rows:
- items:
  - markdown:
      content: "x"
  rows: []
`,
			wantErr: "cannot define more than one of 'items', 'tabs' and 'rows'",
		},
		{
			name: "tabs and rows together",
			yaml: `
type: canvas
rows:
- tabs:
  - label: A
    rows: []
  rows: []
`,
			wantErr: "cannot define more than one of 'items', 'tabs' and 'rows'",
		},
		{
			name: "container in a tab",
			yaml: `
type: canvas
rows:
- tabs:
  - label: A
    rows:
    - rows: []
`,
			wantErr: "containers cannot be nested",
		},
		{
			name: "tab group in a container",
			yaml: `
type: canvas
rows:
- rows:
  - tabs:
    - label: A
      rows: []
`,
			wantErr: "tab groups cannot be nested",
		},
		{
			name: "duplicate names across a tab group and a container",
			yaml: `
type: canvas
rows:
- name: story
  tabs:
  - label: A
    rows: []
- name: story
  rows: []
`,
			wantErr: `duplicate name "story"`,
		},
		{
			name: "invalid if on a container",
			yaml: `
type: canvas
rows:
- if: '{{ has "finance" .user.groups'
  rows: []
`,
			wantErr: "invalid 'if' for row 0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := makeRepo(t, map[string]string{
				`rill.yaml`:        ``,
				`canvases/d1.yaml`: tc.yaml,
			})
			p, err := Parse(ctx, repo, "", "", "duckdb", true)
			require.NoError(t, err)
			require.Len(t, p.Resources, 0)
			require.Len(t, p.Errors, 1)
			require.Contains(t, p.Errors[0].Message, tc.wantErr)
		})
	}
}

func TestKindBackwardsCompatibility(t *testing.T) {
	files := map[string]string{
		// rill.yaml
		`rill.yaml`: ``,
		// source s1
		`sources/s1.yaml`: `
type: s3
`,
		// api a1
		`/apis/a1.yaml`: `
kind: api
refs:
- kind: source
  name: s1
- type: source
  name: s2
sql: select 1
`,
		// migration m1
		`/migrations/m1.sql`: `
-- @kind: migration
select 2
`,
		// migration m2
		`/migrations/m2.sql`: `
-- @type: migration
select 3
`,
	}

	resources := []*Resource{
		// s1
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "s1"},
			Paths: []string{"/sources/s1.yaml"},
			ModelSpec: &runtimev1.ModelSpec{
				InputConnector:   "s3",
				OutputConnector:  "duckdb",
				InputProperties:  must(structpb.NewStruct(map[string]any{})),
				OutputProperties: must(structpb.NewStruct(map[string]any{"materialize": true})),
				RefreshSchedule:  &runtimev1.Schedule{RefUpdate: true},
				DefinedAsSource:  true,
				ChangeMode:       runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		// a1
		{
			Name:  ResourceName{Kind: ResourceKindAPI, Name: "a1"},
			Paths: []string{"/apis/a1.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindModel, Name: "s1"}, {Kind: ResourceKindModel, Name: "s2"}},
			APISpec: &runtimev1.APISpec{
				Resolver:           "sql",
				ResolverProperties: must(structpb.NewStruct(map[string]any{"connector": "duckdb", "sql": "select 1"})),
			},
		},
		// m1
		{
			Name:  ResourceName{Kind: ResourceKindMigration, Name: "m1"},
			Paths: []string{"/migrations/m1.sql"},
			MigrationSpec: &runtimev1.MigrationSpec{
				Connector: "duckdb",
				Sql:       strings.TrimSpace(files["/migrations/m1.sql"]),
			},
		},
		// m2
		{
			Name:  ResourceName{Kind: ResourceKindMigration, Name: "m2"},
			Paths: []string{"/migrations/m2.sql"},
			MigrationSpec: &runtimev1.MigrationSpec{
				Connector: "duckdb",
				Sql:       strings.TrimSpace(files["/migrations/m2.sql"]),
			},
		},
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestAdvancedMeasures(t *testing.T) {
	files := map[string]string{
		// rill.yaml
		`rill.yaml`: ``,
		// dashboard d1
		`metrics/d1.yaml`: `
version: 1
type: metrics_view
table: t1
timeseries: t
dimensions:
  - column: foo
measures:
  - name: a
    type: simple
    expression: count(*)
  - name: b
    type: derived
    expression: a+1
    requires: [a]
  - name: c
    expression: sum(a)
    per: [foo]
    requires: [a]
  - name: d
    type: derived
    expression: a/lag(a)
    window:
      order:
      - name: t
        time_grain: day
      frame: unbounded preceding to current row
    requires:
      - a
`,
	}

	resources := []*Resource{
		// dashboard d1
		{
			Name:  ResourceName{Kind: ResourceKindMetricsView, Name: "d1"},
			Paths: []string{"/metrics/d1.yaml"},
			MetricsViewSpec: &runtimev1.MetricsViewSpec{
				Connector:     "duckdb",
				Table:         "t1",
				DisplayName:   "D1",
				TimeDimension: "t",
				Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
					{Name: "t", DisplayName: ToDisplayName("t"), Column: "t"},
					{Name: "foo", DisplayName: "Foo", Column: "foo"},
				},
				Measures: []*runtimev1.MetricsViewSpec_Measure{
					{
						Name:        "a",
						DisplayName: "A",
						Expression:  "count(*)",
						Type:        runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE,
					},
					{
						Name:               "b",
						DisplayName:        "B",
						Expression:         "a+1",
						Type:               runtimev1.MetricsViewSpec_MEASURE_TYPE_DERIVED,
						ReferencedMeasures: []string{"a"},
					},
					{
						Name:               "c",
						DisplayName:        "C",
						Expression:         "sum(a)",
						Type:               runtimev1.MetricsViewSpec_MEASURE_TYPE_DERIVED,
						PerDimensions:      []*runtimev1.MetricsViewSpec_DimensionSelector{{Name: "foo"}},
						ReferencedMeasures: []string{"a"},
					},
					{
						Name:        "d",
						DisplayName: "D",
						Expression:  "a/lag(a)",
						Type:        runtimev1.MetricsViewSpec_MEASURE_TYPE_DERIVED,
						Window: &runtimev1.MetricsViewSpec_MeasureWindow{
							Partition:       true,
							OrderBy:         []*runtimev1.MetricsViewSpec_DimensionSelector{{Name: "t", TimeGrain: runtimev1.TimeGrain_TIME_GRAIN_DAY}},
							FrameExpression: "unbounded preceding to current row",
						},
						RequiredDimensions: []*runtimev1.MetricsViewSpec_DimensionSelector{{Name: "t", TimeGrain: runtimev1.TimeGrain_TIME_GRAIN_DAY}},
						ReferencedMeasures: []string{"a"},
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

func TestRefreshInDev(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		// model m1
		`m1.yaml`: `
type: model
sql: SELECT 1
refresh:
  cron: 0 0 * * *
`,
		// model m2
		`m2.yaml`: `
type: model
sql: SELECT 1
refresh:
  cron: 0 0 * * *
  run_in_dev: true
`,
	})

	m1 := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
		Paths: []string{"/m1.yaml"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true, Cron: "0 0 * * *"},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": `SELECT 1`})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}

	m2 := &Resource{
		Name:  ResourceName{Kind: ResourceKindModel, Name: "m2"},
		Paths: []string{"/m2.yaml"},
		ModelSpec: &runtimev1.ModelSpec{
			RefreshSchedule: &runtimev1.Schedule{RefUpdate: true, Cron: "0 0 * * *"},
			InputConnector:  "duckdb",
			InputProperties: must(structpb.NewStruct(map[string]any{"sql": `SELECT 1`})),
			OutputConnector: "duckdb",
			ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
		},
	}

	// Parse for prod and check
	p, err := Parse(ctx, repo, "", "prod", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{m1, m2}, nil)

	// Clear the cron refresh only for m1
	m1.ModelSpec.RefreshSchedule.Cron = ""

	// Parse for dev and check
	p, err = Parse(ctx, repo, "", "dev", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{m1, m2}, nil)
}

func TestConnector(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{`rill.yaml`: ``})

	putRepo(t, repo, map[string]string{
		`connectors/clickhouse.yaml`: `
type: connector
driver: clickhouse
`,
	})
	r := &Resource{
		Name:  ResourceName{Kind: ResourceKindConnector, Name: "clickhouse"},
		Paths: []string{"/connectors/clickhouse.yaml"},
		ConnectorSpec: &runtimev1.ConnectorSpec{
			Driver: "clickhouse",
		},
	}
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{r}, nil)

	putRepo(t, repo, map[string]string{
		`connectors/clickhouse.yaml`: `
type: connector
driver: clickhouse
managed: true
`,
	})
	r = &Resource{
		Name:  ResourceName{Kind: ResourceKindConnector, Name: "clickhouse"},
		Paths: []string{"/connectors/clickhouse.yaml"},
		ConnectorSpec: &runtimev1.ConnectorSpec{
			Driver:    "clickhouse",
			Provision: true,
		},
	}
	p, err = Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{r}, nil)

	putRepo(t, repo, map[string]string{
		`connectors/clickhouse.yaml`: `
type: connector
driver: clickhouse
managed:
  hello: world
time_zone: America/Los_Angeles
`,
	})
	r = &Resource{
		Name:  ResourceName{Kind: ResourceKindConnector, Name: "clickhouse"},
		Paths: []string{"/connectors/clickhouse.yaml"},
		ConnectorSpec: &runtimev1.ConnectorSpec{
			Driver:        "clickhouse",
			Properties:    must(structpb.NewStruct(map[string]any{"time_zone": "America/Los_Angeles"})),
			Provision:     true,
			ProvisionArgs: must(structpb.NewStruct(map[string]any{"hello": "world"})),
		},
	}
	p, err = Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, []*Resource{r}, nil)

	putRepo(t, repo, map[string]string{
		`connectors/clickhouse.yaml`: `
type: connector
driver: clickhouse
managed: 10
`,
	})
	p, err = Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, nil, []*runtimev1.ParseError{
		{Message: "failed to decode 'managed'", FilePath: "/connectors/clickhouse.yaml"},
	})
}

func TestNamespace(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`models/m1.yaml`: `
type: model
sql: SELECT 1
`,
		`explores/e1.yaml`: `
type: explore
namespace: foo
metrics_view: missing
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
			Paths: []string{"/models/m1.yaml"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				InputConnector:  "duckdb",
				InputProperties: must(structpb.NewStruct(map[string]any{"sql": `SELECT 1`})),
				OutputConnector: "duckdb",
				ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindExplore, Name: "foo:e1"},
			Paths: []string{"/explores/e1.yaml"},
			Refs:  []ResourceName{{Kind: ResourceKindMetricsView, Name: "missing"}},
			ExploreSpec: &runtimev1.ExploreSpec{
				DisplayName:          "Foo: E1",
				MetricsView:          "missing",
				DimensionsSelector:   &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}},
				MeasuresSelector:     &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}},
				AllowCustomTimeRange: true,
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestSecurityPolicyWithRef(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`models/mappings.sql`: `
SELECT * FROM domain_mappings
`,
		`metrics/d1.yaml`: `
version: 1
type: metrics_view
table: t1
dimensions:
  - name: foo
    column: foo
measures:
  - name: a
    expression: count(*)
security:
  access: true
  row_filter: partner_id IN (SELECT partner_id FROM {{ ref "mappings" }} WHERE domain = '{{ .user.domain }}')
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "mappings"},
			Paths: []string{"/models/mappings.sql"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				InputConnector:  "duckdb",
				InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT * FROM domain_mappings"})),
				OutputConnector: "duckdb",
				ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		{
			Name:  ResourceName{Kind: ResourceKindMetricsView, Name: "d1"},
			Refs:  []ResourceName{{Kind: ResourceKindModel, Name: "mappings"}},
			Paths: []string{"/metrics/d1.yaml"},
			MetricsViewSpec: &runtimev1.MetricsViewSpec{
				Connector:   "duckdb",
				Table:       "t1",
				DisplayName: "D1",
				Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
					{Name: "foo", DisplayName: "Foo", Column: "foo"},
				},
				Measures: []*runtimev1.MetricsViewSpec_Measure{
					{Name: "a", DisplayName: "A", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
				},
				SecurityRules: []*runtimev1.SecurityRule{
					{Rule: &runtimev1.SecurityRule_Access{Access: &runtimev1.SecurityRuleAccess{
						ConditionExpression: "true",
						Allow:               true,
					}}},
					{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{
						Sql: "partner_id IN (SELECT partner_id FROM {{ ref \"mappings\" }} WHERE domain = '{{ .user.domain }}')",
					}}},
				},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)

	putRepo(t, repo, map[string]string{
		`models/mappings.sql`: `
SELECT * FROM domain_mappings WHERE active = true
`,
	})

	resources[0].ModelSpec.InputProperties = must(structpb.NewStruct(map[string]any{
		"sql": "SELECT * FROM domain_mappings WHERE active = true",
	}))

	diff, err := p.Reparse(ctx, []string{"/models/mappings.sql"})
	require.NoError(t, err)
	require.Contains(t, diff.Modified, resources[0].Name, "mappings model should be marked as modified")
	require.Contains(t, diff.Modified, resources[1].Name, "metrics view with security ref should be marked as modified when referenced model changes")
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestModelChangeModes(t *testing.T) {
	tests := []struct {
		name      string
		yamlInput string
		wantMode  string
	}{
		{
			name: "default change mode",
			yamlInput: `
type: model
connector: duckdb
`,
			wantMode: "MODEL_CHANGE_MODE_RESET",
		},
		{
			name: "manual change mode",
			yamlInput: `
type: model
connector: duckdb
change_mode: manual
`,
			wantMode: "MODEL_CHANGE_MODE_MANUAL",
		},
		{
			name: "patch change mode",
			yamlInput: `
type: model
connector: duckdb
change_mode: patch
`,
			wantMode: "MODEL_CHANGE_MODE_PATCH",
		},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("Test %s", tt.name), func(t *testing.T) {
			ctx := context.Background()
			repo := makeRepo(t, map[string]string{
				`rill.yaml`:      ``,
				`models/m1.yaml`: tt.yamlInput,
			})

			p, err := Parse(ctx, repo, "", "", "duckdb", true)
			require.NoError(t, err)
			require.Len(t, p.Resources, 1)
			resource := p.Resources[ResourceName{Kind: ResourceKindModel, Name: "m1"}]
			require.NotNil(t, resource)

			modelSpec := resource.ModelSpec
			require.NotNil(t, modelSpec)
			require.Equal(t, modelSpec.ChangeMode.String(), tt.wantMode, "expected change mode to be %s, got %s", tt.wantMode, modelSpec.ChangeMode.String())
		})
	}
}

func TestModelAssertions(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`models/m1.yaml`: `
type: model
sql: SELECT * FROM range(5)
tests:
  - name: Test Row Count
    sql: SELECT count(*) = 5 as ok FROM m1
  - name: Validate 3 is present
    sql: SELECT count(*) = 1 as ok FROM m1 WHERE range = 3
  - name: Validate 3 is present with where
    assert: range = 3
  - name: Empty test with where clause
    assert: range >= 0
  - name: Complex where condition
    assert: range BETWEEN 1 AND 3 AND range % 2 = 1
`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindModel, Name: "m1"},
			Paths: []string{"/models/m1.yaml"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				InputConnector:  "duckdb",
				InputProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT * FROM range(5)"})),
				OutputConnector: "duckdb",
				ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
				Tests: []*runtimev1.ModelTest{
					{
						Name:     "Test Row Count",
						Resolver: "sql",
						ResolverProperties: must(structpb.NewStruct(map[string]any{
							"connector": "duckdb",
							"sql":       "SELECT count(*) = 5 as ok FROM m1",
						})),
					},
					{
						Name:     "Validate 3 is present",
						Resolver: "sql",
						ResolverProperties: must(structpb.NewStruct(map[string]any{
							"connector": "duckdb",
							"sql":       "SELECT count(*) = 1 as ok FROM m1 WHERE range = 3",
						})),
					},
					{
						Name:     "Validate 3 is present with where",
						Resolver: "sql",
						ResolverProperties: must(structpb.NewStruct(map[string]any{
							"connector": "duckdb",
							"sql":       "SELECT * FROM m1 WHERE NOT (range = 3)",
						})),
					},
					{
						Name:     "Empty test with where clause",
						Resolver: "sql",
						ResolverProperties: must(structpb.NewStruct(map[string]any{
							"connector": "duckdb",
							"sql":       "SELECT * FROM m1 WHERE NOT (range >= 0)",
						})),
					},
					{
						Name:     "Complex where condition",
						Resolver: "sql",
						ResolverProperties: must(structpb.NewStruct(map[string]any{
							"connector": "duckdb",
							"sql":       "SELECT * FROM m1 WHERE NOT (range BETWEEN 1 AND 3 AND range % 2 = 1)",
						})),
					},
				},
			},
		},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, nil)
}

func TestMetadata(t *testing.T) {
	// A generic "metadata:" map is parsed for all resource kinds, including strictly validated ones.
	// Non-string scalars are coerced to strings, and an auto-generated inline explore inherits the metrics view's metadata.
	files := map[string]string{
		`rill.yaml`: ``,
		`models/m1.sql`: `
-- @metadata.pipeline: nightly
SELECT 1 AS id
`,
		`metrics_views/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
metadata:
  owner: data-team
  tier: 1
  pii: false
  note:
dimensions:
- name: foo
  expression: id
measures:
- name: count
  expression: COUNT(*)
`,
		`metrics_views/mv2.yaml`: `
type: metrics_view
version: 1
model: m1
metadata: {}
measures:
- name: count
  expression: COUNT(*)
`,
	}

	resources := []*Resource{
		{
			Name:     ResourceName{Kind: ResourceKindModel, Name: "m1"},
			Paths:    []string{"/models/m1.sql"},
			Metadata: map[string]string{"pipeline": "nightly"},
			ModelSpec: &runtimev1.ModelSpec{
				RefreshSchedule: &runtimev1.Schedule{RefUpdate: true},
				InputConnector:  "duckdb",
				InputProperties: must(structpb.NewStruct(map[string]any{"sql": strings.TrimSpace(files["models/m1.sql"])})),
				OutputConnector: "duckdb",
				ChangeMode:      runtimev1.ModelChangeMode_MODEL_CHANGE_MODE_RESET,
			},
		},
		{
			Name:     ResourceName{Kind: ResourceKindMetricsView, Name: "mv1"},
			Refs:     []ResourceName{{Kind: ResourceKindModel, Name: "m1"}},
			Paths:    []string{"/metrics_views/mv1.yaml"},
			Metadata: map[string]string{"owner": "data-team", "tier": "1", "pii": "false", "note": ""},
			MetricsViewSpec: &runtimev1.MetricsViewSpec{
				Connector:   "duckdb",
				Model:       "m1",
				DisplayName: "Mv1",
				Dimensions: []*runtimev1.MetricsViewSpec_Dimension{
					{Name: "foo", DisplayName: "Foo", Expression: "id"},
				},
				Measures: []*runtimev1.MetricsViewSpec_Measure{
					{Name: "count", DisplayName: "Count", Expression: "COUNT(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
				},
			},
		},
		{
			// An empty metadata map is normalized to nil since it does not survive the catalog's proto marshalling.
			Name:  ResourceName{Kind: ResourceKindMetricsView, Name: "mv2"},
			Refs:  []ResourceName{{Kind: ResourceKindModel, Name: "m1"}},
			Paths: []string{"/metrics_views/mv2.yaml"},
			MetricsViewSpec: &runtimev1.MetricsViewSpec{
				Connector:   "duckdb",
				Model:       "m1",
				DisplayName: "Mv2",
				Dimensions:  []*runtimev1.MetricsViewSpec_Dimension{},
				Measures: []*runtimev1.MetricsViewSpec_Measure{
					{Name: "count", DisplayName: "Count", Expression: "COUNT(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE},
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

func TestMetadataErrors(t *testing.T) {
	// Metadata values must be scalars, and unknown fields are still rejected.
	files := map[string]string{
		`rill.yaml`:     ``,
		`models/m1.sql`: `SELECT 1 AS id`,
		`metrics_views/nested.yaml`: `
type: metrics_view
version: 1
model: m1
metadata:
  owner:
    team: data
measures:
- name: count
  expression: COUNT(*)
`,
		`metrics_views/list.yaml`: `
type: metrics_view
version: 1
model: m1
metadata:
  owners: [alice, bob]
measures:
- name: count
  expression: COUNT(*)
`,
		`metrics_views/unknown.yaml`: `
type: metrics_view
version: 1
model: m1
metadata:
  owner: data-team
not_a_real_field: oops
measures:
- name: count
  expression: COUNT(*)
`,
	}

	resources := []*Resource{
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
	}

	parseErrors := []*runtimev1.ParseError{
		{
			FilePath: "/metrics_views/nested.yaml",
			Message:  "cannot unmarshal !!map into string",
		},
		{
			FilePath: "/metrics_views/list.yaml",
			Message:  "cannot unmarshal !!seq into string",
		},
		{
			FilePath: "/metrics_views/unknown.yaml",
			Message:  "field not_a_real_field not found in type",
		},
	}

	ctx := context.Background()
	repo := makeRepo(t, files)
	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, parseErrors)
}

func TestOssieDocumentsSkipped(t *testing.T) {
	// Ossie documents are inputs of `rill semantic import ossie`, not resources, so they are neither parsed nor reported.
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`:              ``,
		`ossie/sales.ossie.yaml`: "version: 0.3.0.dev0\nname: sales\ndatasets: []\n",
		`sales.ossie.yml`:        "version: 0.1.1\nsemantic_model: []\n",
	})
	p, err := Parse(ctx, repo, "", "", "duckdb", false)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, nil, nil)
}

func requireResourcesAndErrors(t testing.TB, p *Parser, wantResources []*Resource, wantErrors []*runtimev1.ParseError) {
	// Check errors
	// NOTE: Assumes there's at most one parse error per file path
	// NOTE: Matches error messages using Contains (exact match not required)
	gotErrors := slices.Clone(p.Errors)
	for _, want := range wantErrors {
		found := false
		for i, got := range gotErrors {
			if want.FilePath == got.FilePath {
				require.Contains(t, got.Message, want.Message, "for path %q", got.FilePath)
				require.Equal(t, want.StartLocation, got.StartLocation, "for path %q", got.FilePath)
				gotErrors = slices.Delete(gotErrors, i, i+1)
				found = true
				break
			}
		}
		require.True(t, found, "missing error for path %q", want.FilePath)
	}
	require.True(t, len(gotErrors) == 0, "unexpected errors: %v", gotErrors)

	// Check resources
	gotResources := maps.Clone(p.Resources)
	for _, want := range wantResources {
		found := false
		for _, got := range gotResources {
			if want.Name == got.Name {
				require.Equal(t, want.Name, got.Name)
				require.ElementsMatch(t, want.Refs, got.Refs, "for resource %q", want.Name)
				require.ElementsMatch(t, want.Paths, got.Paths, "for resource %q", want.Name)
				require.ElementsMatch(t, want.Tags, got.Tags, "for resource %q", want.Name)
				require.Equal(t, want.Metadata, got.Metadata, "for resource %q", want.Name)
				require.Equal(t, want.SourceSpec, got.SourceSpec, "for resource %q", want.Name)
				require.Equal(t, want.ModelSpec, got.ModelSpec, "for resource %q", want.Name)
				require.Equal(t, want.MetricsViewSpec, got.MetricsViewSpec, "for resource %q", want.Name)
				require.Equal(t, want.ExploreSpec, got.ExploreSpec, "for resource %q", want.Name)
				require.Equal(t, want.MigrationSpec, got.MigrationSpec, "for resource %q", want.Name)
				require.True(t, reflect.DeepEqual(want.ReportSpec, got.ReportSpec), "for resource %q", want.Name)
				require.True(t, reflect.DeepEqual(want.AlertSpec, got.AlertSpec), "for resource %q", want.Name)
				require.Equal(t, want.ThemeSpec, got.ThemeSpec, "for resource %q", want.Name)
				require.Equal(t, want.ComponentSpec, got.ComponentSpec, "for resource %q", want.Name)
				require.Equal(t, want.CanvasSpec, got.CanvasSpec, "for resource %q", want.Name)
				require.Equal(t, want.APISpec, got.APISpec, "for resource %q", want.Name)
				require.Equal(t, want.ConnectorSpec, got.ConnectorSpec, "for resource %q", want.Name)
				require.Equal(t, want.SkillSpec, got.SkillSpec, "for resource %q", want.Name)
				require.Equal(t, want.NotificationTemplateSpec, got.NotificationTemplateSpec, "for resource %q", want.Name)
				require.Equal(t, want.TranslationSpec, got.TranslationSpec, "for resource %q", want.Name)
				delete(gotResources, got.Name.Normalized())
				found = true
				break
			}
		}
		require.True(t, found, "missing resource %q", want.Name)
	}
	require.True(t, len(gotResources) == 0, "unexpected resources: %v", gotResources)
}

func makeRepo(t testing.TB, files map[string]string) drivers.RepoStore {
	root := t.TempDir()
	handle, err := drivers.Open(t.Context(), "file", "", "default", map[string]any{"dsn": root}, storage.MustNew(root, nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)

	repo, ok := handle.AsRepoStore("")
	require.True(t, ok)

	putRepo(t, repo, files)

	return repo
}

func putRepo(t testing.TB, repo drivers.RepoStore, files map[string]string) {
	for path, data := range files {
		err := repo.Put(context.Background(), path, strings.NewReader(data))
		require.NoError(t, err)
	}
}

func deleteRepo(t testing.TB, repo drivers.RepoStore, files ...string) {
	for _, path := range files {
		err := repo.Delete(context.Background(), path, false)
		require.NoError(t, err)
	}
}

func asPtr[T any](val T) *T {
	return &val
}

func TestThemeValidation(t *testing.T) {
	tests := []struct {
		name         string
		yaml         string
		expectError  bool
		errorMsg     string
		expectedSpec *runtimev1.ThemeSpec
	}{
		{
			name: "valid legacy colors",
			yaml: `
type: theme
colors:
  primary: "#ff0000"
  secondary: "#00ff00"
`,
			expectError: false,
		},
		{
			name: "valid CSS",
			yaml: `
type: theme
light:
  primary: red
  secondary: green
`,
			expectError: false,
			expectedSpec: &runtimev1.ThemeSpec{
				Light: &runtimev1.ThemeColors{
					Primary:   "red",
					Secondary: "green",
					Variables: map[string]string{},
				},
			},
		},
		{
			name: "mixing legacy and CSS should fail",
			yaml: `
type: theme
colors:
  primary: "#ff0000"
light:
  primary: red
  secondary: green
`,
			expectError: true,
			errorMsg:    "cannot use both legacy color properties (primary, secondary) and the new CSS property simultaneously",
		},
		{
			name: "invalid CSS syntax - unknown property",
			yaml: `
type: theme
light:
  primary: red
  secondary: green
  unrecognised: blue
`,
			expectError: true,
			errorMsg:    `invalid CSS variable: "unrecognised"`,
		},
		{
			name: "invalid CSS syntax - invalid value",
			yaml: `
type: theme
light:
  primary: red
  secondary: gren
`,
			expectError: true,
			errorMsg:    "Invalid color format, gren",
		},
		{
			name: "expansive valid css",
			yaml: `
type: theme
light:
  primary: red
  secondary: green
  background: blue
  foreground: yellow
  card-foreground: yellow
dark:
  primary: gray
  secondary: black
  background: black
  foreground: white
  card-foreground: white
`,
			expectError: false,
			expectedSpec: &runtimev1.ThemeSpec{
				Light: &runtimev1.ThemeColors{
					Primary:   "red",
					Secondary: "green",
					Variables: map[string]string{
						"surface-subtle": "blue",
						"fg-primary":     "yellow",
						"fg-secondary":   "yellow",
					},
				},
				Dark: &runtimev1.ThemeColors{
					Primary:   "gray",
					Secondary: "black",
					Variables: map[string]string{
						"surface-subtle": "black",
						"fg-primary":     "white",
						"fg-secondary":   "white",
					},
				},
			},
		},
		{
			name: "kpi semantic variables are accepted",
			yaml: `
type: theme
light:
  kpi-positive: "#16a34a"
  kpi-negative: "#dc2626"
`,
			expectError: false,
			expectedSpec: &runtimev1.ThemeSpec{
				Light: &runtimev1.ThemeColors{
					Variables: map[string]string{
						"kpi-positive": "#16a34a",
						"kpi-negative": "#dc2626",
					},
				},
			},
		},
		{
			name: "dimension and measure variables are accepted",
			yaml: `
type: theme
light:
  primary: red
  dimension: "#f1f5f9"
  dimension-foreground: "#0f172a"
  dimension-border: "#cbd5e1"
  measure: "#f1f5f9"
  measure-foreground: "#0f172a"
  measure-border: "#cbd5e1"
`,
			expectError: false,
			expectedSpec: &runtimev1.ThemeSpec{
				Light: &runtimev1.ThemeColors{
					Primary: "red",
					Variables: map[string]string{
						"dimension":            "#f1f5f9",
						"dimension-foreground": "#0f172a",
						"dimension-border":     "#cbd5e1",
						"measure":              "#f1f5f9",
						"measure-foreground":   "#0f172a",
						"measure-border":       "#cbd5e1",
					},
				},
			},
		},
		{
			name: "variables nested under variables",
			yaml: `
type: theme
light:
  primary: red
  variables:
    surface-background: "#f8fafc"
    fg-primary: "#0f172a"
    color-sequential-1: "hsl(211deg 79% 94%)"
dark:
  variables:
    surface-background: "#0f172a"
`,
			expectedSpec: &runtimev1.ThemeSpec{
				Light: &runtimev1.ThemeColors{
					Primary: "red",
					Variables: map[string]string{
						"surface-background": "#f8fafc",
						"fg-primary":         "#0f172a",
						"color-sequential-1": "hsl(211deg 79% 94%)",
					},
				},
				Dark: &runtimev1.ThemeColors{
					Variables: map[string]string{
						"surface-background": "#0f172a",
					},
				},
			},
		},
		{
			name: "nested and flat variables are merged, nested wins",
			yaml: `
type: theme
light:
  primary: red
  secondary: green
  surface-card: white
  border: gray
  variables:
    primary: blue
    border: black
    fg-muted: silver
`,
			expectedSpec: &runtimev1.ThemeSpec{
				Light: &runtimev1.ThemeColors{
					Primary:   "blue",
					Secondary: "green",
					Variables: map[string]string{
						"surface-card": "white",
						"border":       "black",
						"fg-muted":     "silver",
					},
				},
			},
		},
		{
			name: "deprecated names are mapped across nested and flat variables",
			yaml: `
type: theme
light:
  surface-subtle: white
  variables:
    background: blue
    card: yellow
`,
			expectedSpec: &runtimev1.ThemeSpec{
				Light: &runtimev1.ThemeColors{
					Variables: map[string]string{
						"surface-subtle": "white",
						"surface-card":   "yellow",
					},
				},
			},
		},
		{
			name: "unknown name under variables",
			yaml: `
type: theme
light:
  variables:
    surface-background: white
    unrecognised: blue
`,
			expectError: true,
			errorMsg:    `invalid CSS variable: "unrecognised"`,
		},
		{
			name: "invalid color under variables",
			yaml: `
type: theme
dark:
  variables:
    fg-primary: gren
`,
			expectError: true,
			errorMsg:    `invalid dark theme: invalid value "gren" for CSS variable "fg-primary"`,
		},
		{
			name: "radius accepts lengths",
			yaml: `
type: theme
light:
  radius: 0.5rem
dark:
  variables:
    radius: 0
`,
			expectedSpec: &runtimev1.ThemeSpec{
				Light: &runtimev1.ThemeColors{
					Variables: map[string]string{"radius": "0.5rem"},
				},
				Dark: &runtimev1.ThemeColors{
					Variables: map[string]string{"radius": "0px"},
				},
			},
		},
		{
			name: "radius in pixels",
			yaml: `
type: theme
light:
  radius: 12PX
`,
			expectedSpec: &runtimev1.ThemeSpec{
				Light: &runtimev1.ThemeColors{
					Variables: map[string]string{"radius": "12px"},
				},
			},
		},
		{
			name: "radius without a unit",
			yaml: `
type: theme
light:
  radius: 8
`,
			expectError: true,
			errorMsg:    `invalid value "8" for CSS variable "radius": must be a length in px, rem or em`,
		},
		{
			name: "radius as a percentage",
			yaml: `
type: theme
light:
  variables:
    radius: 50%
`,
			expectError: true,
			errorMsg:    `invalid value "50%" for CSS variable "radius"`,
		},
		{
			name: "radius as a color",
			yaml: `
type: theme
light:
  radius: red
`,
			expectError: true,
			errorMsg:    `invalid value "red" for CSS variable "radius"`,
		},
		{
			name: "length for a color variable",
			yaml: `
type: theme
light:
  border: 1px
`,
			expectError: true,
			errorMsg:    `invalid value "1px" for CSS variable "border"`,
		},
		{
			name: "font with files and chrome tokens",
			yaml: `
type: theme
font:
  family: Brand Sans
  files:
    - path: public/BrandSans-Regular.woff2
    - path: /public/fonts/BrandSans-Italic.otf
      weight: 700
      style: italic
    - path: public/BrandSans-Variable.ttf
      weight: 100 900
chrome:
  border_width: 0
  font_size: 13px
  font_weight: 600
light:
  primary: red
`,
			expectError: false,
			expectedSpec: &runtimev1.ThemeSpec{
				Light: &runtimev1.ThemeColors{
					Primary:   "red",
					Variables: map[string]string{},
				},
				Font: &runtimev1.ThemeFont{
					Family: "Brand Sans",
					Files: []*runtimev1.ThemeFontFile{
						{Path: "public/BrandSans-Regular.woff2", WeightMin: 400, WeightMax: 400},
						{Path: "public/fonts/BrandSans-Italic.otf", WeightMin: 700, WeightMax: 700, Italic: true},
						{Path: "public/BrandSans-Variable.ttf", WeightMin: 100, WeightMax: 900},
					},
				},
				Chrome: &runtimev1.ThemeChrome{
					BorderWidthPx: asPtr(uint32(0)),
					FontSizePx:    asPtr(uint32(13)),
					FontWeight:    asPtr(uint32(600)),
				},
			},
		},
		{
			name: "generic font family with legacy colors",
			yaml: `
type: theme
colors:
  primary: red
font:
  family: system-ui
`,
			expectError: false,
			expectedSpec: &runtimev1.ThemeSpec{
				PrimaryColor:    &runtimev1.Color{Red: 1, Alpha: 1},
				PrimaryColorRaw: "red",
				Font:            &runtimev1.ThemeFont{Family: "system-ui"},
			},
		},
		{
			name: "font family with CSS syntax should fail",
			yaml: `
type: theme
font:
  family: "Brand Sans, sans-serif; } body { display: none"
`,
			expectError: true,
			errorMsg:    "invalid font: invalid family",
		},
		{
			name: "font file outside a public path should fail",
			yaml: `
type: theme
font:
  family: Brand Sans
  files:
    - path: public/../models/BrandSans.woff2
`,
			expectError: true,
			errorMsg:    `invalid font: files[0]: path "public/../models/BrandSans.woff2" must be inside a public path (public)`,
		},
		{
			name: "font file that is not a font should fail",
			yaml: `
type: theme
font:
  family: Brand Sans
  files:
    - path: public/logo.svg
`,
			expectError: true,
			errorMsg:    "must be a .woff2, .woff, .ttf or .otf file",
		},
		{
			name: "font file with an invalid weight should fail",
			yaml: `
type: theme
font:
  family: Brand Sans
  files:
    - path: public/BrandSans.woff2
      weight: 900 100
`,
			expectError: true,
			errorMsg:    `invalid font: files[0]: invalid weight "900 100"`,
		},
		{
			name: "files for a generic font family should fail",
			yaml: `
type: theme
font:
  family: sans-serif
  files:
    - path: public/BrandSans.woff2
`,
			expectError: true,
			errorMsg:    `the generic family "sans-serif" is provided by the browser and can't have files`,
		},
		{
			name: "chrome token out of range should fail",
			yaml: `
type: theme
chrome:
  border_width: 40px
`,
			expectError: true,
			errorMsg:    `invalid chrome: invalid border_width "40px": must be between 0px and 8px`,
		},
		{
			name: "chart styling is merged into each mode",
			yaml: `
type: theme
chart:
  extends: economist
  font_family: "IBM Plex Sans, sans-serif"
  text:
    axis_label:
      size: 12
      weight: medium
    axis_title:
      weight: 600
  grid:
    category: false
    style: dashed
    dash: [4, 2]
    width: 0
  line:
    width: 2.5
  area:
    fill_opacity: 0
  legend:
    position: bottom
    symbol: line
  light:
    text:
      axis_label:
        color: "#475569"
    grid:
      color: "#e2e8f0"
  dark:
    grid:
      style: solid
      color: "#334155"
    area:
      fill_opacity: 0.4
`,
			expectedSpec: &runtimev1.ThemeSpec{
				Chart: &runtimev1.ThemeChart{
					Light: &runtimev1.ThemeChartStyle{
						Extends:    "economist",
						FontFamily: "IBM Plex Sans, sans-serif",
						Text: &runtimev1.ThemeChartText{
							AxisLabel: &runtimev1.ThemeChartTextRole{Size: new(12.0), Weight: new(uint32(500)), Color: "#475569"},
							AxisTitle: &runtimev1.ThemeChartTextRole{Weight: new(uint32(600))},
						},
						Grid: &runtimev1.ThemeChartGrid{
							Category: new(false),
							Style:    "dashed",
							Dash:     []float64{4, 2},
							Width:    new(0.0),
							Color:    "#e2e8f0",
						},
						Line:   &runtimev1.ThemeChartLine{Width: new(2.5)},
						Area:   &runtimev1.ThemeChartArea{FillOpacity: new(0.0)},
						Legend: &runtimev1.ThemeChartLegend{Position: "bottom", Symbol: "line"},
					},
					Dark: &runtimev1.ThemeChartStyle{
						Extends:    "economist",
						FontFamily: "IBM Plex Sans, sans-serif",
						Text: &runtimev1.ThemeChartText{
							AxisLabel: &runtimev1.ThemeChartTextRole{Size: new(12.0), Weight: new(uint32(500))},
							AxisTitle: &runtimev1.ThemeChartTextRole{Weight: new(uint32(600))},
						},
						// The mode's solid style drops the shared dash pattern, which would otherwise keep the lines dashed.
						Grid: &runtimev1.ThemeChartGrid{
							Category: new(false),
							Style:    "solid",
							Width:    new(0.0),
							Color:    "#334155",
						},
						Line:   &runtimev1.ThemeChartLine{Width: new(2.5)},
						Area:   &runtimev1.ThemeChartArea{FillOpacity: new(0.4)},
						Legend: &runtimev1.ThemeChartLegend{Position: "bottom", Symbol: "line"},
					},
				},
			},
		},
		{
			name: "chart styling for one mode leaves the other unset",
			yaml: `
type: theme
colors:
  primary: red
chart:
  dark:
    grid:
      dash: [1, 3]
`,
			expectedSpec: &runtimev1.ThemeSpec{
				PrimaryColor:    &runtimev1.Color{Red: 1, Alpha: 1},
				PrimaryColorRaw: "red",
				Chart: &runtimev1.ThemeChart{
					Dark: &runtimev1.ThemeChartStyle{
						Grid: &runtimev1.ThemeChartGrid{Dash: []float64{1, 3}},
					},
				},
			},
		},
		{
			name: "chart section that sets nothing is dropped",
			yaml: `
type: theme
chart:
  text:
    axis_label: {}
  light: {}
`,
			expectedSpec: &runtimev1.ThemeSpec{},
		},
		{
			name: "unknown chart property",
			yaml: `
type: theme
chart:
  gird:
    style: dashed
`,
			expectError: true,
			errorMsg:    "invalid chart: line 4: gird: unknown property",
		},
		{
			name: "unknown chart property after blank lines and comments",
			yaml: `
type: theme

chart:
  # Text
  text:
    axis_label:
      size: 12

  dark:
    grid:
      colr: red
`,
			expectError: true,
			errorMsg:    "invalid chart: line 12: dark.grid.colr: unknown property",
		},
		{
			name: "chart anchor merged into itself",
			yaml: `
type: theme
chart:
  light: &base
    <<: *base
`,
			expectError: true,
			errorMsg:    "invalid chart: yaml: anchor 'base' value contains itself",
		},
		{
			name: "chart properties merged from an anchor",
			yaml: `
type: theme
chart:
  light: &base
    grid:
      color: "#e2e8f0"
  dark:
    <<: *base
    legend:
      position: bottom
`,
			expectedSpec: &runtimev1.ThemeSpec{
				Chart: &runtimev1.ThemeChart{
					Light: &runtimev1.ThemeChartStyle{Grid: &runtimev1.ThemeChartGrid{Color: "#e2e8f0"}},
					Dark: &runtimev1.ThemeChartStyle{
						Grid:   &runtimev1.ThemeChartGrid{Color: "#e2e8f0"},
						Legend: &runtimev1.ThemeChartLegend{Position: "bottom"},
					},
				},
			},
		},
		{
			name: "chart opacity out of range",
			yaml: `
type: theme
chart:
  dark:
    area:
      fill_opacity: 40
`,
			expectError: true,
			errorMsg:    "invalid chart: dark: area.fill_opacity: must be between 0 and 1, got 40",
		},
		{
			name: "chart font weight that is not a weight",
			yaml: `
type: theme
chart:
  text:
    legend_title:
      weight: 450
`,
			expectError: true,
			errorMsg:    `invalid chart: text.legend_title.weight: must be a multiple of 100 from 100 to 900 or a weight name such as "medium", got "450"`,
		},
		{
			name: "chart color that is not a color",
			yaml: `
type: theme
chart:
  grid:
    color: gren
`,
			expectError: true,
			errorMsg:    "invalid chart: grid.color: Invalid color format, gren",
		},
		{
			name: "chart grid style that does not exist",
			yaml: `
type: theme
chart:
  grid:
    style: dotdash
`,
			expectError: true,
			errorMsg:    `invalid chart: grid.style: must be one of solid, dashed, dotted, got "dotdash"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			repo := makeRepo(t, map[string]string{
				"rill.yaml":        "", // Minimal rill.yaml to avoid "not found" error
				"themes/test.yaml": tt.yaml,
			})

			p, err := Parse(ctx, repo, "", "", "duckdb", true)
			require.NoError(t, err)

			if tt.expectError {
				// Filter out the theme validation error from other errors
				var themeErrors []*runtimev1.ParseError
				for _, err := range p.Errors {
					if err.FilePath == "/themes/test.yaml" {
						themeErrors = append(themeErrors, err)
					}
				}
				require.Len(t, themeErrors, 1)
				require.Contains(t, themeErrors[0].Message, tt.errorMsg)
			} else {
				// Filter out the theme validation error from other errors
				var themeErrors []*runtimev1.ParseError
				for _, err := range p.Errors {
					if err.FilePath == "/themes/test.yaml" {
						themeErrors = append(themeErrors, err)
					}
				}
				require.Len(t, themeErrors, 0)
			}

			if tt.expectedSpec != nil {
				res, ok := p.Resources[ResourceName{Kind: ResourceKindTheme, Name: "test"}]
				require.True(t, ok)
				require.True(t, proto.Equal(tt.expectedSpec, res.ThemeSpec), "expected: %v\nactual: %v", tt.expectedSpec, res.ThemeSpec)
			}
		})
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// TestTemplatesRejectProjectVariables verifies that templates whose results are served to viewers or that users write can't reference project variables,
// which commonly hold secrets, or the full template data that includes them: canvas component properties and `if` conditions, standalone components, alerts, reports and custom APIs.
// Models, which the server resolves on the project's behalf, may reference them.
func TestTemplatesRejectProjectVariables(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`canvases/markdown.yaml`: `
type: canvas
rows:
- items:
  - markdown:
      content: "Region: {{ .env.region }}"
`,
		`canvases/chart.yaml`: `
type: canvas
rows:
- items:
  - custom_chart:
      metrics_sql: "SELECT count FROM {{ .env.mv }}"
      vega_spec: "{}"
`,
		`canvases/nested.yaml`: `
type: canvas
rows:
- items:
  - markdown:
      content: '{{ metrics_sql "SELECT count FROM {{ .env.mv }}" }}'
`,
		`canvases/condition.yaml`: `
type: canvas
rows:
- items:
  - kpi:
      metrics_view: mv1
      measure: count
    if: '{{ eq .env.secret "guess" }}'
`,
		`components/standalone.yaml`: `
type: component
markdown:
  content: '{{ env "secret" }}'
`,
		// Uses the full template data without naming the variables; it is rejected too, since the data includes them.
		`canvases/root.yaml`: `
type: canvas
rows:
- items:
  - markdown:
      content: 'Hello {{ index . "user" "email" }}'
`,
		`alerts/a.yaml`: `
type: alert
display_name: Alert
refs:
- type: MetricsView
  name: mv1
watermark: inherit
intervals:
  duration: P1D
data:
  metrics_sql: "SELECT count FROM mv1 WHERE country = '{{ .env.secret }}'"
notify:
  email:
    recipients:
      - user_1@example.com
`,
		`reports/r.yaml`: `
type: report
display_name: Report
refresh:
  cron: 0 * * * *
data:
  sql: "SELECT '{{ .env.secret }}' AS v"
export:
  format: csv
notify:
  email:
    recipients:
      - user_1@example.com
`,
		`apis/a.yaml`: `
type: api
sql: "SELECT '{{ .env.secret }}' AS v"
`,
		// Allowed: user attributes and metrics queries in dashboards, and models the server resolves on the project's behalf.
		`canvases/ok.yaml`: `
type: canvas
rows:
- items:
  - markdown:
      content: 'Hello {{ .user.name }}: {{ metrics_sql "SELECT count FROM mv1" }}'
    if: '{{ .user.admin }}'
`,
		`models/ok.sql`: `SELECT '{{ .env.secret }}' AS v`,
	})

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)

	wantErrors := map[string]string{
		"/canvases/markdown.yaml":     `templates in component properties can't access project variables (".env") or the full template data ("." or "$")`,
		"/canvases/chart.yaml":        `templates in component properties can't access project variables (".env") or the full template data ("." or "$")`,
		"/canvases/nested.yaml":       `templates in component properties can't access project variables (".env") or the full template data ("." or "$")`,
		"/canvases/condition.yaml":    `"if" conditions can't access project variables (".env") or the full template data ("." or "$")`,
		"/components/standalone.yaml": `templates in component properties can't access project variables (".env") or the full template data ("." or "$")`,
		"/canvases/root.yaml":         `templates in component properties can't access project variables (".env") or the full template data ("." or "$")`,
		"/alerts/a.yaml":              `templates in alert properties can't access project variables (".env") or the full template data ("." or "$")`,
		"/reports/r.yaml":             `templates in report properties can't access project variables (".env") or the full template data ("." or "$")`,
		"/apis/a.yaml":                `templates in API properties can't access project variables (".env") or the full template data ("." or "$")`,
	}
	gotErrors := make(map[string]string)
	for _, e := range p.Errors {
		gotErrors[e.FilePath] = e.Message
	}
	for path, want := range wantErrors {
		require.Contains(t, gotErrors[path], want, "for path %q", path)
	}
	require.NotContains(t, gotErrors, "/canvases/ok.yaml")
	require.NotContains(t, gotErrors, "/models/ok.sql")
	require.Len(t, gotErrors, len(wantErrors))
}
