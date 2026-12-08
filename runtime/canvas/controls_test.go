package canvas

import (
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestValidateControls(t *testing.T) {
	newProps := func(m map[string]any) *structpb.Struct {
		pb, err := structpb.NewStruct(m)
		require.NoError(t, err)
		return pb
	}
	components := map[string]*runtimev1.ComponentSpec{
		"chart": {Renderer: "bar_chart", RendererProperties: newProps(map[string]any{
			"metrics_view": "bids",
			"x":            map[string]any{"field": "device", "type": "nominal"},
			"y":            map[string]any{"field": "spend", "type": "quantitative"},
		})},
		"multi": {Renderer: "bar_chart", RendererProperties: newProps(map[string]any{
			"metrics_view": "bids",
			"x":            map[string]any{"field": "device", "type": "nominal"},
			"y":            map[string]any{"field": "spend", "fields": []any{"spend", "clicks"}, "type": "quantitative"},
		})},
		"table":  {Renderer: "table", RendererProperties: newProps(map[string]any{"metrics_view": "bids", "columns": []any{"device", map[string]any{"name": "spend", "width": 120.0}}})},
		"sorted": {Renderer: "table", RendererProperties: newProps(map[string]any{"metrics_view": "bids", "columns": []any{"device", "spend"}, "sort_by": "device"})},
		"kpis": {Renderer: "kpi_grid", RendererProperties: newProps(map[string]any{
			"metrics_view":   "bids",
			"measures":       []any{"spend", "cpm"},
			"adhoc_measures": []any{map[string]any{"name": "cpm", "expression": "spend / impressions"}},
		})},
		"pivot": {Renderer: "pivot", RendererProperties: newProps(map[string]any{"metrics_view": "bids", "measures": []any{"spend"}, "row_dimensions": []any{"device"}})},
	}
	mvs := map[string]*runtimev1.MetricsViewSpec{
		"bids": {
			TimeDimension: "ts",
			Dimensions:    []*runtimev1.MetricsViewSpec_Dimension{{Name: "device"}, {Name: "country"}},
			Measures:      []*runtimev1.MetricsViewSpec_Measure{{Name: "spend"}, {Name: "impressions"}, {Name: "clicks"}},
		},
		"wins": {
			Dimensions: []*runtimev1.MetricsViewSpec_Dimension{{Name: "team"}},
			Measures:   []*runtimev1.MetricsViewSpec_Measure{{Name: "win_rate"}},
		},
	}
	property := func(target string, multiple bool, options ...string) *runtimev1.CanvasControl {
		return &runtimev1.CanvasControl{Kind: ControlKindProperty, Target: target, Name: "pick", Options: options, Multiple: multiple}
	}
	filter := func(dimension string) *runtimev1.CanvasControl {
		return &runtimev1.CanvasControl{Kind: ControlKindFilter, Target: dimension, Name: dimension}
	}
	excludeFilter := func(dimension string) *runtimev1.CanvasControl {
		return &runtimev1.CanvasControl{Kind: ControlKindFilter, Target: dimension, Name: dimension, Multiple: true, Exclude: true, Default: []string{"Unknown"}}
	}

	for _, tt := range []struct {
		name      string
		component string
		control   *runtimev1.CanvasControl // A control the item declares.
		ignore    []string
		err       string
	}{
		{name: "property with one field", component: "chart", control: property("y.field", false, "spend", "impressions")},
		{name: "property with a list", component: "table", control: property("columns", true, "device", "country", "spend", "clicks")},
		{name: "property with a list another property depends on", component: "sorted", control: property("columns", true, "device", "spend", "clicks")},
		{name: "property with an adhoc measure", component: "kpis", control: property("measures", true, "spend", "cpm", "clicks")},
		{name: "property with the time dimension at a grain", component: "pivot", control: property("row_dimensions", true, "device", "ts_rill_TIME_GRAIN_MONTH")},
		{name: "measure in a list of dimensions", component: "pivot", control: property("row_dimensions", true, "device", "spend"), err: `control "pick" option "spend" doesn't work in item "pivot"`},
		{name: "property with a missing option", component: "chart", control: property("x.field", false, "device", "nope"), err: `control "pick" option "nope" is not a measure or dimension of metrics view "bids" (item "chart")`},
		{name: "option of another metrics view", component: "chart", control: property("y.field", false, "spend", "win_rate"), err: `option "win_rate" is not a measure or dimension of metrics view "bids"`},
		{name: "measure in a dimension property", component: "chart", control: property("x.field", false, "device", "spend"), err: `control "pick" option "spend" doesn't work in item "chart"`},
		{name: "property of an axis with several measures", component: "multi", control: property("y.field", false, "spend", "impressions"), err: `control "pick": "y" of item "multi" shows several measures`},
		{name: "property the item doesn't set", component: "chart", control: property("color.field", false, "device"), err: `control "pick": item "chart" doesn't set "color.field"`},
		{name: "options without the item's field", component: "chart", control: property("y.field", false, "impressions", "clicks"), err: `control "pick": 'options' must include "spend", which item "chart" shows by default`},
		{name: "options without a column the item names in an object", component: "table", control: property("columns", true, "device", "clicks"), err: `'options' must include "spend", which item "table" shows by default`},
		{name: "several fields for a single field", component: "chart", control: property("x.field", true, "device"), err: `"x.field" of item "chart" holds one field, so the control can't be`},
		{name: "one field for a list", component: "table", control: property("columns", false, "device", "spend"), err: `"columns" of item "table" is a list of fields, so the control needs`},
		{name: "filter", component: "chart", control: filter("country")},
		{name: "filter on a dimension of another metrics view", component: "chart", control: filter("team")},
		{name: "filter on a missing dimension", component: "chart", control: filter("region"), err: `control "region" filters on "region", which is not a dimension of any metrics view of the canvas`},
		{name: "filter excluding its defaults", component: "chart", control: excludeFilter("device")},
		{name: "filter on a single-select dimension", component: "chart", control: &runtimev1.CanvasControl{Kind: ControlKindFilter, Target: "country", Name: "country", Multiple: true, Default: []string{"US", "CA"}}},
		{name: "filter excluding its defaults on a single-select dimension", component: "chart", control: excludeFilter("country"), err: `control "country" excludes its default values, but "country" is listed under ` + "`filters.single_select`"},
		{name: "ignored control", component: "chart", ignore: []string{"time_grain"}},
		{name: "ignored control that doesn't exist", component: "chart", ignore: []string{"time_grian"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// The valid control of the container stays in the spec whatever happens to the item's control.
			item := &runtimev1.CanvasItem{Component: tt.component, Name: tt.component, IgnoreControls: tt.ignore}
			if tt.control != nil {
				item.Controls = []*runtimev1.CanvasControl{tt.control}
			}
			spec := &runtimev1.CanvasSpec{SingleSelectFilters: []string{"country"}, Rows: []*runtimev1.CanvasRow{{Container: &runtimev1.CanvasContainer{
				Name:     "section",
				Controls: []*runtimev1.CanvasControl{{Kind: ControlKindTimeGrain, Name: "time_grain", Options: []string{"day"}}},
				Rows:     []*runtimev1.CanvasRow{{Items: []*runtimev1.CanvasItem{item}}},
			}}}}
			before := proto.Clone(spec)

			valid, err := ValidateControls(spec, components, mvs)
			require.True(t, proto.Equal(before, spec), "the input is not modified")
			if tt.err == "" {
				require.NoError(t, err)
				require.Same(t, spec, valid)
				return
			}
			require.ErrorContains(t, err, tt.err)
			require.Len(t, valid.Rows[0].Container.Controls, 1)
			if tt.control != nil {
				// The control that failed is left out of the valid spec.
				require.Empty(t, valid.Rows[0].Container.Rows[0].Items[0].Controls)
			}
		})
	}
}

// Controls are validated on every level that declares them, and each invalid one is left out on its own.
func TestValidateControlsLevels(t *testing.T) {
	props, err := structpb.NewStruct(map[string]any{"metrics_view": "bids", "measures": []any{"spend"}})
	require.NoError(t, err)
	components := map[string]*runtimev1.ComponentSpec{"kpis": {Renderer: "kpi_grid", RendererProperties: props}}
	mvs := map[string]*runtimev1.MetricsViewSpec{"bids": {
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{{Name: "device"}},
		Measures:   []*runtimev1.MetricsViewSpec_Measure{{Name: "spend"}},
	}}
	filter := func(dimension string) *runtimev1.CanvasControl {
		return &runtimev1.CanvasControl{Kind: ControlKindFilter, Target: dimension, Name: dimension}
	}
	item := func(controls ...*runtimev1.CanvasControl) []*runtimev1.CanvasRow {
		return []*runtimev1.CanvasRow{{Items: []*runtimev1.CanvasItem{{Component: "kpis", Name: "kpis", Controls: controls}}}}
	}
	spec := &runtimev1.CanvasSpec{Rows: []*runtimev1.CanvasRow{
		item(filter("device"), filter("nope_item"))[0],
		{Container: &runtimev1.CanvasContainer{Name: "section", Controls: []*runtimev1.CanvasControl{filter("nope_container"), filter("device")}, Rows: item()}},
		{TabGroup: &runtimev1.CanvasTabGroup{Name: "group", Tabs: []*runtimev1.CanvasTab{
			{Name: "one", Controls: []*runtimev1.CanvasControl{filter("device")}, Rows: item()},
			{Name: "two", Controls: []*runtimev1.CanvasControl{filter("nope_tab")}, Rows: item()},
		}}},
	}}

	valid, err := ValidateControls(spec, components, mvs)
	for _, name := range []string{"nope_item", "nope_container", "nope_tab"} {
		require.ErrorContains(t, err, `control "`+name+`" filters on`)
	}
	names := func(controls []*runtimev1.CanvasControl) []string {
		var res []string
		for _, c := range controls {
			res = append(res, c.Name)
		}
		return res
	}
	require.Equal(t, []string{"device"}, names(valid.Rows[0].Items[0].Controls))
	require.Equal(t, []string{"device"}, names(valid.Rows[1].Container.Controls))
	require.Equal(t, []string{"device"}, names(valid.Rows[2].TabGroup.Tabs[0].Controls))
	require.Empty(t, valid.Rows[2].TabGroup.Tabs[1].Controls)

	// Without a valid metrics view for every item, the canvas's dimensions aren't known, so filters aren't checked.
	_, err = ValidateControls(spec, components, map[string]*runtimev1.MetricsViewSpec{})
	require.NoError(t, err)
}
