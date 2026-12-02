package parser

import (
	"context"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func parseControlsYAML(t *testing.T, src string, onItem bool) ([]*runtimev1.CanvasControl, error) {
	var controls []*canvasControlYAML
	require.NoError(t, yaml.Unmarshal([]byte(src), &controls))
	return parseCanvasControls(controls, onItem)
}

func TestParseCanvasControls(t *testing.T) {
	got, err := parseControlsYAML(t, `
- property: y.field
  label: Metric
  display: dropdown
  options: [spend, impressions]
- property: row_dimensions
  multiple: true
  options: [account, brand]
- filter: publisher
  multiple: true
  default: [Google, Meta]
- time: range
  options: [P7D, P30D]
  default: P7D
- time: grain
  options: [day, week]
- filter: account
  multiple: true
  default: [test, internal]
  exclude: true
`, true)
	require.NoError(t, err)
	require.Len(t, got, 6)
	require.Equal(t, "property", got[0].Kind)
	require.Equal(t, "y.field", got[0].Target)
	require.Equal(t, "y_field", got[0].Name)
	require.Equal(t, "Metric", got[0].Label)
	require.Equal(t, "dropdown", got[0].Display)
	require.Equal(t, "row_dimensions", got[1].Name)
	require.True(t, got[1].Multiple)
	require.Equal(t, []string{"Google", "Meta"}, got[2].Default)
	require.False(t, got[2].Exclude)
	require.Equal(t, "time_range", got[3].Name)
	require.Equal(t, []string{"P7D"}, got[3].Default)
	require.Equal(t, "time_grain", got[4].Kind)
	require.Equal(t, []string{"test", "internal"}, got[5].Default)
	require.True(t, got[5].Exclude)
}

func TestParseCanvasControlsErrors(t *testing.T) {
	cases := []struct {
		name, yaml, err string
		onItem          bool
	}{
		{"no target", `[{label: x}]`, "exactly one of", true},
		{"two targets", `[{property: a, filter: b, options: [a]}]`, "exactly one of", true},
		{"property off item", `[{property: measures, options: [a]}]`, "'property' controls can only be declared on an item", false},
		{"bad time", `[{time: zone, options: [a]}]`, "invalid 'time' value", true},
		{"property without options", `[{property: measures}]`, "'options' must list", true},
		{"property default", `[{property: measures, options: [a, b], default: a}]`, "'default' is not supported for property controls", true},
		{"time multiple", `[{time: range, options: [P7D], multiple: true}]`, "'multiple' is not supported", true},
		{"bad range", `[{time: range, options: [nonsense]}]`, "invalid time range", true},
		{"bad grain", `[{time: grain, options: [fortnight]}]`, "invalid time grain", true},
		{"several defaults", `[{filter: a, default: [x, y]}]`, "'multiple' is not set", true},
		{"default not an option", `[{filter: a, options: [x], default: y}]`, "is not one of the 'options'", true},
		{"exclude off a filter", `[{time: range, options: [P7D], default: P7D, exclude: true}]`, "'exclude' is only supported for filter controls", true},
		{"exclude without default", `[{filter: a, multiple: true, exclude: true}]`, "'exclude' needs 'default' values to exclude", true},
		{"exclude of a single value", `[{filter: a, default: x, exclude: true}]`, "'exclude' needs 'multiple: true'", true},
		{"bad display", `[{property: y.field, options: [a], display: chips}]`, "invalid 'display' value", true},
		{"display off a property", `[{filter: a, display: buttons}]`, "'display' is only supported for property controls", true},
		{"display of several fields", `[{property: measures, multiple: true, options: [a], display: buttons}]`, "'display' is not supported with 'multiple: true'", true},
		{"duplicate names", `[{filter: a}, {filter: a}]`, "duplicate control name", true},
		{"two time ranges", `[{time: range, options: [P7D]}, {time: range, name: other, options: [P14D]}]`, `control "time_range" on the same level already changes the time range`, false},
		{"two filters on a dimension", `[{filter: a}, {filter: a, name: b}]`, `already changes filter "a"`, true},
		{"bad name", `[{property: x.field, name: "x field", options: [a]}]`, "invalid control name", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseControlsYAML(t, tc.yaml, tc.onItem)
			require.ErrorContains(t, err, tc.err)
		})
	}
}

func TestValidateCanvasControlScopes(t *testing.T) {
	rows := []*runtimev1.CanvasRow{
		{Items: []*runtimev1.CanvasItem{{Name: "chart"}, {}}},
		{Container: &runtimev1.CanvasContainer{Name: "section", Rows: []*runtimev1.CanvasRow{{Items: []*runtimev1.CanvasItem{{Name: "other"}}}}}},
		{TabGroup: &runtimev1.CanvasTabGroup{Name: "group", Tabs: []*runtimev1.CanvasTab{{Name: "tab"}}}},
	}
	require.NoError(t, validateCanvasControlScopes(rows))

	rows[0].Items[1].Name = "section"
	require.ErrorContains(t, validateCanvasControlScopes(rows), `the name "section"`)

	rows[0].Items[1].Name = "group"
	require.ErrorContains(t, validateCanvasControlScopes(rows), `the name "group"`)
}

func TestCanvasControlsInYAML(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`canvases/d1.yaml`: `
type: canvas
rows:
- items:
  - name: chart
    controls:
    - property: measures
      multiple: true
      options: [spend, impressions]
    - filter: publisher
      multiple: true
    kpi_grid:
      metrics_view: bids
      measures: [spend]
- name: section
  frame: true
  controls:
  - time: range
    options: [P7D, P30D]
  rows:
  - items:
    - name: intro
      ignore_controls: true
      markdown:
        content: "Intro"
    - ignore_controls: [time_range]
      markdown:
        content: "In section"
- name: platforms
  tabs:
  - label: Mobile
    controls:
    - filter: os
    rows:
    - items:
      - markdown:
          content: "Mobile"
- rows:
  - items:
    - markdown:
        content: "Unframed"
`,
	})

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	require.Empty(t, p.Errors)

	spec := p.Resources[ResourceName{Kind: ResourceKindCanvas, Name: "d1"}].CanvasSpec

	chart := spec.Rows[0].Items[0]
	require.Equal(t, "chart", chart.Name)
	require.Equal(t, "property", chart.Controls[0].Kind)
	require.Equal(t, "filter", chart.Controls[1].Kind)
	// The item-level keys are not part of the inline component definition.
	for _, r := range p.Resources {
		if r.ComponentSpec != nil && r.ComponentSpec.Renderer == "kpi_grid" {
			require.Equal(t, map[string]any{"metrics_view": "bids", "measures": []any{"spend"}}, r.ComponentSpec.RendererProperties.AsMap())
		}
	}

	section := spec.Rows[1].Container
	require.True(t, section.Frame)
	require.Equal(t, "time_range", section.Controls[0].Name)
	intro, inSection := section.Rows[0].Items[0], section.Rows[0].Items[1]
	require.Equal(t, "intro", intro.Name)
	require.True(t, intro.IgnoreAllControls)
	require.Equal(t, []string{"time_range"}, inSection.IgnoreControls)

	require.Equal(t, "os", spec.Rows[2].TabGroup.Tabs[0].Controls[0].Name)
	require.False(t, spec.Rows[3].Container.Frame)
}

func TestCanvasControlsInYAMLErrors(t *testing.T) {
	ctx := context.Background()
	cases := map[string]string{
		"needs a 'name'": `
type: canvas
rows:
- items:
  - controls:
    - filter: publisher
    markdown:
      content: "x"
`,
		"row 0 cannot declare 'controls'": `
type: canvas
rows:
- controls:
  - filter: publisher
  items:
  - markdown:
      content: "x"
`,
		"'controls' cannot be declared on the canvas": `
type: canvas
controls:
- filter: publisher
rows:
- items:
  - markdown:
      content: "x"
`,
		"tab group at row 0 cannot declare 'controls': declare them on its tabs": `
type: canvas
rows:
- controls:
  - filter: publisher
  tabs:
  - label: Mobile
    rows: []
`,
		"row 0 cannot set 'frame': only containers can": `
type: canvas
rows:
- frame: true
  items:
  - markdown:
      content: "x"
`,
		"tab group at row 0 cannot set 'frame'": `
type: canvas
rows:
- frame: true
  tabs:
  - label: Mobile
    rows: []
`,
		"field measure not found": `
type: canvas
rows:
- name: section
  controls:
  - measure: spend
    options: [spend, impressions]
  rows: []
`,
		"must set exactly one of 'property', 'filter' or 'time'": `
type: canvas
rows:
- name: section
  controls:
  - label: Metric
    options: [spend, impressions]
  rows: []
`,
		`the name "section"`: `
type: canvas
rows:
- items:
  - name: section
    markdown:
      content: "x"
- name: section
  rows: []
`,
	}
	for want, src := range cases {
		repo := makeRepo(t, map[string]string{`rill.yaml`: ``, `canvases/d1.yaml`: src})
		p, err := Parse(ctx, repo, "", "", "duckdb", true)
		require.NoError(t, err)
		require.Len(t, p.Errors, 1)
		require.Contains(t, p.Errors[0].Message, want)
	}
}
