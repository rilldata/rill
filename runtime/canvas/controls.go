package canvas

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"google.golang.org/protobuf/proto"
)

// Kinds of canvas controls.
// A property control lets viewers pick the fields of one renderer property of the item it is declared on.
// Filter and time controls are declared on an item, a container or a tab, and apply to every item there.
const (
	ControlKindProperty  = "property"
	ControlKindFilter    = "filter"
	ControlKindTimeRange = "time_range"
	ControlKindTimeGrain = "time_grain"
)

// ControlTargetKey identifies what a control changes.
// Two controls of one level with the same key would compete, so a level declares at most one of them.
// An item's own control wins over one of its container or tab with the same key; the frontend applies that,
// see web-common/src/features/canvas/controls/controls.ts.
func ControlTargetKey(c *runtimev1.CanvasControl) string {
	return c.Kind + ":" + c.Target
}

// ValidateControls checks the controls of a canvas against its items, components and metrics views.
// A property control fails when the item doesn't set its property, when it doesn't match the property (one field or a list),
// when its chart axis shows several measures, when its options leave out a field the item shows by default,
// or when an option doesn't work in the item.
// A filter control fails when none of the canvas's metrics views has its dimension,
// or when it excludes its default values on a dimension under `filters.single_select`, whose filter holds one included value.
// An item's ignore_controls is not checked: a name that matches no control of its container or tab is ignored,
// so moving an item out of a container, or removing a control, never breaks the canvas.
//
// It returns the spec without the controls that fail, so a broken control doesn't take down a canvas that works without it,
// and an error describing every problem found; when there are none, it returns the spec as is.
// components maps component names to their specs, and metricsViews maps metrics view names to their valid specs;
// items whose component or metrics view is missing are skipped, since they are reported elsewhere.
func ValidateControls(spec *runtimev1.CanvasSpec, components map[string]*runtimev1.ComponentSpec, metricsViews map[string]*runtimev1.MetricsViewSpec) (*runtimev1.CanvasSpec, error) {
	var errs []error
	invalid := make(map[*runtimev1.CanvasControl]bool)
	fail := func(c *runtimev1.CanvasControl, err error) {
		invalid[c] = true
		errs = append(errs, err)
	}

	// The dimensions of the canvas are only known when every item's metrics view is valid.
	knownDimensions := true
	walkControlLevels(spec, func(_ *[]*runtimev1.CanvasControl, items []*runtimev1.CanvasItem) {
		for _, item := range items {
			comp := components[item.Component]
			if comp == nil || comp.RendererProperties == nil {
				knownDimensions = false
				continue
			}
			mvName := comp.RendererProperties.Fields["metrics_view"].GetStringValue()
			knownDimensions = knownDimensions && (mvName == "" || metricsViews[mvName] != nil)
		}
	})
	validateFilters := func(controls []*runtimev1.CanvasControl) {
		for _, c := range controls {
			if c.Kind != ControlKindFilter {
				continue
			}
			// A control on a single-select dimension holds one included value, so it can't exclude its defaults;
			// the frontend drops them, since including them would show the opposite (see followSingleSelect in controls.ts).
			if c.Exclude && slices.Contains(spec.SingleSelectFilters, c.Target) {
				fail(c, fmt.Errorf("control %q excludes its default values, but %q is listed under `filters.single_select`, so the control holds one included value: remove `exclude`, or remove %q from `filters.single_select`", c.Name, c.Target, c.Target))
				continue
			}
			if !knownDimensions {
				continue
			}
			found := false
			for _, mv := range metricsViews {
				found = found || metricsViewHasDimension(mv, c.Target)
			}
			if !found {
				fail(c, fmt.Errorf("control %q filters on %q, which is not a dimension of any metrics view of the canvas", c.Name, c.Target))
			}
		}
	}

	walkControlLevels(spec, func(enclosing *[]*runtimev1.CanvasControl, items []*runtimev1.CanvasItem) {
		if enclosing != nil {
			validateFilters(*enclosing)
		}
		for _, item := range items {
			validateFilters(item.Controls)
			validatePropertyControls(item, components, metricsViews, fail)
		}
	})

	if len(invalid) == 0 {
		return spec, errors.Join(errs...)
	}

	// The copy has the same lists of controls in the same order.
	res := proto.Clone(spec).(*runtimev1.CanvasSpec)
	original := controlLists(spec)
	for i, list := range controlLists(res) {
		var kept []*runtimev1.CanvasControl
		for j, c := range *list {
			if !invalid[(*original[i])[j]] {
				kept = append(kept, c)
			}
		}
		*list = kept
	}
	return res, errors.Join(errs...)
}

// walkControlLevels calls fn for the items that share an enclosing level, in document order:
// the items of each container and tab with a pointer to its controls, and the items of each top-level row with nil.
// Containers and tabs only hold plain rows, and tab groups don't declare controls.
func walkControlLevels(spec *runtimev1.CanvasSpec, fn func(enclosing *[]*runtimev1.CanvasControl, items []*runtimev1.CanvasItem)) {
	itemsOf := func(rows []*runtimev1.CanvasRow) []*runtimev1.CanvasItem {
		var items []*runtimev1.CanvasItem
		for _, row := range rows {
			items = append(items, row.Items...)
		}
		return items
	}
	for _, row := range spec.Rows {
		switch {
		case row.GetTabGroup() != nil:
			for _, tab := range row.TabGroup.Tabs {
				fn(&tab.Controls, itemsOf(tab.Rows))
			}
		case row.GetContainer() != nil:
			fn(&row.Container.Controls, itemsOf(row.Container.Rows))
		default:
			fn(nil, row.Items)
		}
	}
}

// controlLists returns every list of controls in the spec, in document order.
func controlLists(spec *runtimev1.CanvasSpec) []*[]*runtimev1.CanvasControl {
	var lists []*[]*runtimev1.CanvasControl
	walkControlLevels(spec, func(enclosing *[]*runtimev1.CanvasControl, items []*runtimev1.CanvasItem) {
		if enclosing != nil {
			lists = append(lists, enclosing)
		}
		for _, item := range items {
			lists = append(lists, &item.Controls)
		}
	})
	return lists
}

// validatePropertyControls checks an item's property controls against its component, and calls fail for each one that doesn't work in it.
// Items whose component or metrics view is missing are skipped.
func validatePropertyControls(item *runtimev1.CanvasItem, components map[string]*runtimev1.ComponentSpec, metricsViews map[string]*runtimev1.MetricsViewSpec, fail func(c *runtimev1.CanvasControl, err error)) {
	comp := components[item.Component]
	if comp == nil || comp.RendererProperties == nil || !slices.ContainsFunc(item.Controls, func(c *runtimev1.CanvasControl) bool { return c.Kind == ControlKindProperty }) {
		return
	}
	props := comp.RendererProperties.AsMap()
	mvName, _ := props["metrics_view"].(string)
	mv := metricsViews[mvName]
	if mv == nil {
		return
	}
	// Adhoc measures the item defines are fields like the metrics view's own; an invalid definition is reported with the component.
	adhoc, _ := ephemeralMeasureNames(props, mvName, mv)

	itemName := cmp.Or(item.Name, item.Component)
controls:
	for _, c := range item.Controls {
		if c.Kind != ControlKindProperty {
			continue
		}
		path := strings.Split(c.Target, ".")

		// The control must name a property the item sets, since its default is the item's own value.
		var cur any = props
		for _, key := range path {
			m, _ := cur.(map[string]any)
			cur = m[key]
		}
		if cur == nil {
			fail(c, fmt.Errorf("control %q: item %q doesn't set %q", c.Name, itemName, c.Target))
			continue
		}

		// A chart axis with several measures draws its `fields`, so picking its one `field` would change nothing.
		if n := len(path); n > 1 && path[n-1] == "field" {
			var axis any = props
			for _, key := range path[:n-1] {
				m, _ := axis.(map[string]any)
				axis = m[key]
			}
			if m, _ := axis.(map[string]any); m != nil {
				if fields, _ := m["fields"].([]any); len(fields) > 0 {
					fail(c, fmt.Errorf("control %q: %q of item %q shows several measures (`fields`), so viewers can't pick its one field", c.Name, strings.Join(path[:n-1], "."), itemName))
					continue
				}
			}
		}

		// Viewers pick several fields for a list and one for a single field.
		shown, isList := cur.([]any)
		if isList && !c.Multiple {
			fail(c, fmt.Errorf("control %q: %q of item %q is a list of fields, so the control needs `multiple: true`", c.Name, c.Target, itemName))
			continue
		} else if !isList && c.Multiple {
			fail(c, fmt.Errorf("control %q: %q of item %q holds one field, so the control can't be `multiple`", c.Name, c.Target, itemName))
			continue
		}
		if !isList {
			shown = []any{cur}
		}

		// The options must include the fields the item shows by default (names, or objects with a name), so viewers can go back to them.
		var shownNames []string
		for _, entry := range shown {
			if m, ok := entry.(map[string]any); ok {
				entry = m["name"]
			}
			field, ok := entry.(string)
			if !ok {
				continue
			}
			if !slices.Contains(c.Options, field) {
				fail(c, fmt.Errorf("control %q: 'options' must include %q, which item %q shows by default", c.Name, field, itemName))
				continue controls
			}
			shownNames = append(shownNames, field)
		}

		// Each option must be a field of the item's metrics view that the item accepts in the property.
		// An option of a list is checked next to the fields the item shows, since other properties can depend on those, like a table's sort column.
		for _, opt := range c.Options {
			if !metricsViewHasMeasure(mv, opt) && !adhoc[opt] && !metricsViewHasDimension(mv, opt) && !isEncodedTimeDimension(mv, opt) {
				fail(c, fmt.Errorf("control %q option %q is not a measure or dimension of metrics view %q (item %q)", c.Name, opt, mvName, itemName))
				break
			}
			var value any = opt
			if c.Multiple {
				if slices.Contains(shownNames, opt) {
					continue
				}
				value = append(slices.Clone(shown), opt)
			}
			if err := ValidateRendererProperties(comp.Renderer, setControlProperty(props, path, value), metricsViews, false); err != nil {
				fail(c, fmt.Errorf("control %q option %q doesn't work in item %q: %w", c.Name, opt, itemName, err))
				break
			}
		}
	}
}

// setControlProperty returns a copy of the renderer properties with the property at the path set to the value.
// It copies the maps along the path, matching the frontend's setPath.
func setControlProperty(props map[string]any, path []string, value any) map[string]any {
	out := make(map[string]any, len(props)+1)
	for key, child := range props {
		out[key] = child
	}
	if len(path) == 1 {
		out[path[0]] = value
	} else {
		child, _ := props[path[0]].(map[string]any)
		out[path[0]] = setControlProperty(child, path[1:], value)
	}
	return out
}
