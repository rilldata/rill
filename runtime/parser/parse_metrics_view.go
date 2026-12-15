package parser

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/pkg/duration"
	"github.com/rilldata/rill/runtime/pkg/rilltime"
	"github.com/rilldata/rill/runtime/pkg/timeutil"
	"google.golang.org/protobuf/types/known/structpb"
	"gopkg.in/yaml.v3"

	// Load IANA time zone data
	_ "time/tzdata"
)

// MetricsViewYAML is the raw structure of a MetricsView resource defined in YAML
type MetricsViewYAML struct {
	commonYAML        `yaml:",inline"` // Not accessed here, only setting it so we can use KnownFields for YAML parsing
	Parent            string           `yaml:"parent"` // Parent metrics view, if any
	DisplayName       string           `yaml:"display_name"`
	Title             string           `yaml:"title"` // Deprecated: use display_name
	Description       string           `yaml:"description"`
	AIInstructions    string           `yaml:"ai_instructions"`
	Model             string           `yaml:"model"`
	Database          string           `yaml:"database"`
	DatabaseSchema    string           `yaml:"database_schema"`
	Table             string           `yaml:"table"`
	TimeDimension     string           `yaml:"timeseries"`
	Watermark         string           `yaml:"watermark"`
	SmallestTimeGrain string           `yaml:"smallest_time_grain"`
	TimeGrains        []string         `yaml:"time_grains"`
	BaseTimeGrain     string           `yaml:"base_time_grain"`
	BaseTimeZone      string           `yaml:"base_time_zone"`
	FirstDayOfWeek    uint32           `yaml:"first_day_of_week"`
	FirstMonthOfYear  uint32           `yaml:"first_month_of_year"`
	MaxQueryTimeRange string           `yaml:"max_query_time_range"`
	Dimensions        []*struct {
		Name                    string
		DisplayName             string `yaml:"display_name"`
		Label                   string // Deprecated: use display_name
		Description             string
		Type                    string
		Column                  string
		Expression              string
		Property                string // For backwards compatibility
		Ignore                  bool   `yaml:"ignore"` // Deprecated
		Unnest                  bool
		FilterScope             string `yaml:"filter_scope"`
		URI                     string
		LookupTable             string `yaml:"lookup_table"`
		LookupKeyColumn         string `yaml:"lookup_key_column"`
		LookupValueColumn       string `yaml:"lookup_value_column"`
		LookupDefaultExpression string `yaml:"lookup_default_expression"`
		LookupGroupByKey        *bool  `yaml:"lookup_group_by_key"`
		SmallestTimeGrain       string `yaml:"smallest_time_grain"`
		Tags                    []string
	}
	Measures []*struct {
		Name                string
		DisplayName         string `yaml:"display_name"`
		Label               string // Deprecated: use display_name
		Description         string
		Type                string
		Expression          string
		ExactExpression     string `yaml:"exact_expression"`
		Window              *MetricsViewMeasureWindow
		Per                 MetricsViewFieldSelectorsYAML
		Requires            MetricsViewFieldSelectorsYAML
		FormatPreset        string         `yaml:"format_preset"`
		FormatD3            string         `yaml:"format_d3"`
		FormatD3Locale      map[string]any `yaml:"format_d3_locale"`
		Ignore              bool           `yaml:"ignore"` // Deprecated
		ValidPercentOfTotal bool           `yaml:"valid_percent_of_total"`
		TreatNullsAs        string         `yaml:"treat_nulls_as"`
		LowerIsBetter       bool           `yaml:"lower_is_better"`
		Tags                []string
	}
	TagOrder         []string           `yaml:"tag_order"`
	ParentDimensions *FieldSelectorYAML `yaml:"parent_dimensions"` // used when Parent is set
	ParentMeasures   *FieldSelectorYAML `yaml:"parent_measures"`   // used when Parent is set
	Annotations      []*struct {
		Name           string             `yaml:"name"`
		Model          string             `yaml:"model"`
		Database       string             `yaml:"database"`
		DatabaseSchema string             `yaml:"database_schema"`
		Table          string             `yaml:"table"`
		Connector      string             `yaml:"connector"`
		Measures       *FieldSelectorYAML `yaml:"measures"`
	} `yaml:"annotations"`
	Rollups []*struct {
		Model          string             `yaml:"model"`
		Database       string             `yaml:"database"`
		DatabaseSchema string             `yaml:"database_schema"`
		TimeGrain      string             `yaml:"time_grain"`
		TimeZone       string             `yaml:"time_zone"`
		Dimensions     *FieldSelectorYAML `yaml:"dimensions"`
		Measures       *FieldSelectorYAML `yaml:"measures"`
		DataTimeRange  string             `yaml:"data_time_range"`
	} `yaml:"rollups"`
	DataTimeRange   string `yaml:"data_time_range"`
	Security        *SecurityPolicyYAML
	QueryAttributes map[string]string `yaml:"query_attributes"`
	Cache           struct {
		Enabled       *bool  `yaml:"enabled"`
		KeySQL        string `yaml:"key_sql"`
		KeyTTL        string `yaml:"key_ttl"`
		TimestampsTTL string `yaml:"timestamps_ttl"` // fallback TTL for timestamp caching when MV-level cache is disabled; defaults to 5m
	} `yaml:"cache"`
	Explore *struct {
		ExploreDefinitionYAML `yaml:",inline"`
		Skip                  bool   `yaml:"skip"`
		Name                  string `yaml:"name"` // Name of the explore, defaults to the metrics view name
	} `yaml:"explore"`

	// DEPRECATED FIELDS
	DefaultTimeRange   string   `yaml:"default_time_range"`
	AvailableTimeZones []string `yaml:"available_time_zones"`
	DefaultTheme       string   `yaml:"default_theme"`
	DefaultDimensions  []string `yaml:"default_dimensions"`
	DefaultMeasures    []string `yaml:"default_measures"`
	DefaultComparison  struct {
		Mode      string `yaml:"mode"`
		Dimension string `yaml:"dimension"`
	} `yaml:"default_comparison"`
	AvailableTimeRanges []ExploreTimeRangeYAML `yaml:"available_time_ranges"`
}

type MetricsViewFieldSelectorYAML struct {
	Name       string
	TimeGrain  runtimev1.TimeGrain // Only for time dimensions
	Descending bool                // Only for sorting
}

func (f *MetricsViewFieldSelectorYAML) UnmarshalYAML(v *yaml.Node) error {
	if v == nil {
		return nil
	}

	switch v.Kind {
	case yaml.ScalarNode:
		f.Name = v.Value
	case yaml.MappingNode:
		// avoid infinite loop by using a separate struct
		tmp := &struct {
			Name      string
			TimeGrain string `yaml:"time_grain"`
		}{}
		err := v.Decode(tmp)
		if err != nil {
			return err
		}

		tg, err := parseStandardTimeGrain(tmp.TimeGrain)
		if err != nil {
			return fmt.Errorf(`invalid "time_grain": %w`, err)
		}

		f.Name = tmp.Name
		f.TimeGrain = tg
	default:
		return fmt.Errorf("field reference should be either a string or an object")
	}

	return nil
}

type MetricsViewFieldSelectorsYAML []MetricsViewFieldSelectorYAML

func (f *MetricsViewFieldSelectorsYAML) UnmarshalYAML(v *yaml.Node) error {
	if v == nil {
		return nil
	}

	switch v.Kind {
	case yaml.ScalarNode:
		*f = []MetricsViewFieldSelectorYAML{{Name: v.Value}}
	case yaml.SequenceNode:
		res := make([]MetricsViewFieldSelectorYAML, len(v.Content))
		for i, n := range v.Content {
			var tmp MetricsViewFieldSelectorYAML
			err := n.Decode(&tmp)
			if err != nil {
				return err
			}
			res[i] = tmp
		}
		*f = res
	default:
		return fmt.Errorf("field references should be a name or a list")
	}

	return nil
}

type MetricsViewMeasureWindow struct {
	Partition bool
	Order     []MetricsViewFieldSelectorYAML
	OrderTime bool // Preset for ordering by only the time dimension
	Frame     string
}

func (f *MetricsViewMeasureWindow) UnmarshalYAML(v *yaml.Node) error {
	if v == nil {
		return nil
	}

	switch v.Kind {
	case yaml.ScalarNode:
		switch strings.ToLower(v.Value) {
		case "time", "true":
			f.Partition = true
			f.OrderTime = true
		case "all":
			f.Partition = false
		default:
			return fmt.Errorf(`invalid window type %q`, v.Value)
		}
	case yaml.MappingNode:
		// Avoid infinite loop by using a separate struct
		tmp := &struct {
			Partition *bool
			Order     *MetricsViewFieldSelectorsYAML
			Frame     string
		}{}
		err := v.Decode(tmp)
		if err != nil {
			return err
		}

		// Let partition default to true
		f.Partition = true
		if tmp.Partition != nil {
			f.Partition = *tmp.Partition
		}

		if tmp.Order != nil {
			f.Order = *tmp.Order
		} else {
			// If order is not specified, default to ordering by time if it's a partitioned window
			f.OrderTime = f.Partition
		}

		f.Frame = tmp.Frame
	default:
		return fmt.Errorf("measure window should be either a string or an object")
	}

	return nil
}

var comparisonModesMap = map[string]runtimev1.ExploreComparisonMode{
	"":          runtimev1.ExploreComparisonMode_EXPLORE_COMPARISON_MODE_UNSPECIFIED,
	"none":      runtimev1.ExploreComparisonMode_EXPLORE_COMPARISON_MODE_NONE,
	"time":      runtimev1.ExploreComparisonMode_EXPLORE_COMPARISON_MODE_TIME,
	"dimension": runtimev1.ExploreComparisonMode_EXPLORE_COMPARISON_MODE_DIMENSION,
}

var validComparisonModes = []string{"none", "time", "dimension"}

const (
	nameIsMeasure   uint8 = 1
	nameIsDimension uint8 = 2
)

// parseMetricsView parses a metrics view definition and adds the resulting resource to p.Resources.
func (p *Parser) parseMetricsView(node *Node) error {
	// Parse YAML
	tmp := &MetricsViewYAML{}
	err := p.decodeNodeYAML(node, true, tmp)
	if err != nil {
		return err
	}

	// Backwards compatibility
	if tmp.Title != "" && tmp.DisplayName == "" {
		tmp.DisplayName = tmp.Title
	}

	translationTemplates, err := resolveTranslationTemplates(&tmp.DisplayName, &tmp.Description)
	if err != nil {
		return err
	}

	if tmp.Table != "" && tmp.Model != "" {
		return fmt.Errorf(`cannot set both the "model" field and the "table" field`)
	}
	if tmp.Table == "" && tmp.Model == "" && tmp.Parent == "" {
		return fmt.Errorf(`must set a value for either the "model", "table" or "parent" field`)
	}

	smallestTimeGrain, err := parseStandardTimeGrain(tmp.SmallestTimeGrain)
	if err != nil {
		return fmt.Errorf(`invalid "smallest_time_grain": %w`, err)
	}
	if smallestTimeGrain != runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED && timeutil.TimeGrainFromAPI(smallestTimeGrain).Compare(timeutil.TimeGrainSecond) < 0 {
		return errors.New(`"smallest_time_grain" must be at least "second"`)
	}

	timeGrains, err := parseTimeGrains(tmp.TimeGrains, smallestTimeGrain)
	if err != nil {
		return err
	}

	baseTimeGrain, err := parseStandardTimeGrain(tmp.BaseTimeGrain)
	if err != nil {
		return fmt.Errorf(`invalid "base_time_grain": %w`, err)
	}
	if baseTimeGrain != runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED && tmp.TimeDimension == "" {
		return errors.New(`"base_time_grain" requires a "timeseries" to be defined`)
	}
	if tmp.BaseTimeZone != "" {
		if baseTimeGrain == runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED {
			return errors.New(`"base_time_zone" requires "base_time_grain" to be set`)
		}
		if _, err := time.LoadLocation(tmp.BaseTimeZone); err != nil {
			return fmt.Errorf(`invalid "base_time_zone" %q: %w`, tmp.BaseTimeZone, err)
		}
	}

	if tmp.DefaultTimeRange != "" {
		_, err := rilltime.Parse(tmp.DefaultTimeRange, rilltime.ParseOptions{})
		if err != nil {
			return fmt.Errorf(`invalid "default_time_range": %w`, err)
		}
	}

	if tmp.DataTimeRange != "" {
		if err := validateDataTimeRange(tmp.DataTimeRange); err != nil {
			return fmt.Errorf(`invalid "data_time_range": %w`, err)
		}
	}

	for _, tz := range tmp.AvailableTimeZones {
		_, err := time.LoadLocation(tz)
		if err != nil {
			return err
		}
	}

	if err := validateQueryAttributes(tmp.QueryAttributes); err != nil {
		return fmt.Errorf("invalid query_attributes: %w", err)
	}

	// A derived metrics view's dimensions and measures only override the presentation of its parent's fields.
	// They skip the field parsing below, and the executor merges them over the parent's fields.
	var dimensionOverrides []*runtimev1.MetricsViewSpec_Dimension
	var measureOverrides []*runtimev1.MetricsViewSpec_Measure
	if tmp.Parent != "" {
		dimensionOverrides, measureOverrides, err = p.parseMetricsViewOverrides(node, tmp)
		if err != nil {
			return err
		}
		tmp.Dimensions = nil
		tmp.Measures = nil

		if tmp.Database != "" || tmp.DatabaseSchema != "" || tmp.Table != "" || tmp.Model != "" {
			return fmt.Errorf("cannot set data source in a derived metrics view (parent %q)", tmp.Parent)
		}
		if tmp.Cache.Enabled != nil || tmp.Cache.KeySQL != "" || tmp.Cache.KeyTTL != "" {
			return fmt.Errorf("cannot set cache in a derived metrics view (parent %q)", tmp.Parent)
		}
		// disallow deprecated fields in derived metrics views
		if tmp.DefaultTimeRange != "" || tmp.DefaultTheme != "" || len(tmp.DefaultDimensions) > 0 || len(tmp.DefaultMeasures) > 0 || tmp.DefaultComparison.Mode != "" || tmp.DefaultComparison.Dimension != "" {
			return fmt.Errorf("cannot set defaults in derived metrics view (parent %q), defaults can be set under explore key", tmp.Parent)
		}
		if len(tmp.AvailableTimeRanges) > 0 || len(tmp.AvailableTimeZones) > 0 {
			return fmt.Errorf("cannot set available time ranges or time zones in derived metrics view (parent %q), use explore key", tmp.Parent)
		}

		node.Refs = append(node.Refs, ResourceName{Kind: ResourceKindMetricsView, Name: tmp.Parent})
	} else if tmp.ParentDimensions != nil || tmp.ParentMeasures != nil {
		return fmt.Errorf("parent_dimensions and parent_measures can only be set in derived metrics views, use dimensions and measures instead")
	}

	names := make(map[string]uint8)
	names[strings.ToLower(tmp.TimeDimension)] = nameIsDimension
	timeDimSeenInDimList := false

	dimensions := make([]*runtimev1.MetricsViewSpec_Dimension, 0, len(tmp.Dimensions))
	for i, dim := range tmp.Dimensions {
		if dim == nil || dim.Ignore {
			continue
		}

		// Backwards compatibility
		if dim.Property != "" && dim.Column == "" {
			dim.Column = dim.Property
		}

		// Backwards compatibility
		if dim.Name == "" {
			if dim.Column == "" {
				dim.Name = fmt.Sprintf("dimension_%d", i)
			} else {
				dim.Name = dim.Column
			}
		}

		// Backwards compatibility
		if dim.Label != "" && dim.DisplayName == "" {
			dim.DisplayName = dim.Label
		}

		// When display name is not provided, we derive a human-friendly one from the dimension name
		if dim.DisplayName == "" {
			dim.DisplayName = ToDisplayName(dim.Name)
		}

		dimTranslationTemplates, err := resolveTranslationTemplates(&dim.DisplayName, &dim.Description)
		if err != nil {
			return fmt.Errorf("dimension %q: %w", dim.Name, err)
		}

		// The "column" and "expression" properties are mutually exclusive
		if (dim.Column == "" && dim.Expression == "") || (dim.Column != "" && dim.Expression != "") {
			return fmt.Errorf("exactly one of column or expression should be set for dimension: %q", dim.Name)
		}

		// Validate the lookup table fields
		if dim.LookupTable != "" || dim.LookupKeyColumn != "" || dim.LookupValueColumn != "" {
			if dim.LookupTable == "" || dim.LookupKeyColumn == "" || dim.LookupValueColumn == "" {
				return fmt.Errorf("all lookup fields should be defined (lookup_table, lookup_key_column and lookup_value_column should be defined")
			}
			if strings.Contains(dim.Expression, "dictGet") {
				return fmt.Errorf("dictGet expression and lookup fields cannot be used together")
			}
			if dim.Unnest {
				return fmt.Errorf("unnest cannot be used with lookup fields")
			}
		}
		if dim.LookupGroupByKey != nil && *dim.LookupGroupByKey && dim.LookupTable == "" {
			return fmt.Errorf("lookup_group_by_key requires lookup_table, lookup_key_column and lookup_value_column for dimension: %q", dim.Name)
		}

		// Validate the dimension name is unique
		lower := strings.ToLower(dim.Name)
		if _, ok := names[lower]; ok {
			// allow time dimension to be defined in the dimensions list once
			if strings.EqualFold(lower, tmp.TimeDimension) {
				if timeDimSeenInDimList {
					return fmt.Errorf("time dimension %q defined multiple times", tmp.TimeDimension)
				} else if dim.Name != tmp.TimeDimension {
					return fmt.Errorf("dimension name %q does not match the case of time dimension %q", dim.Name, tmp.TimeDimension)
				}
				timeDimSeenInDimList = true
			} else {
				return fmt.Errorf("found duplicate dimension or measure name %q", dim.Name)
			}
		}
		names[lower] = nameIsDimension

		smallestTimeGrain, err := parseStandardTimeGrain(dim.SmallestTimeGrain)
		if err != nil {
			return fmt.Errorf(`invalid "smallest_time_grain" for dimension %q: %w`, dim.Name, err)
		}
		if smallestTimeGrain != runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED && timeutil.TimeGrainFromAPI(smallestTimeGrain).Compare(timeutil.TimeGrainSecond) < 0 {
			return fmt.Errorf(`invalid "smallest_time_grain" for dimension %q: must be at least "second"`, dim.Name)
		}

		var typ runtimev1.MetricsViewSpec_DimensionType
		switch strings.ToLower(dim.Type) {
		case "":
			// Leave unspecified as default
		case "geo":
			typ = runtimev1.MetricsViewSpec_DIMENSION_TYPE_GEOSPATIAL
		case "time":
			typ = runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME
		case "categorical":
			typ = runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL
		default:
			return fmt.Errorf(`invalid dimension type %q (allowed values: geo, time, categorical)`, dim.Type)
		}

		// Dimension is valid, add to the list
		dimensions = append(dimensions, &runtimev1.MetricsViewSpec_Dimension{
			Name:                    dim.Name,
			DisplayName:             dim.DisplayName,
			Description:             dim.Description,
			TranslationTemplates:    dimTranslationTemplates,
			Column:                  dim.Column,
			Expression:              dim.Expression,
			Type:                    typ,
			Unnest:                  dim.Unnest,
			FilterScope:             dim.FilterScope,
			Uri:                     dim.URI,
			LookupTable:             dim.LookupTable,
			LookupKeyColumn:         dim.LookupKeyColumn,
			LookupValueColumn:       dim.LookupValueColumn,
			LookupDefaultExpression: dim.LookupDefaultExpression,
			LookupGroupByKey:        dim.LookupGroupByKey,
			SmallestTimeGrain:       smallestTimeGrain,
			Tags:                    dim.Tags,
		})
	}

	for _, dimension := range tmp.DefaultDimensions {
		if v, ok := names[strings.ToLower(dimension)]; !ok || v != nameIsDimension {
			return fmt.Errorf(`dimension %q referenced in "default_dimensions" not found`, dimension)
		}
	}

	measures := make([]*runtimev1.MetricsViewSpec_Measure, 0, len(tmp.Measures))
	for i, measure := range tmp.Measures {
		if measure == nil || measure.Ignore {
			continue
		}

		// Backwards compatibility
		if measure.Name == "" {
			measure.Name = fmt.Sprintf("measure_%d", i)
		}

		// Backwards compatibility
		if measure.Label != "" && measure.DisplayName == "" {
			measure.DisplayName = measure.Label
		}

		if measure.DisplayName == "" {
			measure.DisplayName = ToDisplayName(measure.Name)
		}

		measureTranslationTemplates, err := resolveTranslationTemplates(&measure.DisplayName, &measure.Description)
		if err != nil {
			return fmt.Errorf("measure %q: %w", measure.Name, err)
		}

		lower := strings.ToLower(measure.Name)
		if _, ok := names[lower]; ok {
			return fmt.Errorf("found duplicate dimension or measure name %q", measure.Name)
		}
		names[lower] = nameIsMeasure

		if measure.FormatPreset != "" && measure.FormatD3 != "" {
			return fmt.Errorf(`cannot set both "format_preset" and "format_d3" for a measure`)
		}

		if measure.ExactExpression != "" && measure.Expression == "" {
			return fmt.Errorf(`measure %q: "exact_expression" can only be set if "expression" is set`, measure.Name)
		}

		var formatD3Locale *structpb.Struct
		if measure.FormatD3Locale != nil {
			if measure.FormatD3 == "" {
				return fmt.Errorf(`"format_d3_locale" can only be set if "format_d3" is set`)
			}

			formatD3Locale, err = structpb.NewStruct(measure.FormatD3Locale)
			if err != nil {
				return fmt.Errorf(`invalid "format_d3_locale": %w`, err)
			}
		}

		var perDimensions []*runtimev1.MetricsViewSpec_DimensionSelector
		for _, per := range measure.Per {
			typ, ok := names[strings.ToLower(per.Name)]
			if !ok || typ != nameIsDimension {
				return fmt.Errorf(`per dimension %q not found`, per.Name)
			}
			perDimensions = append(perDimensions, &runtimev1.MetricsViewSpec_DimensionSelector{
				Name:      per.Name,
				TimeGrain: per.TimeGrain,
			})
		}

		var requiredDimensions []*runtimev1.MetricsViewSpec_DimensionSelector
		var referencedMeasures []string
		for _, ref := range measure.Requires {
			typ, ok := names[strings.ToLower(ref.Name)]

			// All dimensions have already been parsed, so we know for sure if it's a dimension
			if ok && typ == nameIsDimension {
				requiredDimensions = append(requiredDimensions, &runtimev1.MetricsViewSpec_DimensionSelector{
					Name:      ref.Name,
					TimeGrain: ref.TimeGrain,
				})
				continue
			}

			// If not a dimension, we assume it's a measure and validate after the loop (when all measures have been seen)
			referencedMeasures = append(referencedMeasures, ref.Name)
		}

		var window *runtimev1.MetricsViewSpec_MeasureWindow
		if measure.Window != nil {
			// Build order list
			var order []*runtimev1.MetricsViewSpec_DimensionSelector
			if measure.Window.OrderTime && tmp.TimeDimension != "" {
				order = append(order, &runtimev1.MetricsViewSpec_DimensionSelector{
					Name: tmp.TimeDimension,
				})
			}
			for _, o := range measure.Window.Order {
				typ, ok := names[strings.ToLower(o.Name)]
				if !ok || typ != nameIsDimension {
					return fmt.Errorf(`order dimension %q not found`, o.Name)
				}

				order = append(order, &runtimev1.MetricsViewSpec_DimensionSelector{
					Name:      o.Name,
					TimeGrain: o.TimeGrain,
					Desc:      o.Descending,
				})
			}

			// Add items in order list to requiredDimensions
			for _, o := range order {
				found := false
				for _, rd := range requiredDimensions {
					if strings.EqualFold(rd.Name, o.Name) {
						found = true
						break
					}
				}
				if !found {
					requiredDimensions = append(requiredDimensions, &runtimev1.MetricsViewSpec_DimensionSelector{
						Name:      o.Name,
						TimeGrain: o.TimeGrain,
					})
				}
			}

			// Build window
			window = &runtimev1.MetricsViewSpec_MeasureWindow{
				Partition:       measure.Window.Partition,
				OrderBy:         order,
				FrameExpression: measure.Window.Frame,
			}
		}

		var typ runtimev1.MetricsViewSpec_MeasureType
		switch strings.ToLower(measure.Type) {
		case "":
			typ = runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE
			if len(referencedMeasures) > 0 || len(perDimensions) > 0 {
				typ = runtimev1.MetricsViewSpec_MEASURE_TYPE_DERIVED
			}
		case "simple":
			typ = runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE
			if len(referencedMeasures) > 0 || len(perDimensions) > 0 {
				return fmt.Errorf(`measure type "simple" cannot have "per" or "requires" fields`)
			}
		case "derived":
			typ = runtimev1.MetricsViewSpec_MEASURE_TYPE_DERIVED
		case "time_comparison":
			typ = runtimev1.MetricsViewSpec_MEASURE_TYPE_TIME_COMPARISON
		default:
			return fmt.Errorf(`invalid measure type %q (allowed values: simple, derived, time_comparison)`, measure.Type)
		}

		// Derived measures are calculated from the measures as a query computes them, so only simple measures have an exact variant.
		if measure.ExactExpression != "" && (typ != runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE || window != nil) {
			return fmt.Errorf(`measure %q: "exact_expression" can only be set on simple measures without a window`, measure.Name)
		}

		measures = append(measures, &runtimev1.MetricsViewSpec_Measure{
			Name:                 measure.Name,
			DisplayName:          measure.DisplayName,
			Description:          measure.Description,
			TranslationTemplates: measureTranslationTemplates,
			Expression:           measure.Expression,
			ExactExpression:      measure.ExactExpression,
			Type:                 typ,
			Window:               window,
			PerDimensions:        perDimensions,
			RequiredDimensions:   requiredDimensions,
			ReferencedMeasures:   referencedMeasures,
			FormatPreset:         measure.FormatPreset,
			FormatD3:             measure.FormatD3,
			FormatD3Locale:       formatD3Locale,
			ValidPercentOfTotal:  measure.ValidPercentOfTotal,
			TreatNullsAs:         measure.TreatNullsAs,
			LowerIsBetter:        measure.LowerIsBetter,
			Tags:                 measure.Tags,
		})
	}
	if len(measures) == 0 && tmp.Parent == "" {
		return fmt.Errorf("must define at least one measure")
	}

	// Validate referenced measures now that all measures have been seen
	for _, m := range measures {
		for _, ref := range m.ReferencedMeasures {
			if typ, ok := names[strings.ToLower(ref)]; !ok || typ != nameIsMeasure {
				return fmt.Errorf(`referenced measure %q not found`, ref)
			}
		}
	}

	for _, measure := range tmp.DefaultMeasures {
		if v, ok := names[strings.ToLower(measure)]; !ok || v != nameIsMeasure {
			return fmt.Errorf(`measure %q referenced in "default_dimensions" not found`, measure)
		}
	}

	// Checking that each tag is set on a dimension or measure happens during validation,
	// since a derived metrics view only gets its dimensions and measures from its parent then.
	var tagOrder []string
	for _, tag := range tmp.TagOrder {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			return fmt.Errorf(`"tag_order" must not contain empty tags`)
		}
		if slices.Contains(tagOrder, tag) {
			return fmt.Errorf(`tag %q is listed more than once in "tag_order"`, tag)
		}
		tagOrder = append(tagOrder, tag)
	}

	// 0 is default and type is uint32
	if tmp.FirstDayOfWeek > 7 {
		return fmt.Errorf("invalid first day of week %d, must be between 1 and 7", tmp.FirstDayOfWeek)
	}

	// 0 is default and type is uint32
	if tmp.FirstMonthOfYear > 12 {
		return fmt.Errorf("invalid first month of year %d, must be between 1 and 12", tmp.FirstMonthOfYear)
	}

	if tmp.MaxQueryTimeRange != "" {
		if strings.HasPrefix(tmp.MaxQueryTimeRange, "rill-") {
			return fmt.Errorf(`invalid "max_query_time_range" %q: only fixed ISO 8601 day-or-larger durations are allowed`, tmp.MaxQueryTimeRange)
		}
		d, err := duration.ParseISO8601(tmp.MaxQueryTimeRange)
		if err != nil {
			return fmt.Errorf(`invalid "max_query_time_range": %w`, err)
		}
		sd, ok := d.(duration.StandardDuration)
		if !ok || sd.Hour != 0 || sd.Minute != 0 || sd.Second != 0 {
			return fmt.Errorf(`invalid "max_query_time_range" %q: sub-day granularity is not supported, use a duration like P1D, P30D, P3M, or P1Y`, tmp.MaxQueryTimeRange)
		}
	}

	if tmp.Cache.TimestampsTTL != "" {
		if _, err := time.ParseDuration(tmp.Cache.TimestampsTTL); err != nil {
			return fmt.Errorf(`invalid "cache.timestamps_ttl": %w`, err)
		}
	}

	tmp.DefaultComparison.Mode = strings.ToLower(tmp.DefaultComparison.Mode)
	if _, ok := comparisonModesMap[tmp.DefaultComparison.Mode]; !ok {
		return fmt.Errorf("invalid mode: %q. allowed values: %s", tmp.DefaultComparison.Mode, strings.Join(validComparisonModes, ","))
	}
	if tmp.DefaultComparison.Dimension != "" {
		if v, ok := names[strings.ToLower(tmp.DefaultComparison.Dimension)]; !ok && v != nameIsDimension {
			return fmt.Errorf("default comparison dimension %q doesn't exist", tmp.DefaultComparison.Dimension)
		}
	}

	if tmp.AvailableTimeRanges != nil {
		for _, r := range tmp.AvailableTimeRanges {
			_, err := rilltime.Parse(r.Range, rilltime.ParseOptions{})
			if err != nil {
				return fmt.Errorf("invalid range in available_time_ranges: %w", err)
			}

			for _, o := range r.ComparisonTimeRanges {
				err = rilltime.ParseCompatibility(o.Range, o.Offset)
				if err != nil {
					return err
				}
			}
		}
	}

	// Gather all lookup table names
	var lookupTableNames map[string]bool
	for _, dim := range tmp.Dimensions {
		if dim != nil && dim.LookupTable != "" {
			if lookupTableNames == nil {
				lookupTableNames = make(map[string]bool)
			}
			lookupTableNames[dim.LookupTable] = true
		}
	}

	securityRules, err := tmp.Security.Proto()
	if err != nil {
		return err
	}

	if tmp.Model != "" {
		// Not setting Kind because for backwards compatibility, it may actually be a source or an external table.
		node.Refs = append(node.Refs, ResourceName{Name: tmp.Model})
	}
	if tmp.Table != "" {
		// By convention, if the table name matches a source or model name we add a DAG link.
		// We may want to remove this at some point, but the cases where it would not be desired are very rare.
		// Not setting Kind so that inference kicks in.
		node.Refs = append(node.Refs, ResourceName{Name: tmp.Table})
	}

	// Attempt to link the lookup tables in the DAG in case they are models.
	// If they are not models, the upstream logic for refs will filter them out.
	for lookupTable := range lookupTableNames {
		// see if the lookup table name is qualified with a dot, and if so we take the part after the last dot as the name for DAG linking
		if idx := strings.LastIndex(lookupTable, "."); idx >= 0 && idx < len(lookupTable)-1 {
			lookupTable = lookupTable[idx+1:]
		}
		// Not setting Kind so that inference kicks in.
		node.Refs = append(node.Refs, ResourceName{Name: lookupTable})
	}

	if tmp.DefaultTheme != "" {
		node.Refs = append(node.Refs, ResourceName{Kind: ResourceKindTheme, Name: tmp.DefaultTheme})
	}

	// Add annotations as refs to the end of the metrics view.
	for _, annotation := range tmp.Annotations {
		if annotation == nil {
			continue
		}

		if annotation.Table != "" && annotation.Model != "" {
			return fmt.Errorf(`cannot set both the "model" field and the "table" field for annotation`)
		}
		if annotation.Table == "" && annotation.Model == "" {
			return fmt.Errorf(`must set a value for either the "model" field or the "table" field for annotation`)
		}
		if annotation.Name == "" {
			if annotation.Model != "" {
				annotation.Name = annotation.Model
			} else {
				annotation.Name = annotation.Table
			}
		}

		if annotation.Model != "" {
			// Not setting Kind because for backwards compatibility, it may actually be a source or an external table.
			node.Refs = append(node.Refs, ResourceName{Name: annotation.Model})
		} else if annotation.Table != "" {
			// By convention, if the table name matches a source or model name we add a DAG link.
			// We may want to remove this at some point, but the cases where it would not be desired are very rare.
			// Not setting Kind so that inference kicks in.
			node.Refs = append(node.Refs, ResourceName{Name: annotation.Table})
		}
	}

	// Validate and add rollup tables as refs
	if len(tmp.Rollups) > 0 && tmp.TimeDimension == "" {
		return fmt.Errorf(`rollups require a "timeseries" to be defined`)
	}
	var rollups []*runtimev1.MetricsViewSpec_Rollup
	for i, rollup := range tmp.Rollups {
		if rollup == nil {
			return fmt.Errorf(`rollup[%d]: empty rollup configuration`, i)
		}
		if rollup.Model == "" {
			return fmt.Errorf(`rollup[%d]: "model" is required`, i)
		}
		if rollup.TimeGrain == "" {
			return fmt.Errorf(`rollup[%d]: "time_grain" is required`, i)
		}
		tg, err := parseStandardTimeGrain(rollup.TimeGrain)
		if err != nil {
			return fmt.Errorf(`rollup[%d]: invalid "time_grain": %w`, i, err)
		}
		if rollup.TimeZone != "" {
			if _, err := time.LoadLocation(rollup.TimeZone); err != nil {
				return fmt.Errorf(`rollup[%d]: invalid "time_zone" %q: %w`, i, rollup.TimeZone, err)
			}
		}
		if rollup.DataTimeRange != "" {
			if err := validateDataTimeRange(rollup.DataTimeRange); err != nil {
				return fmt.Errorf(`rollup[%d]: invalid "data_time_range": %w`, i, err)
			}
		}
		// Validate and resolve dimensions
		var dims []string
		var dimsSelector *runtimev1.FieldSelector
		if resolved, ok := rollup.Dimensions.TryResolve(); ok {
			for _, dimName := range resolved {
				nameType, ok := names[strings.ToLower(dimName)]
				if !ok || nameType != nameIsDimension {
					return fmt.Errorf(`rollup[%d]: dimension %q does not exist in the metrics view`, i, dimName)
				}
			}
			dims = resolved
		} else {
			dimsSelector = rollup.Dimensions.Proto()
		}
		// Validate and resolve measures
		var measures []string
		var measSelector *runtimev1.FieldSelector
		if resolved, ok := rollup.Measures.TryResolve(); ok {
			for _, mName := range resolved {
				nameType, ok := names[strings.ToLower(mName)]
				if !ok || nameType != nameIsMeasure {
					return fmt.Errorf(`rollup[%d]: measure %q does not exist in the metrics view`, i, mName)
				}
			}
			measures = resolved
		} else {
			measSelector = rollup.Measures.Proto()
		}

		rollups = append(rollups, &runtimev1.MetricsViewSpec_Rollup{
			Database:           rollup.Database,
			DatabaseSchema:     rollup.DatabaseSchema,
			Model:              rollup.Model,
			TimeGrain:          tg,
			TimeZone:           rollup.TimeZone,
			Dimensions:         dims,
			DimensionsSelector: dimsSelector,
			Measures:           measures,
			MeasuresSelector:   measSelector,
			DataTimeRange:      rollup.DataTimeRange,
		})
		node.Refs = append(node.Refs, ResourceName{Name: rollup.Model})
	}

	securityRefs, err := inferRefsFromSecurityRules(securityRules)
	if err != nil {
		return err
	}
	node.Refs = append(node.Refs, securityRefs...)

	node.Refs = append(node.Refs, ResourceName{Kind: ResourceKindConnector, Name: node.Connector})

	var cacheTTLDuration time.Duration
	if tmp.Cache.KeyTTL != "" {
		cacheTTLDuration, err = time.ParseDuration(tmp.Cache.KeyTTL)
		if err != nil {
			return fmt.Errorf(`invalid "cache.key_ttl": %w`, err)
		}
	}

	// validate and insert inline explore, if true and no error is returned from the method then an explore resource is created so no error should be returned after this point
	skipExplore, exploreRes, err := p.parseAndInsertInlineExplore(tmp, node.Name, node.Paths, node.Tags, node.Metadata)
	if err != nil {
		return fmt.Errorf("failed to parse inline explore: %w", err)
	}

	// insert metrics view resource immediately after parsing the inline explore as it inserts the explore resource so we should not return an error now
	r, err := p.insertResource(ResourceKindMetricsView, node.Name, node.Paths, node.Tags, node.Metadata, node.Refs...)
	if err != nil {
		// If we fail to insert the metrics view, we must delete the inline explore if it was created.
		if exploreRes != nil {
			panic(fmt.Sprintf("failed to insert metrics view %q, but inline explore was created: %s", node.Name, exploreRes.Name))
		}
		return err
	}
	// NOTE: After calling insertResource, an error must not be returned. Any validation should be done before calling it.
	spec := r.MetricsViewSpec

	spec.Parent = tmp.Parent
	spec.Connector = node.Connector
	spec.Database = tmp.Database
	spec.DatabaseSchema = tmp.DatabaseSchema
	spec.Table = tmp.Table
	spec.Model = tmp.Model
	spec.DisplayName = tmp.DisplayName
	if spec.DisplayName == "" {
		spec.DisplayName = ToDisplayName(node.Name)
	}
	spec.Description = tmp.Description
	spec.TranslationTemplates = translationTemplates
	spec.AiInstructions = tmp.AIInstructions
	spec.TimeDimension = tmp.TimeDimension
	spec.WatermarkExpression = tmp.Watermark
	spec.DataTimeRange = tmp.DataTimeRange
	spec.SmallestTimeGrain = smallestTimeGrain
	spec.TimeGrains = timeGrains
	spec.BaseTimeGrain = baseTimeGrain
	spec.BaseTimeZone = tmp.BaseTimeZone
	spec.FirstDayOfWeek = tmp.FirstDayOfWeek
	spec.FirstMonthOfYear = tmp.FirstMonthOfYear
	spec.MaxQueryTimeRange = tmp.MaxQueryTimeRange
	if tmp.Cache.TimestampsTTL != "" {
		d, _ := time.ParseDuration(tmp.Cache.TimestampsTTL) // already validated above
		spec.CacheTimestampsTtlSeconds = int64(d.Seconds())
	}

	spec.Dimensions = dimensions
	spec.Measures = measures
	if tmp.Parent != "" {
		spec.Dimensions = dimensionOverrides
		spec.Measures = measureOverrides
	}
	spec.TagOrder = tagOrder

	// if time dimension is not defined in the dimensions list but is defined in the `timeseries` key, we prepend it to the dimensions list here.
	// A derived metrics view gets its time dimension from its parent.
	if !timeDimSeenInDimList && tmp.TimeDimension != "" && tmp.Parent == "" {
		spec.Dimensions = append([]*runtimev1.MetricsViewSpec_Dimension{
			{
				Name:        tmp.TimeDimension,
				Column:      tmp.TimeDimension,
				DisplayName: ToDisplayName(tmp.TimeDimension),
			},
		}, spec.Dimensions...)
	}

	for _, annotation := range tmp.Annotations {
		if annotation == nil {
			continue
		}
		var annotationMeasuresSelector *runtimev1.FieldSelector
		annotationMeasures, ok := annotation.Measures.TryResolve()
		if !ok {
			annotationMeasuresSelector = annotation.Measures.Proto()
		}

		spec.Annotations = append(spec.Annotations, &runtimev1.MetricsViewSpec_Annotation{
			Name:             annotation.Name,
			Model:            annotation.Model,
			Database:         annotation.Database,
			DatabaseSchema:   annotation.DatabaseSchema,
			Table:            annotation.Table,
			Connector:        annotation.Connector,
			Measures:         annotationMeasures,
			MeasuresSelector: annotationMeasuresSelector,
		})
	}

	spec.Rollups = rollups

	// Parse the dimensions and measures selectors
	if tmp.Parent != "" {
		spec.ParentDimensions = tmp.ParentDimensions.Proto()
		spec.ParentMeasures = tmp.ParentMeasures.Proto()
	}

	spec.SecurityRules = securityRules
	spec.CacheEnabled = tmp.Cache.Enabled
	spec.CacheKeySql = tmp.Cache.KeySQL
	spec.CacheKeyTtlSeconds = int64(cacheTTLDuration.Seconds())
	spec.QueryAttributes = tmp.QueryAttributes

	// When version is greater than 0 or inline explore is defined or skip explore set to true, we skip creating a default explore resource. Application should set version to 0 now to enable automatic explore emission.
	if node.Version > 0 || skipExplore {
		return nil
	}

	refs := []ResourceName{{Kind: ResourceKindMetricsView, Name: node.Name}}
	if tmp.DefaultTheme != "" {
		refs = append(refs, ResourceName{Kind: ResourceKindTheme, Name: tmp.DefaultTheme})
	}
	e, err := p.insertResource(ResourceKindExplore, node.Name, node.Paths, node.Tags, node.Metadata, refs...)
	if err != nil {
		// We mustn't error because we have already emitted one resource.
		// Since this probably means an explore has been defined separately, we can just ignore this error.
		return nil
	}

	e.ExploreSpec.DisplayName = spec.DisplayName
	e.ExploreSpec.Description = spec.Description
	e.ExploreSpec.TranslationTemplates = maps.Clone(spec.TranslationTemplates)
	e.ExploreSpec.MetricsView = node.Name
	if tmp.Parent != "" {
		// The spec of a derived metrics view only lists overridden fields, so select all fields of the merged metrics view.
		e.ExploreSpec.DimensionsSelector = &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}}
		e.ExploreSpec.MeasuresSelector = &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}}
	} else {
		for _, dim := range spec.Dimensions {
			e.ExploreSpec.Dimensions = append(e.ExploreSpec.Dimensions, dim.Name)
		}
		for _, m := range spec.Measures {
			e.ExploreSpec.Measures = append(e.ExploreSpec.Measures, m.Name)
		}
	}
	e.ExploreSpec.Theme = tmp.DefaultTheme
	for _, tr := range tmp.AvailableTimeRanges {
		res := &runtimev1.ExploreTimeRange{Range: tr.Range}
		for _, ctr := range tr.ComparisonTimeRanges {
			res.ComparisonTimeRanges = append(res.ComparisonTimeRanges, &runtimev1.ExploreComparisonTimeRange{
				Offset: ctr.Offset,
				Range:  ctr.Range,
			})
		}
		e.ExploreSpec.TimeRanges = append(e.ExploreSpec.TimeRanges, res)
	}
	e.ExploreSpec.TimeZones = tmp.AvailableTimeZones

	var presetDimensionsSelector, presetMeasuresSelector *runtimev1.FieldSelector
	if len(tmp.DefaultDimensions) == 0 {
		presetDimensionsSelector = &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}}
	}
	if len(tmp.DefaultMeasures) == 0 {
		presetMeasuresSelector = &runtimev1.FieldSelector{Selector: &runtimev1.FieldSelector_All{All: true}}
	}
	var tr *string
	if tmp.DefaultTimeRange != "" {
		tr = &tmp.DefaultTimeRange
	}
	var compareDim *string
	if tmp.DefaultComparison.Dimension != "" {
		compareDim = &tmp.DefaultComparison.Dimension
	}
	e.ExploreSpec.DefaultPreset = &runtimev1.ExplorePreset{
		Dimensions:          tmp.DefaultDimensions,
		DimensionsSelector:  presetDimensionsSelector,
		Measures:            tmp.DefaultMeasures,
		MeasuresSelector:    presetMeasuresSelector,
		TimeRange:           tr,
		ComparisonMode:      comparisonModesMap[tmp.DefaultComparison.Mode],
		ComparisonDimension: compareDim,
	}
	// Backwards compatibility: explore parser will default to true so also emit true on the emitted explore spec
	e.ExploreSpec.AllowCustomTimeRange = true
	e.ExploreSpec.DefinedInMetricsView = true

	return nil
}

// Keys that a derived metrics view can set when it overrides one of its parent's fields.
// They change how a field is presented, never how it is computed.
var (
	dimensionOverrideKeys = []string{"display_name", "description", "tags"}
	measureOverrideKeys   = []string{"display_name", "description", "tags", "format_preset", "format_d3", "format_d3_locale", "lower_is_better", "valid_percent_of_total"}
)

// parseMetricsViewOverrides parses the dimensions and measures of a derived metrics view.
// Each entry names a field of the parent and overrides some of its presentation keys,
// so the returned dimensions and measures are partial: they only hold the name and the keys the YAML sets.
// The executor merges them over the parent's fields when it resolves the parent.
func (p *Parser) parseMetricsViewOverrides(node *Node, tmp *MetricsViewYAML) ([]*runtimev1.MetricsViewSpec_Dimension, []*runtimev1.MetricsViewSpec_Measure, error) {
	// Decode the YAML again to find the keys each override sets, through the same layers (rill.yaml defaults, environment overrides) as tmp.
	// The partial proto messages can't tell an unset key from a zero value,
	// so a key set to an empty value or to false must be rejected here rather than silently ignored.
	// Decoding each entry into a map resolves YAML merge keys and aliases, so they get the same checks as inline keys.
	keys := &struct {
		Dimensions []map[string]yaml.Node `yaml:"dimensions"`
		Measures   []map[string]yaml.Node `yaml:"measures"`
	}{}
	err := p.decodeNodeYAML(node, false, keys)
	if err != nil {
		return nil, nil, err
	}
	if len(keys.Dimensions) != len(tmp.Dimensions) || len(keys.Measures) != len(tmp.Measures) {
		return nil, nil, errors.New("failed to read the keys of the dimension and measure overrides")
	}

	// checkKeys checks that an override only sets keys it can override, and that it doesn't set them to a zero value.
	// It checks the keys in sorted order, so an entry with several invalid keys always reports the same one.
	checkKeys := func(kind, name string, entry map[string]yaml.Node, allowed []string, zero map[string]bool) error {
		for _, key := range slices.Sorted(maps.Keys(entry)) {
			switch {
			case key == "name":
			case !slices.Contains(allowed, key):
				return fmt.Errorf("%s %q: cannot set %q in a derived metrics view, which can only override these keys of its parent's %ss: %s", kind, name, key, kind, strings.Join(allowed, ", "))
			case zero[key]:
				value := "an empty value"
				if entry[key].Tag == "!!bool" {
					value = "false"
				}
				return fmt.Errorf("%s %q: cannot set %q to %s in a derived metrics view, which can override a value set by its parent but not clear it", kind, name, key, value)
			}
		}
		return nil
	}

	dimensionNames := make(map[string]bool)
	dimensions := make([]*runtimev1.MetricsViewSpec_Dimension, 0, len(tmp.Dimensions))
	for i, dim := range tmp.Dimensions {
		if dim == nil {
			continue
		}
		if dim.Name == "" {
			return nil, nil, fmt.Errorf(`dimensions[%d]: must set "name" to the parent dimension it overrides`, i)
		}
		if dimensionNames[strings.ToLower(dim.Name)] {
			return nil, nil, fmt.Errorf("dimension %q is overridden more than once", dim.Name)
		}
		dimensionNames[strings.ToLower(dim.Name)] = true

		err := checkKeys("dimension", dim.Name, keys.Dimensions[i], dimensionOverrideKeys, map[string]bool{
			"display_name": dim.DisplayName == "",
			"description":  dim.Description == "",
			"tags":         len(dim.Tags) == 0,
		})
		if err != nil {
			return nil, nil, err
		}

		dimensions = append(dimensions, &runtimev1.MetricsViewSpec_Dimension{
			Name:        dim.Name,
			DisplayName: dim.DisplayName,
			Description: dim.Description,
			Tags:        dim.Tags,
		})
	}

	measureNames := make(map[string]bool)
	measures := make([]*runtimev1.MetricsViewSpec_Measure, 0, len(tmp.Measures))
	for i, measure := range tmp.Measures {
		if measure == nil {
			continue
		}
		if measure.Name == "" {
			return nil, nil, fmt.Errorf(`measures[%d]: must set "name" to the parent measure it overrides`, i)
		}
		if measureNames[strings.ToLower(measure.Name)] {
			return nil, nil, fmt.Errorf("measure %q is overridden more than once", measure.Name)
		}
		measureNames[strings.ToLower(measure.Name)] = true

		err := checkKeys("measure", measure.Name, keys.Measures[i], measureOverrideKeys, map[string]bool{
			"display_name":           measure.DisplayName == "",
			"description":            measure.Description == "",
			"tags":                   len(measure.Tags) == 0,
			"format_preset":          measure.FormatPreset == "",
			"format_d3":              measure.FormatD3 == "",
			"format_d3_locale":       len(measure.FormatD3Locale) == 0,
			"lower_is_better":        !measure.LowerIsBetter,
			"valid_percent_of_total": !measure.ValidPercentOfTotal,
		})
		if err != nil {
			return nil, nil, err
		}
		// A format preset replaces the parent's d3 format and its locale, so it can't be combined with either.
		if measure.FormatPreset != "" && measure.FormatD3 != "" {
			return nil, nil, fmt.Errorf(`measure %q: cannot set both "format_preset" and "format_d3"`, measure.Name)
		}
		if measure.FormatPreset != "" && measure.FormatD3Locale != nil {
			return nil, nil, fmt.Errorf(`measure %q: cannot set both "format_preset" and "format_d3_locale"`, measure.Name)
		}

		var formatD3Locale *structpb.Struct
		if measure.FormatD3Locale != nil {
			formatD3Locale, err = structpb.NewStruct(measure.FormatD3Locale)
			if err != nil {
				return nil, nil, fmt.Errorf(`measure %q: invalid "format_d3_locale": %w`, measure.Name, err)
			}
		}

		measures = append(measures, &runtimev1.MetricsViewSpec_Measure{
			Name:                measure.Name,
			DisplayName:         measure.DisplayName,
			Description:         measure.Description,
			Tags:                measure.Tags,
			FormatPreset:        measure.FormatPreset,
			FormatD3:            measure.FormatD3,
			FormatD3Locale:      formatD3Locale,
			LowerIsBetter:       measure.LowerIsBetter,
			ValidPercentOfTotal: measure.ValidPercentOfTotal,
		})
	}

	return dimensions, measures, nil
}

// parseAndInsertInlineExplore parses and validates the inline explore definition in a metrics view YAML. It returns true if automatic explore emission should be skipped, false otherwise.
func (p *Parser) parseAndInsertInlineExplore(tmp *MetricsViewYAML, mvName string, mvPaths, mvTags []string, mvMetadata map[string]string) (bool, *Resource, error) {
	if tmp.Explore == nil {
		return false, nil, nil
	}
	if tmp.Explore.Skip {
		return true, nil, nil
	}

	if tmp.DefaultTimeRange != "" || len(tmp.AvailableTimeZones) > 0 || tmp.DefaultTheme != "" || len(tmp.DefaultDimensions) > 0 || len(tmp.DefaultMeasures) > 0 || tmp.DefaultComparison.Mode != "" || tmp.DefaultComparison.Dimension != "" || len(tmp.AvailableTimeRanges) > 0 {
		return false, nil, fmt.Errorf("setting defaults or available time zones or ranges under metrics view is deprecated, set them under explore key")
	}

	// Parse and validate the fields shared with standalone explore files
	def, err := p.parseExploreDefinition(&tmp.Explore.ExploreDefinitionYAML)
	if err != nil {
		return false, nil, err
	}

	refs := []ResourceName{{Kind: ResourceKindMetricsView, Name: mvName}}
	if def.themeName != "" && def.themeSpec == nil {
		refs = append(refs, ResourceName{Kind: ResourceKindTheme, Name: def.themeName})
	}

	// before inserting inline explore, dry run inserting the parent metrics view resource to ensure that the explore can be inserted
	err = p.insertDryRun(ResourceKindMetricsView, mvName)
	if err != nil {
		return false, nil, fmt.Errorf("failed to dry run inserting metrics view %q: %w", mvName, err)
	}

	name := mvName
	if tmp.Explore.Name != "" {
		name = tmp.Explore.Name
	}
	// Track explore
	r, err := p.insertResource(ResourceKindExplore, name, mvPaths, mvTags, mvMetadata, refs...)
	if err != nil {
		return false, nil, err
	}
	// NOTE: After calling insertResource, an error must not be returned. Any validation should be done before calling it.
	def.applyToSpec(r.ExploreSpec, &tmp.Explore.ExploreDefinitionYAML)
	if r.ExploreSpec.DisplayName == "" {
		r.ExploreSpec.DisplayName = ToDisplayName(name)
	}
	r.ExploreSpec.MetricsView = mvName
	r.ExploreSpec.DefinedInMetricsView = true

	return true, r, nil
}

// timeGrainMultipleRegex matches a multiple of minutes or hours, such as "10m", "10 min", "10 minutes" or "6h".
var timeGrainMultipleRegex = regexp.MustCompile(`^(\d+)\s*(m|min|minutes?|h|hours?)$`)

// timeGrainMultiples lists the supported multiples.
// Each divides its parent unit, so buckets nest inside hours and days.
var timeGrainMultiples = map[string]runtimev1.TimeGrain{
	"5m":  runtimev1.TimeGrain_TIME_GRAIN_5_MINUTE,
	"10m": runtimev1.TimeGrain_TIME_GRAIN_10_MINUTE,
	"15m": runtimev1.TimeGrain_TIME_GRAIN_15_MINUTE,
	"30m": runtimev1.TimeGrain_TIME_GRAIN_30_MINUTE,
	"2h":  runtimev1.TimeGrain_TIME_GRAIN_2_HOUR,
	"3h":  runtimev1.TimeGrain_TIME_GRAIN_3_HOUR,
	"4h":  runtimev1.TimeGrain_TIME_GRAIN_4_HOUR,
	"6h":  runtimev1.TimeGrain_TIME_GRAIN_6_HOUR,
	"8h":  runtimev1.TimeGrain_TIME_GRAIN_8_HOUR,
	"12h": runtimev1.TimeGrain_TIME_GRAIN_12_HOUR,
}

// parseTimeGrain parses a YAML time grain string.
// It accepts the standard grains by name or alias, and the supported multiples as "<n>m" or "<n>h" (for example "10m", "10 minutes" or "6h").
func parseTimeGrain(s string) (runtimev1.TimeGrain, error) {
	if m := timeGrainMultipleRegex.FindStringSubmatch(strings.ToLower(s)); m != nil {
		unit := "m"
		if strings.HasPrefix(m[2], "h") {
			unit = "h"
		}
		if tg, ok := timeGrainMultiples[m[1]+unit]; ok {
			return tg, nil
		}
		return runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED, fmt.Errorf("unsupported time grain %q: the supported multiples are 5m, 10m, 15m, 30m, 2h, 3h, 4h, 6h, 8h and 12h", s)
	}
	switch strings.ToLower(s) {
	case "":
		return runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED, nil
	case "ms", "millisecond":
		return runtimev1.TimeGrain_TIME_GRAIN_MILLISECOND, nil
	case "s", "second":
		return runtimev1.TimeGrain_TIME_GRAIN_SECOND, nil
	case "min", "minute":
		return runtimev1.TimeGrain_TIME_GRAIN_MINUTE, nil
	case "h", "hour":
		return runtimev1.TimeGrain_TIME_GRAIN_HOUR, nil
	case "d", "day":
		return runtimev1.TimeGrain_TIME_GRAIN_DAY, nil
	case "w", "week":
		return runtimev1.TimeGrain_TIME_GRAIN_WEEK, nil
	case "month":
		return runtimev1.TimeGrain_TIME_GRAIN_MONTH, nil
	case "q", "quarter":
		return runtimev1.TimeGrain_TIME_GRAIN_QUARTER, nil
	case "y", "year":
		return runtimev1.TimeGrain_TIME_GRAIN_YEAR, nil
	default:
		return runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED, fmt.Errorf("invalid time grain %q", s)
	}
}

// parseStandardTimeGrain parses a YAML time grain string and rejects multiples, which can only bucket time series through "time_grains".
func parseStandardTimeGrain(s string) (runtimev1.TimeGrain, error) {
	tg, err := parseTimeGrain(s)
	if err != nil {
		return tg, err
	}
	if _, n := timeutil.TimeGrainFromAPI(tg).Base(); n > 1 {
		return runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED, fmt.Errorf(`time grain %q is not supported here: multiples such as "10m" can only be listed in "time_grains"`, s)
	}
	return tg, nil
}

// parseTimeGrains parses the "time_grains" list and normalizes it: entries are deduplicated and sorted from fine to coarse.
// A nil list means the property was not set; the standard grains at or above smallestTimeGrain then apply.
func parseTimeGrains(entries []string, smallestTimeGrain runtimev1.TimeGrain) ([]runtimev1.TimeGrain, error) {
	if entries == nil {
		return nil, nil
	}
	if len(entries) == 0 {
		return nil, errors.New(`"time_grains" must not be empty`)
	}
	res := make([]runtimev1.TimeGrain, 0, len(entries))
	for _, entry := range entries {
		tg, err := parseTimeGrain(entry)
		if err != nil {
			return nil, fmt.Errorf(`invalid "time_grains": %w`, err)
		}
		if tg == runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED {
			return nil, errors.New(`invalid "time_grains": entries must not be empty`)
		}
		g := timeutil.TimeGrainFromAPI(tg)
		if g.Compare(timeutil.TimeGrainSecond) < 0 {
			return nil, fmt.Errorf(`invalid "time_grains": %q must be at least "second"`, entry)
		}
		if smallestTimeGrain != runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED && g.Compare(timeutil.TimeGrainFromAPI(smallestTimeGrain)) < 0 {
			return nil, fmt.Errorf(`invalid "time_grains": %q is smaller than "smallest_time_grain"`, entry)
		}
		if !slices.Contains(res, tg) {
			res = append(res, tg)
		}
	}
	slices.SortFunc(res, func(a, b runtimev1.TimeGrain) int {
		return timeutil.TimeGrainFromAPI(a).Compare(timeutil.TimeGrainFromAPI(b))
	})
	return res, nil
}

var validationTemplateData = TemplateData{
	Environment: "dev",
	Dialect:     ExpressionDialect,
	User: map[string]interface{}{
		"name":   "dummy",
		"email":  "mock@example.org",
		"domain": "example.org",
		"groups": []interface{}{"all"},
		"admin":  false,
	},
	Resolve: func(ref ResourceName) (string, error) {
		return ref.Name, nil
	},
}

// parseNamesYAML parses a []string or a '*' denoting "all names" from a YAML node.
func parseNamesYAML(n yaml.Node) (names []string, all bool, err error) {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Value == "*" {
			all = true
			return
		}
		err = fmt.Errorf("unexpected scalar %q", n.Value)
	case yaml.SequenceNode:
		names = make([]string, len(n.Content))
		for i, c := range n.Content {
			if c.Kind != yaml.ScalarNode {
				err = fmt.Errorf("unexpected non-string list entry on line %d", c.Line)
				return
			}
			names[i] = c.Value
		}
	default:
		err = fmt.Errorf("invalid field names %v", n)
	}
	return
}

// inferRefsFromSecurityRules infers resource references from security rules.
func inferRefsFromSecurityRules(rules []*runtimev1.SecurityRule) ([]ResourceName, error) {
	var refs []ResourceName
	for _, r := range rules {
		// RowFilter rules are the only rules that can reference external data (since they execute inside the OLAP instead of in the in-memory expression engine).
		if r == nil {
			continue
		}
		rowFilter := r.GetRowFilter()
		if rowFilter == nil {
			continue
		}

		meta, err := AnalyzeTemplate(rowFilter.Sql)
		if err != nil {
			return nil, fmt.Errorf(`invalid 'sql' in row_filter security rule: %w`, err)
		}

		refs = append(refs, meta.Refs...)
	}
	// No need to deduplicate because that's done upstream when the resource is inserted.
	return refs, nil
}

// validateDataTimeRange parses a data_time_range expression and rejects it if it resolves to an
// unbounded lower bound (e.g. "inf" or "earliest to now"). A zero start is the system-wide assumption
// for "no time data present" (see valOrNullTime in the server and the metrics_time_range resolver),
// so a declared range must have a concrete start; otherwise omit data_time_range to probe the table.
func validateDataTimeRange(expr string) error {
	rt, err := rilltime.Parse(expr, rilltime.ParseOptions{})
	if err != nil {
		return err
	}
	// Evaluate against the same synthetic anchors used when resolving declared ranges.
	now := time.Now()
	start, _, _ := rt.Eval(rilltime.EvalOptions{Now: now, MinTime: time.Time{}, MaxTime: now, Watermark: now})
	if start.IsZero() {
		return errors.New("must have a bounded start; \"inf\" and \"earliest\" resolve to an unbounded lower bound which the system treats as no data (use a concrete range like \"-90d to now\", or omit data_time_range to detect bounds from the table)")
	}
	return nil
}

// validateQueryAttributes validates query attribute keys
func validateQueryAttributes(attrs map[string]string) error {
	for key := range attrs {
		if !queryAttributeKeyRegex.MatchString(key) {
			return fmt.Errorf("query attribute key %q contains invalid characters (must be alphanumeric with underscores, hyphens, or dots only)", key)
		}
	}
	return nil
}

var queryAttributeKeyRegex = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)
