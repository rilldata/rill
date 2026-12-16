package semanticimport

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/rilldata/rill/runtime/pkg/ossie"
)

// The `RILL` vendor extension carries Rill settings that Ossie cannot express, as written by `rill semantic export ossie`.
// Its data has a version key `_v`, which must be 1, and metrics view properties at the level of the element it is on:
// top-level properties on a dataset, dimension properties on a field, and measure properties on a metric.
// A dataset's extension can also list complete `dimensions` and `measures` to add.
// Only the properties listed here are applied; others are reported.
// Security policies and properties that read other tables (`annotations`, `rollups`, and the cache's `key_sql` query) are never applied.
// Lookup dimensions are accepted in complete dimension definitions, with a lookup table that must be a plain table reference.
var (
	rillViewKeys = []string{
		"available_time_ranges", "available_time_zones", "base_time_grain", "base_time_zone", "data_time_range",
		"default_comparison", "default_dimensions", "default_measures", "default_theme", "default_time_range", "explore",
		"first_day_of_week", "first_month_of_year", "max_query_time_range", "query_attributes", "smallest_time_grain",
		"tag_order", "tags", "time_grains", "watermark",
	}
	rillDimensionKeys = []string{"smallest_time_grain", "unnest", "uri"}
	rillLookupKeys    = []string{"lookup_default_expression", "lookup_group_by_key", "lookup_key_column", "lookup_table", "lookup_value_column"}
	rillMeasureKeys   = []string{"exact_expression", "format_d3", "format_d3_locale", "format_preset", "per", "treat_nulls_as", "valid_percent_of_total", "window"}
)

// rillExtension returns the data of an element's RILL extension without its version key, or nil if there is none.
func (c *converter) rillExtension(issues *[]ossie.Issue, path string, exts []ossie.NonportableExtension) map[string]any {
	for _, e := range exts {
		if !strings.EqualFold(e.VendorName, ossie.VendorRill) {
			continue
		}
		switch v := e.Data["_v"].(type) {
		case float64:
			if v == 1 {
				res := maps.Clone(e.Data)
				delete(res, "_v")
				return res
			}
		case int:
			if v == 1 {
				res := maps.Clone(e.Data)
				delete(res, "_v")
				return res
			}
		}
		if issues == nil {
			return nil
		}
		*issues = append(*issues, ossie.Issue{
			Code:     ossie.CodeExtensionUnreadable,
			Severity: ossie.SeverityWarning,
			Path:     path,
			Action:   ossie.ActionLost,
			Message:  fmt.Sprintf("the RILL extension has version %v; only version 1 is supported, so it is not applied", e.Data["_v"]),
		})
		return nil
	}
	return nil
}

// applyRillExtension applies a dataset's RILL extension to its metrics view.
func (c *converter) applyRillExtension(ds *dataset) {
	if ds.view == nil {
		return
	}
	ext := c.rillExtension(&ds.issues, ds.path, ds.src.NonportableExtensions)
	for _, k := range slices.Sorted(maps.Keys(ext)) {
		v := ext[k]
		var ok bool
		switch k {
		case "display_name":
			ok = setString(&ds.view.DisplayName, v)
		case "description":
			ok = setString(&ds.view.Description, v)
		case "ai_instructions":
			ok = setString(&ds.view.AIInstructions, v)
		case "timeseries":
			ok = setString(&ds.view.TimeDimension, v)
		case "connector":
			_, ok = v.(string) // Applied when the dataset is added
		case "cache":
			settings, isMap := v.(map[string]any)
			ok = isMap
			cache := make(map[string]any)
			for _, sk := range slices.Sorted(maps.Keys(settings)) {
				if sk == "enabled" || sk == "key_ttl" {
					cache[sk] = settings[sk]
				} else {
					ds.issues = append(ds.issues, extensionKeyIssue(ds.path, "cache."+sk))
				}
			}
			if len(cache) > 0 {
				if ds.view.Extra == nil {
					ds.view.Extra = make(map[string]any)
				}
				ds.view.Extra["cache"] = cache
			}
		case "dimensions", "measures":
			items, isList := v.([]any)
			ok = isList
			for _, item := range items {
				if k == "dimensions" {
					c.appendDimension(ds, item)
				} else {
					c.appendMeasure(ds, item)
				}
			}
		default:
			if ok = slices.Contains(rillViewKeys, k); ok {
				if ds.view.Extra == nil {
					ds.view.Extra = make(map[string]any)
				}
				ds.view.Extra[k] = v
			}
		}
		if !ok {
			ds.issues = append(ds.issues, extensionKeyIssue(ds.path, k))
		}
	}
}

// appendDimension adds a complete dimension definition from a dataset's RILL extension.
func (c *converter) appendDimension(ds *dataset, item any) {
	def, _ := item.(map[string]any)
	name, _ := def["name"].(string)
	if name == "" {
		ds.issues = append(ds.issues, extensionKeyIssue(ds.path, "dimensions"))
		return
	}
	if ds.names[strings.ToLower(name)] {
		ds.issues = append(ds.issues, extensionConflictIssue(ds.path, "dimension", name))
		return
	}
	dim := &Dimension{Name: name}
	_ = setString(&dim.Column, def["column"])
	_ = setString(&dim.Expression, def["expression"])
	if (dim.Column == "") == (dim.Expression == "") {
		ds.issues = append(ds.issues, extensionKeyIssue(ds.path, "dimensions"))
		return
	}
	for _, k := range slices.Sorted(maps.Keys(def)) {
		switch {
		case k == "name" || k == "column" || k == "expression":
		case slices.Contains(rillLookupKeys, k):
			if k == "lookup_table" {
				table, _ := def[k].(string)
				if _, err := ossie.SplitSource(table); err != nil {
					ds.issues = append(ds.issues, ossie.Issue{
						Code:     ossie.CodeMetadataNotApplied,
						Severity: ossie.SeverityWarning,
						Path:     ds.path,
						Action:   ossie.ActionLost,
						Message:  fmt.Sprintf("the RILL extension's dimension %q is not added: its lookup table %q is not a table reference", name, truncate(table, 80)),
					})
					return
				}
			}
			if dim.Extra == nil {
				dim.Extra = make(map[string]any)
			}
			dim.Extra[k] = def[k]
		case !setDimensionKey(dim, k, def[k]):
			ds.issues = append(ds.issues, extensionKeyIssue(ds.path, "dimensions."+k))
		}
	}
	ds.names.claim(name)
	ds.view.Dimensions = append(ds.view.Dimensions, dim)
	ds.issues = append(ds.issues, ossie.Issue{
		Code:     ossie.CodeMapped,
		Severity: ossie.SeverityInfo,
		Path:     ds.path,
		Action:   ossie.ActionKept,
		Message:  fmt.Sprintf("dimension %q from the RILL extension", name),
	})
}

// appendMeasure adds a complete measure definition from a dataset's RILL extension.
func (c *converter) appendMeasure(ds *dataset, item any) {
	def, _ := item.(map[string]any)
	name, _ := def["name"].(string)
	if name == "" {
		ds.issues = append(ds.issues, extensionKeyIssue(ds.path, "measures"))
		return
	}
	if ds.names[strings.ToLower(name)] {
		ds.issues = append(ds.issues, extensionConflictIssue(ds.path, "measure", name))
		return
	}
	m := &Measure{Name: name}
	if !setString(&m.Expression, def["expression"]) || m.Expression == "" {
		ds.issues = append(ds.issues, extensionKeyIssue(ds.path, "measures"))
		return
	}
	for _, k := range slices.Sorted(maps.Keys(def)) {
		if k != "expression" && !setMeasureKey(m, k, def[k]) {
			ds.issues = append(ds.issues, extensionKeyIssue(ds.path, "measures."+k))
		}
	}
	ds.names.claim(name)
	ds.view.Measures = append(ds.view.Measures, m)
	ds.issues = append(ds.issues, ossie.Issue{
		Code:     ossie.CodeMapped,
		Severity: ossie.SeverityInfo,
		Path:     ds.path,
		Action:   ossie.ActionKept,
		Message:  fmt.Sprintf("measure %q from the RILL extension", name),
	})
}

// applyExtensionKeys applies the properties of a field's or metric's RILL extension to its dimension or measure.
func (c *converter) applyExtensionKeys(issues *[]ossie.Issue, path string, ext map[string]any, m *Measure, d *Dimension) {
	for _, k := range slices.Sorted(maps.Keys(ext)) {
		var ok bool
		if m != nil {
			ok = setMeasureKey(m, k, ext[k])
		} else {
			ok = setDimensionKey(d, k, ext[k])
		}
		if !ok {
			*issues = append(*issues, extensionKeyIssue(path, k))
		}
	}
}

// setDimensionKey sets a dimension property from a RILL extension. It returns false if the property is not supported.
func setDimensionKey(d *Dimension, k string, v any) bool {
	switch k {
	case "display_name":
		return setString(&d.DisplayName, v)
	case "description":
		return setString(&d.Description, v)
	case "type":
		return setString(&d.Type, v)
	case "tags":
		return setStrings(&d.Tags, v)
	}
	if !slices.Contains(rillDimensionKeys, k) {
		return false
	}
	if d.Extra == nil {
		d.Extra = make(map[string]any)
	}
	d.Extra[k] = v
	return true
}

// setMeasureKey sets a measure property from a RILL extension. It returns false if the property is not supported.
func setMeasureKey(m *Measure, k string, v any) bool {
	switch k {
	case "name":
		return true // Applied when the measure is named
	case "display_name":
		return setString(&m.DisplayName, v)
	case "description":
		return setString(&m.Description, v)
	case "type":
		return setString(&m.Type, v)
	case "requires":
		// Selectors can be maps with a time grain, which only the parser understands, so those are written as they are.
		if setStrings(&m.Requires, v) {
			delete(m.Extra, "requires")
			return true
		}
		m.Requires = nil
		if m.Extra == nil {
			m.Extra = make(map[string]any)
		}
		m.Extra["requires"] = v
		return true
	case "lower_is_better":
		b, ok := v.(bool)
		m.LowerIsBetter = m.LowerIsBetter || b
		return ok
	case "tags":
		return setStrings(&m.Tags, v)
	}
	if !slices.Contains(rillMeasureKeys, k) {
		return false
	}
	if m.Extra == nil {
		m.Extra = make(map[string]any)
	}
	m.Extra[k] = v
	return true
}

func setString(dst *string, v any) bool {
	s, ok := v.(string)
	if ok {
		*dst = s
	}
	return ok
}

func setStrings(dst *[]string, v any) bool {
	items, ok := v.([]any)
	if !ok {
		return false
	}
	res := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			return false
		}
		res = append(res, s)
	}
	*dst = res
	return true
}

func extensionKeyIssue(path, key string) ossie.Issue {
	return ossie.Issue{
		Code:     ossie.CodeMetadataNotApplied,
		Severity: ossie.SeverityWarning,
		Path:     path,
		Action:   ossie.ActionLost,
		Message:  fmt.Sprintf("RILL extension property %q is not supported here, or has the wrong type, so it is not applied", key),
	}
}

func extensionConflictIssue(path, kind, name string) ossie.Issue {
	return ossie.Issue{
		Code:     ossie.CodeNameConflict,
		Severity: ossie.SeverityWarning,
		Path:     path,
		Action:   ossie.ActionLost,
		Message:  fmt.Sprintf("the %s %q from the RILL extension is not added because the name is already used", kind, name),
	}
}
