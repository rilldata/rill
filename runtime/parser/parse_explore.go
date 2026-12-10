package parser

import (
	"errors"
	"fmt"
	"strings"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/metricsview/metricssql"
	"github.com/rilldata/rill/runtime/pkg/rilltime"
	"golang.org/x/exp/maps"
	"gopkg.in/yaml.v3"
)

type ExploreYAML struct {
	commonYAML            `yaml:",inline"` // Not accessed here, only setting it so we can use KnownFields for YAML parsing
	ExploreDefinitionYAML `yaml:",inline"`
	Title                 string              `yaml:"title"` // Deprecated: use display_name
	MetricsView           string              `yaml:"metrics_view"`
	Security              *SecurityPolicyYAML `yaml:"security"`
}

// ExploreDefinitionYAML contains the explore definition fields that are shared between
// standalone explore files (ExploreYAML) and the inline `explore:` block in a metrics view YAML.
// Fields added here automatically become available in both places;
// they are parsed and validated by parseExploreDefinition.
type ExploreDefinitionYAML struct {
	DisplayName          string                 `yaml:"display_name"`
	Description          string                 `yaml:"description"`
	Banner               string                 `yaml:"banner"`
	Dimensions           *FieldSelectorYAML     `yaml:"dimensions"`
	Measures             *FieldSelectorYAML     `yaml:"measures"`
	Theme                yaml.Node              `yaml:"theme"` // Name (string) or inline theme definition (map)
	TimeRanges           []ExploreTimeRangeYAML `yaml:"time_ranges"`
	TimeZones            []string               `yaml:"time_zones"` // Single time zone or list of time zones
	LockTimeZone         bool                   `yaml:"lock_time_zone"`
	AllowCustomTimeRange *bool                  `yaml:"allow_custom_time_range"`
	Defaults             *ExploreDefaultsYAML   `yaml:"defaults"`
	Filters              struct {
		Pinned       []string `yaml:"pinned"`
		Required     []string `yaml:"required"`
		SingleSelect []string `yaml:"single_select"`
	} `yaml:"filters"`
	Embeds struct {
		HidePivot bool `yaml:"hide_pivot"`
	} `yaml:"embeds"`
	AIPrompts []AIPromptYAML `yaml:"ai_prompts"`
}

// ExploreDefaultsYAML represents the `defaults` block of an explore definition.
type ExploreDefaultsYAML struct {
	Dimensions          *FieldSelectorYAML `yaml:"dimensions"`
	Measures            *FieldSelectorYAML `yaml:"measures"`
	TimeRange           string             `yaml:"time_range"`
	ComparisonMode      string             `yaml:"comparison_mode"`
	ComparisonDimension string             `yaml:"comparison_dimension"`
	Filters             yaml.Node          `yaml:"filters"` // Metrics SQL filter expression (string)
}

// ExploreTimeRangeYAML represents a time range in an ExploreYAML.
// It has a custom parser to support a mixed scalar and mapping structure.
// Example:
//
//	 time_ranges:
//		- P7D
//		- range: P30D
//		  comparison_offsets:
//		    - P30D
//		    - offset: P60D
//		      range: P90D
//
// The custom parsing is handled in UnmarshalYAML on this struct on an ExploreComparisonTimeRangeYAML.
type ExploreTimeRangeYAML struct {
	Range                string
	ComparisonTimeRanges []ExploreComparisonTimeRangeYAML
}

func (y *ExploreTimeRangeYAML) UnmarshalYAML(v *yaml.Node) error {
	if v == nil {
		return nil
	}
	switch v.Kind {
	case yaml.ScalarNode:
		y.Range = v.Value
	case yaml.MappingNode:
		tmp := &struct {
			Range             string                           `yaml:"range"`
			ComparisonOffsets []ExploreComparisonTimeRangeYAML `yaml:"comparison_offsets"`
		}{}
		err := v.Decode(tmp)
		if err != nil {
			return err
		}
		y.Range = tmp.Range
		y.ComparisonTimeRanges = tmp.ComparisonOffsets
	default:
		return fmt.Errorf("invalid time_range: should be a string or mapping, got %s", v.Tag)
	}
	return nil
}

// ExploreComparisonTimeRangeYAML is part of ExploreTimeRangeYAML. See its docstring.
type ExploreComparisonTimeRangeYAML struct {
	Offset string
	Range  string
}

func (y *ExploreComparisonTimeRangeYAML) UnmarshalYAML(v *yaml.Node) error {
	if v == nil {
		return nil
	}
	switch v.Kind {
	case yaml.ScalarNode:
		y.Offset = v.Value
	case yaml.MappingNode:
		tmp := &struct {
			Offset string `yaml:"offset"`
			Range  string `yaml:"range"`
		}{}
		err := v.Decode(tmp)
		if err != nil {
			return err
		}
		y.Offset = tmp.Offset
		y.Range = tmp.Range
	default:
		return fmt.Errorf("invalid comparison_offsets entry: should be a string or mapping, got %s", v.Tag)
	}
	return nil
}

var exploreComparisonModes = map[string]runtimev1.ExploreComparisonMode{
	"none":      runtimev1.ExploreComparisonMode_EXPLORE_COMPARISON_MODE_NONE,
	"time":      runtimev1.ExploreComparisonMode_EXPLORE_COMPARISON_MODE_TIME,
	"dimension": runtimev1.ExploreComparisonMode_EXPLORE_COMPARISON_MODE_DIMENSION,
}

func (p *Parser) parseExplore(node *Node) error {
	// Parse YAML
	tmp := &ExploreYAML{}
	err := p.decodeNodeYAML(node, true, tmp)
	if err != nil {
		return err
	}

	// Validate SQL or connector isn't set
	if node.SQL != "" {
		return fmt.Errorf("explores cannot have SQL")
	}
	if !node.ConnectorInferred && node.Connector != "" {
		return fmt.Errorf("explores cannot have a connector")
	}

	// Display name backwards compatibility
	if tmp.Title != "" && tmp.DisplayName == "" {
		tmp.DisplayName = tmp.Title
	}

	// Validate metrics_view
	if tmp.MetricsView == "" {
		return errors.New("metrics_view is required")
	}
	node.Refs = append(node.Refs, ResourceName{Kind: ResourceKindMetricsView, Name: tmp.MetricsView})

	// Parse and validate the fields shared with inline explore definitions
	def, err := p.parseExploreDefinition(&tmp.ExploreDefinitionYAML)
	if err != nil {
		return err
	}
	if def.themeName != "" && def.themeSpec == nil {
		node.Refs = append(node.Refs, ResourceName{Kind: ResourceKindTheme, Name: def.themeName})
	}

	// Build security rules
	rules, err := tmp.Security.Proto()
	if err != nil {
		return err
	}
	for _, rule := range rules {
		if rule.GetAccess() == nil {
			return fmt.Errorf("the 'explore' resource type only supports 'access' security rules")
		}
	}

	// Track explore
	r, err := p.insertResource(ResourceKindExplore, node.Name, node.Paths, node.Tags, node.Metadata, node.Refs...)
	if err != nil {
		return err
	}
	// NOTE: After calling insertResource, an error must not be returned. Any validation should be done before calling it.

	def.applyToSpec(r.ExploreSpec, &tmp.ExploreDefinitionYAML)
	if r.ExploreSpec.DisplayName == "" {
		r.ExploreSpec.DisplayName = ToDisplayName(node.Name)
	}
	r.ExploreSpec.MetricsView = tmp.MetricsView
	r.ExploreSpec.SecurityRules = rules

	return nil
}

// exploreDefinition holds validated values derived from an ExploreDefinitionYAML by parseExploreDefinition.
// It exists because validation must happen before insertResource while spec assignment happens after;
// applyToSpec performs the assignment.
type exploreDefinition struct {
	dimensions           []string
	dimensionsSelector   *runtimev1.FieldSelector
	measures             []string
	measuresSelector     *runtimev1.FieldSelector
	themeName            string
	themeSpec            *runtimev1.ThemeSpec
	timeRanges           []*runtimev1.ExploreTimeRange
	defaultPreset        *runtimev1.ExplorePreset
	allowCustomTimeRange bool
	aiPrompts            []*runtimev1.AIPrompt
	translationTemplates map[string]string
}

// parseExploreDefinition parses and validates the explore definition fields shared between
// standalone explores and inline explores in metrics views.
// It must be called before insertResource since it can return validation errors.
func (p *Parser) parseExploreDefinition(tmp *ExploreDefinitionYAML) (*exploreDefinition, error) {
	def := &exploreDefinition{}

	// Resolve the templates in the translatable fields with their defaults (this updates tmp in-place)
	var err error
	def.translationTemplates, err = resolveTranslationTemplates(&tmp.DisplayName, &tmp.Description)
	if err != nil {
		return nil, err
	}

	// Parse the dimensions and measures selectors
	var ok bool
	def.dimensions, ok = tmp.Dimensions.TryResolve()
	if name, ok := hasDuplicates(def.dimensions); ok {
		return nil, fmt.Errorf("duplicate field %q in dimensions", name)
	}
	if !ok {
		def.dimensionsSelector = tmp.Dimensions.Proto()
	}
	def.measures, ok = tmp.Measures.TryResolve()
	if name, ok := hasDuplicates(def.measures); ok {
		return nil, fmt.Errorf("duplicate field %q in measures", name)
	}
	if !ok {
		def.measuresSelector = tmp.Measures.Proto()
	}

	// Parse theme if present.
	// If it returns a themeSpec, the caller must insert it as a separate resource.
	themeName, themeSpec, err := p.parseThemeRef(&tmp.Theme)
	if err != nil {
		return nil, err
	}
	// Fallback to top-level theme from rill.yaml if no local theme or default theme is set
	if themeName == "" && themeSpec == nil && p.RillYAML != nil && p.RillYAML.Theme != "" {
		themeName = p.RillYAML.Theme
	}
	def.themeName = themeName
	def.themeSpec = themeSpec

	// Build and validate time ranges
	for _, tr := range tmp.TimeRanges {
		if _, err := rilltime.Parse(tr.Range, rilltime.ParseOptions{}); err != nil {
			return nil, fmt.Errorf("invalid time range %q: %w", tr.Range, err)
		}
		res := &runtimev1.ExploreTimeRange{Range: tr.Range}
		for _, ctr := range tr.ComparisonTimeRanges {
			err := rilltime.ParseCompatibility(ctr.Range, ctr.Offset)
			if err != nil {
				return nil, err
			}
			res.ComparisonTimeRanges = append(res.ComparisonTimeRanges, &runtimev1.ExploreComparisonTimeRange{
				Offset: ctr.Offset,
				Range:  ctr.Range,
			})
		}
		def.timeRanges = append(def.timeRanges, res)
	}

	// Validate time zones
	for _, tz := range tmp.TimeZones {
		_, err := time.LoadLocation(tz)
		if err != nil {
			return nil, err
		}
	}

	// Build and validate presets
	if tmp.Defaults != nil {
		if tmp.Defaults.TimeRange != "" {
			if _, err := rilltime.Parse(tmp.Defaults.TimeRange, rilltime.ParseOptions{}); err != nil {
				return nil, fmt.Errorf("invalid time range %q: %w", tmp.Defaults.TimeRange, err)
			}
		}

		mode := runtimev1.ExploreComparisonMode_EXPLORE_COMPARISON_MODE_NONE
		if tmp.Defaults.ComparisonMode != "" {
			var ok bool
			mode, ok = exploreComparisonModes[tmp.Defaults.ComparisonMode]
			if !ok {
				return nil, fmt.Errorf("invalid comparison mode %q (options: %s)", tmp.Defaults.ComparisonMode, strings.Join(maps.Keys(exploreComparisonModes), ", "))
			}
		}

		if tmp.Defaults.ComparisonDimension != "" && mode != runtimev1.ExploreComparisonMode_EXPLORE_COMPARISON_MODE_DIMENSION {
			return nil, errors.New("can only set comparison_dimension when comparison_mode is 'dimension'")
		}

		var presetDimensionsSelector *runtimev1.FieldSelector
		presetDimensions, ok := tmp.Defaults.Dimensions.TryResolve()
		if name, ok := hasDuplicates(presetDimensions); ok {
			return nil, fmt.Errorf("duplicate field %q in defaults.dimensions", name)
		}
		if !ok {
			presetDimensionsSelector = tmp.Defaults.Dimensions.Proto()
		}

		var presetMeasuresSelector *runtimev1.FieldSelector
		presetMeasures, ok := tmp.Defaults.Measures.TryResolve()
		if name, ok := hasDuplicates(presetMeasures); ok {
			return nil, fmt.Errorf("duplicate field %q in defaults.measures", name)
		}
		if !ok {
			presetMeasuresSelector = tmp.Defaults.Measures.Proto()
		}

		// Parse the default filter.
		// An explore has a single metrics view, so it takes one expression;
		// a canvas takes a map of expressions keyed by metrics view instead.
		// The fields it references are validated in the reconciler, when the explore's fields are known.
		var where *runtimev1.Expression
		if !tmp.Defaults.Filters.IsZero() {
			var filter string
			err := tmp.Defaults.Filters.Decode(&filter)
			if err != nil {
				return nil, errors.New(`invalid defaults.filters: must be a single Metrics SQL filter expression, for example "country = 'US'"`)
			}
			if filter != "" {
				expr, err := metricssql.ParseFilter(filter)
				if err != nil {
					return nil, fmt.Errorf("invalid filter expression in defaults: %w", err)
				}
				where = metricsview.ExpressionToProto(expr)
			}
		}

		var tr *string
		if tmp.Defaults.TimeRange != "" {
			tr = &tmp.Defaults.TimeRange
		}
		var compareDim *string
		if tmp.Defaults.ComparisonDimension != "" {
			compareDim = &tmp.Defaults.ComparisonDimension
		}
		def.defaultPreset = &runtimev1.ExplorePreset{
			Dimensions:          presetDimensions,
			DimensionsSelector:  presetDimensionsSelector,
			Measures:            presetMeasures,
			MeasuresSelector:    presetMeasuresSelector,
			Where:               where,
			TimeRange:           tr,
			ComparisonMode:      mode,
			ComparisonDimension: compareDim,
		}
	}

	// Set default for AllowCustomTimeRange to true if not provided
	def.allowCustomTimeRange = true
	if tmp.AllowCustomTimeRange != nil {
		def.allowCustomTimeRange = *tmp.AllowCustomTimeRange
	}

	// Validate the configured AI prompts
	def.aiPrompts, err = parseAIPrompts(tmp.AIPrompts)
	if err != nil {
		return nil, err
	}

	return def, nil
}

// applyToSpec assigns the parsed definition values to an ExploreSpec.
// It must only be called after the explore resource has been inserted.
func (d *exploreDefinition) applyToSpec(spec *runtimev1.ExploreSpec, tmp *ExploreDefinitionYAML) {
	spec.DisplayName = tmp.DisplayName
	spec.Description = tmp.Description
	spec.TranslationTemplates = d.translationTemplates
	spec.Banner = tmp.Banner
	spec.Dimensions = d.dimensions
	spec.DimensionsSelector = d.dimensionsSelector
	spec.Measures = d.measures
	spec.MeasuresSelector = d.measuresSelector
	spec.Theme = d.themeName
	spec.EmbeddedTheme = d.themeSpec
	spec.TimeRanges = d.timeRanges
	spec.TimeZones = tmp.TimeZones
	spec.DefaultPreset = d.defaultPreset
	spec.PinnedFilters = tmp.Filters.Pinned
	spec.RequiredFilters = tmp.Filters.Required
	spec.SingleSelectFilters = tmp.Filters.SingleSelect
	spec.EmbedsHidePivot = tmp.Embeds.HidePivot
	spec.LockTimeZone = tmp.LockTimeZone
	spec.AllowCustomTimeRange = d.allowCustomTimeRange
	spec.AiPrompts = d.aiPrompts
}

// parseThemeRef parses a theme from a YAML node.
// It accepts either a reference to a theme by name or an inline definition of a theme.
// It returns either a theme name or a theme spec, not both.
func (p *Parser) parseThemeRef(n *yaml.Node) (string, *runtimev1.ThemeSpec, error) {
	if n == nil || n.IsZero() {
		return "", nil, nil
	}

	switch n.Kind {
	case yaml.ScalarNode: // It's the name of an existing theme
		var name string
		err := n.Decode(&name)
		if err != nil {
			return "", nil, err
		}
		return name, nil, nil
	case yaml.MappingNode: // It's an inline definition of a new theme
		tmp := &ThemeYAML{}
		err := n.Decode(tmp)
		if err != nil {
			return "", nil, err
		}

		spec, err := p.parseThemeYAML(tmp)
		if err != nil {
			return "", nil, err
		}

		return "", spec, nil
	default:
		return "", nil, fmt.Errorf("invalid theme: should be a string or mapping, got %s", n.Tag)
	}
}

func hasDuplicates(names []string) (string, bool) {
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if _, ok := seen[name]; ok {
			return name, true
		}
		seen[name] = struct{}{}
	}
	return "", false
}
