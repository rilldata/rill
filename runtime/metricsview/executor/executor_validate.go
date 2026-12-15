package executor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/pkg/errgroup"
	"github.com/rilldata/rill/runtime/pkg/fieldselectorpb"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/pkg/timeutil"
	"go.uber.org/zap"
)

const validateConcurrencyLimit = 10

// ValidateMetricsViewResult contains the results of validating a metrics view.
type ValidateMetricsViewResult struct {
	TimeDimensionErr error
	DimensionErrs    []IndexErr
	MeasureErrs      []IndexErr
	OtherErrs        []error
}

// IndexErr contains an error and the index of the dimension or measure that caused the error.
type IndexErr struct {
	Idx int
	Err error
}

// IsZero returns true if the result contains no errors.
func (r *ValidateMetricsViewResult) IsZero() bool {
	return r.TimeDimensionErr == nil && len(r.DimensionErrs) == 0 && len(r.MeasureErrs) == 0 && len(r.OtherErrs) == 0
}

// Error returns a single error containing all validation errors.
// If there are no errors, it returns nil.
func (r *ValidateMetricsViewResult) Error() error {
	var errs []error
	errs = append(errs, r.TimeDimensionErr)
	for _, e := range r.DimensionErrs {
		errs = append(errs, e.Err)
	}
	for _, e := range r.MeasureErrs {
		errs = append(errs, e.Err)
	}
	errs = append(errs, r.OtherErrs...)

	// NOTE: errors.Join returns nil if all input errs are nil.
	return errors.Join(errs...)
}

// ValidateAndNormalizeMetricsView validates the dimensions and measures in the executor's metrics view and returns a ValidateMetricsViewResult
// It also inherits properties from parent metrics view and populates the schema of the metrics view if all dimensions and measures are valid.
// Note: Beware that it modifies the e.metricsView spec in place, e.g. to populate the dimension and measure types.
func (e *Executor) ValidateAndNormalizeMetricsView(ctx context.Context) (*ValidateMetricsViewResult, error) {
	err := e.resolveParentMetricsView(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve parent metrics view: %w", err)
	}

	// Create the result
	res := &ValidateMetricsViewResult{}

	// Check underlying table exists
	mv := e.metricsView
	t, err := e.olap.InformationSchema().Lookup(ctx, mv.Database, mv.DatabaseSchema, mv.Table)
	if err != nil {
		if errors.Is(err, drivers.ErrNotFound) {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf("table %q does not exist", mv.Table))
			return res, nil
		}
		return nil, fmt.Errorf("failed to look up table %q: %w", mv.Table, err)
	}

	// Populate empty database/databaseSchema from table metadata for StarRocks only.
	// StarRocks requires fully qualified table names (catalog.database.table),
	// even when the metrics view YAML doesn't explicitly specify them (e.g., when using models).
	if e.olap.Dialect().String() == drivers.DialectNameStarRocks {
		if mv.Database == "" && t.Database != "" {
			mv.Database = t.Database
		}
		if mv.DatabaseSchema == "" && t.DatabaseSchema != "" {
			mv.DatabaseSchema = t.DatabaseSchema
		}
	}

	// db and schema validation
	// make sure for olaps like Druid and Pinot both database and database_schema are not set
	// for Clickhouse we allow only database_schema as we already use that in OLAPInformationSchema.Lookup(...)
	// not doing any validation for duckdb as we ignore database and database_schema in Dialect.EscapeTable(...) so not to break any existing metrics view
	dialectName := e.olap.Dialect().String()
	if (dialectName == drivers.DialectNameDruid || dialectName == drivers.DialectNamePinot) && mv.Database != "" && mv.DatabaseSchema != "" {
		res.OtherErrs = append(res.OtherErrs, fmt.Errorf("only one of database or database_schema can be set for %s as it only supports one level of namespacing", dialectName))
	}
	if dialectName == drivers.DialectNameClickHouse && mv.Database != "" {
		res.OtherErrs = append(res.OtherErrs, fmt.Errorf("database cannot be set for clickHouse, set database_schema instead"))
	}

	cols := make(map[string]*runtimev1.StructType_Field, len(t.Schema.Fields))
	for _, f := range t.Schema.Fields {
		cols[strings.ToLower(f.Name)] = f
	}

	// First check time dimension is valid type if exists
	e.validateTimeDimension(ctx, t, cols, res)

	// Check security policy rules apply to fields that exist
	fields := make(map[string]bool, len(mv.Dimensions)+len(mv.Measures))
	for _, d := range mv.Dimensions {
		fields[strings.ToLower(d.Name)] = true
	}
	for _, m := range mv.Measures {
		fields[strings.ToLower(m.Name)] = true
	}
	for _, rule := range mv.SecurityRules {
		fa := rule.GetFieldAccess()
		if fa == nil {
			continue
		}
		for _, f := range fa.Fields {
			if _, ok := fields[strings.ToLower(f)]; !ok {
				res.OtherErrs = append(res.OtherErrs, fmt.Errorf("field %q referenced in 'security' is not a dimension or measure", f))
			}
		}
	}

	// Check that tag_order only lists tags that are set on a dimension or measure
	tags := fieldTags(mv)
	for _, tag := range mv.TagOrder {
		if !tags[tag] {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf("tag %q referenced in 'tag_order' is not set on any dimension or measure", tag))
		}
	}

	// ClickHouse specifically does not support using a column name as a dimension or measure name if the dimension or measure has an expression.
	// This is due to ClickHouse's aggressive substitution of aliases: https://github.com/ClickHouse/ClickHouse/issues/9715.
	if e.olap.Dialect().String() == drivers.DialectNameClickHouse {
		for _, d := range mv.Dimensions {
			if d.Expression == "" && !d.Unnest {
				continue
			}
			if d.Expression == d.Name {
				// If the expression exactly matches the name, substitution is not a problem.
				continue
			}
			if _, ok := cols[strings.ToLower(d.Name)]; ok {
				res.OtherErrs = append(res.OtherErrs, fmt.Errorf("invalid dimension %q: dimensions that use `expression` or `unnest` cannot have the same name as a column in the underlying table when backed by clickhouse", d.Name))
			}
		}
		for _, m := range mv.Measures {
			if _, ok := cols[strings.ToLower(m.Name)]; ok {
				res.OtherErrs = append(res.OtherErrs, fmt.Errorf("invalid measure %q: measures cannot have the same name as a column in the underlying table when backed by clickhouse", m.Name))
			}
		}
	}

	// For performance, attempt to validate all dimensions and measures at once
	err = e.validateAllDimensionsAndMeasures(ctx, t, mv)
	if err != nil {
		// One or more dimension/measure expressions failed to validate. We need to check each one individually to provide useful errors.
		e.validateIndividualDimensionsAndMeasures(ctx, t, mv, cols, res)
	}

	// Dimensions with lookup_group_by_key are also validated against the two-level query that the flag generates.
	e.validateLookupGroupByKeyDimensions(ctx, t, mv, res)

	// Filter scopes are not selected by the schema probe, so validate them separately.
	for idx, dim := range mv.Dimensions {
		if dim.FilterScope == "" {
			continue
		}
		if err := e.validateDimensionFilterScope(ctx, t, dim); err != nil {
			res.DimensionErrs = append(res.DimensionErrs, IndexErr{Idx: idx, Err: err})
		}
	}
	slices.SortFunc(res.DimensionErrs, func(a, b IndexErr) int { return a.Idx - b.Idx })

	// Check and rewrite annotations
	err = e.validateAndNormalizeAnnotations(ctx, mv, res)
	if err != nil {
		return res, err
	}

	// Validate rollup tables
	allDimNames := make([]string, 0, len(mv.Dimensions))
	for _, d := range mv.Dimensions {
		allDimNames = append(allDimNames, d.Name)
	}
	allMeasureNames := make([]string, 0, len(mv.Measures))
	for _, m := range mv.Measures {
		if m.Type != runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE || m.Window != nil {
			continue
		}
		allMeasureNames = append(allMeasureNames, m.Name)
	}
	e.validateAndNormalizeRollups(ctx, mv, allDimNames, allMeasureNames, res)

	// Pinot does not have any native support for time shift using time grain specifiers
	if e.olap.Dialect().String() == drivers.DialectNamePinot && (mv.FirstDayOfWeek > 1 || mv.FirstMonthOfYear > 1) {
		res.OtherErrs = append(res.OtherErrs, fmt.Errorf("time shift not supported for Pinot dialect, so FirstDayOfWeek and FirstMonthOfYear should be 1"))
	}

	// StarRocks does not support time shift using time grain specifiers
	if e.olap.Dialect().String() == drivers.DialectNameStarRocks && (mv.FirstDayOfWeek > 1 || mv.FirstMonthOfYear > 1) {
		res.OtherErrs = append(res.OtherErrs, fmt.Errorf("time shift not supported for StarRocks dialect, so FirstDayOfWeek and FirstMonthOfYear should be 1"))
	}

	// Validate the metrics view schema.
	if res.IsZero() { // All dimensions and measures need to be valid to compute the schema.
		err = e.validateAndRewriteSchema(ctx, res)
		if err != nil {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf("failed to validate metrics view schema: %w", err))
		}
	}

	// Validate the cache key can be resolved
	_, _, err = e.CacheKey(ctx)
	if err != nil {
		res.OtherErrs = append(res.OtherErrs, fmt.Errorf("failed to get cache key: %w", err))
	}

	// Validate or infer the smallest time grains for the default time dimension and for any additional time dimensions.
	// We require the smallest time grain to be at least at second grain.
	// If any time dimension has DATE type, we require the smallest time grain to be at least at day grain.
	if e.metricsView.TimeDimension != "" && res.TimeDimensionErr == nil {
		// Find the smallest possible grain
		var smallestPossibleGrain runtimev1.TimeGrain
		var typeCode runtimev1.Type_Code
		col, ok := cols[strings.ToLower(e.metricsView.TimeDimension)]
		if ok {
			typeCode = col.Type.Code
		} else {
			// Time dimension not found in the column list, find it in the defined dimension list
			for _, d := range mv.Dimensions {
				if strings.EqualFold(d.Name, e.metricsView.TimeDimension) {
					if d.DataType == nil {
						break // data type discovery must have failed
					}
					typeCode = d.DataType.Code
					break
				}
			}
		}
		if typeCode != runtimev1.Type_CODE_DATE {
			smallestPossibleGrain = runtimev1.TimeGrain_TIME_GRAIN_SECOND
		} else {
			smallestPossibleGrain = runtimev1.TimeGrain_TIME_GRAIN_DAY
		}

		// Check the grain or apply the smallest possible grain as the default
		if mv.SmallestTimeGrain == runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED {
			mv.SmallestTimeGrain = smallestPossibleGrain
		} else if timeutil.TimeGrainFromAPI(mv.SmallestTimeGrain).Compare(timeutil.TimeGrainFromAPI(smallestPossibleGrain)) < 0 {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf("smallest_time_grain %q is smaller than the smallest possible grain %q based on the data type of the default time dimension", metricsview.TimeGrainFromProto(mv.SmallestTimeGrain), metricsview.TimeGrainFromProto(smallestPossibleGrain)))
		}
		for _, tg := range mv.TimeGrains {
			if timeutil.TimeGrainFromAPI(tg).Compare(timeutil.TimeGrainFromAPI(smallestPossibleGrain)) < 0 {
				res.OtherErrs = append(res.OtherErrs, fmt.Errorf("time_grains entry %q is smaller than the smallest possible grain %q based on the data type of the default time dimension", metricsview.TimeGrainFromProto(tg), metricsview.TimeGrainFromProto(smallestPossibleGrain)))
			}
		}
	}
	for _, d := range mv.Dimensions {
		// Skip if data type discovery failed.
		if d.DataType == nil {
			continue
		}

		// Find the smallest possible grain
		var smallestPossibleGrain runtimev1.TimeGrain
		switch d.DataType.Code {
		case runtimev1.Type_CODE_TIMESTAMP:
			smallestPossibleGrain = runtimev1.TimeGrain_TIME_GRAIN_SECOND
		case runtimev1.Type_CODE_DATE:
			smallestPossibleGrain = runtimev1.TimeGrain_TIME_GRAIN_DAY
		default:
		}
		if smallestPossibleGrain == runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED {
			// Not a time dimension, skip.
			continue
		}

		// Check the grain or apply the smallest possible grain as the default
		if d.SmallestTimeGrain == runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED {
			d.SmallestTimeGrain = smallestPossibleGrain
		} else if timeutil.TimeGrainFromAPI(d.SmallestTimeGrain).Compare(timeutil.TimeGrainFromAPI(smallestPossibleGrain)) < 0 {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf("smallest_time_grain %q for time dimension %q is smaller than the smallest possible grain %q based on the data type of the time dimension", metricsview.TimeGrainFromProto(d.SmallestTimeGrain), d.Name, metricsview.TimeGrainFromProto(smallestPossibleGrain)))
		}
	}

	return res, nil
}

// validateAndNormalizeRollups validates that rollup tables exist and contain the expected columns.
// It reuses validateDimension/validateMeasure to check expressions against the rollup table,
// handling expression-based dimensions correctly (not just column lookups).
func (e *Executor) validateAndNormalizeRollups(ctx context.Context, mv *runtimev1.MetricsViewSpec, allDimensions, allMeasures []string, res *ValidateMetricsViewResult) {
	// Build lookup from dimension/measure name to spec definition
	dimsByName := make(map[string]*runtimev1.MetricsViewSpec_Dimension, len(mv.Dimensions))
	for _, d := range mv.Dimensions {
		dimsByName[strings.ToLower(d.Name)] = d
	}
	measuresByName := make(map[string]*runtimev1.MetricsViewSpec_Measure, len(mv.Measures))
	for _, m := range mv.Measures {
		measuresByName[strings.ToLower(m.Name)] = m
	}

	for i, rollup := range mv.Rollups {
		// Resolve dimension selector
		var err error
		rollup.Dimensions, err = fieldselectorpb.ResolveFields(rollup.Dimensions, rollup.DimensionsSelector, allDimensions)
		if err != nil {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf("rollup[%d]: invalid dimensions: %w", i, err))
			continue
		}
		rollup.DimensionsSelector = nil

		// Resolve measure selector
		rollup.Measures, err = fieldselectorpb.ResolveFields(rollup.Measures, rollup.MeasuresSelector, allMeasures)
		if err != nil {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf("rollup[%d]: invalid measures: %w", i, err))
			continue
		}
		rollup.MeasuresSelector = nil

		// time_grain is required and must be >= smallest_time_grain
		if rollup.TimeGrain == runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf("rollup[%d]: time_grain is required", i))
			continue
		}
		if mv.SmallestTimeGrain != runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED && rollup.TimeGrain < mv.SmallestTimeGrain {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf("rollup[%d]: time_grain %q must be greater than or equal to smallest_time_grain %q", i, metricsview.TimeGrainFromProto(rollup.TimeGrain), metricsview.TimeGrainFromProto(mv.SmallestTimeGrain)))
			continue
		}

		t, err := e.olap.InformationSchema().Lookup(ctx, rollup.Database, rollup.DatabaseSchema, rollup.Table)
		if err != nil {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf("rollup[%d]: table %q does not exist", i, rollup.Table))
			continue
		}

		// Build a subset spec with just this rollup's dims and measures, then validate
		// all at once using validateAllDimensionsAndMeasures (single dry-run query).
		// Falls back to individual validation on error to report per-field details.
		var subsetDims []*runtimev1.MetricsViewSpec_Dimension
		for _, dimName := range rollup.Dimensions {
			d := dimsByName[strings.ToLower(dimName)]
			if d == nil {
				res.OtherErrs = append(res.OtherErrs, fmt.Errorf("rollup[%d]: dimension %q not found in metrics view", i, dimName))
				continue
			}
			subsetDims = append(subsetDims, d)
		}
		var subsetMeasures []*runtimev1.MetricsViewSpec_Measure
		for _, mName := range rollup.Measures {
			m := measuresByName[strings.ToLower(mName)]
			if m == nil {
				continue
			}
			subsetMeasures = append(subsetMeasures, m)
		}

		subsetSpec := &runtimev1.MetricsViewSpec{
			Dimensions: subsetDims,
			Measures:   subsetMeasures,
		}
		if err := e.validateAllDimensionsAndMeasures(ctx, t, subsetSpec); err != nil {
			// Fall back to individual validation for detailed per-field errors
			cols := make(map[string]*runtimev1.StructType_Field, len(t.Schema.Fields))
			for _, f := range t.Schema.Fields {
				cols[strings.ToLower(f.Name)] = f
			}
			for _, d := range subsetDims {
				if err := e.validateDimension(ctx, t, d, cols); err != nil {
					res.OtherErrs = append(res.OtherErrs, fmt.Errorf("rollup[%d]: %w", i, err))
				}
			}
			for _, m := range subsetMeasures {
				if m.Type != runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE || m.Window != nil {
					continue
				}
				// Only the default expression is validated against the rollup table: exact queries never route to rollups.
				if err := e.validateMeasureExpression(ctx, t, m.Expression); err != nil {
					res.OtherErrs = append(res.OtherErrs, fmt.Errorf("rollup[%d]: invalid expression for measure %q: %w", i, m.Name, err))
				}
			}
		}
	}
}

// resolves the parent metrics view and inherits the dimensions and measures it selects,
// merging the current metrics view's presentation overrides (its own dimensions and measures) over them.
func (e *Executor) resolveParentMetricsView(ctx context.Context) error {
	if e.metricsView.Parent == "" {
		// No parent metrics view to normalize
		return nil
	}
	// Resolve the parent metrics view
	ctrl, err := e.rt.Controller(ctx, e.instanceID)
	if err != nil {
		return fmt.Errorf("failed to get controller: %w", err)
	}
	// Get a copy of the parent, since validating the derived metrics view modifies the fields it inherits.
	res, err := ctrl.Get(ctx, &runtimev1.ResourceName{
		Name: e.metricsView.Parent,
		Kind: runtime.ResourceKindMetricsView,
	}, true)
	if err != nil {
		return fmt.Errorf("failed to get parent metrics view %q: %w", e.metricsView.Parent, err)
	}
	if res.GetMetricsView() == nil {
		return fmt.Errorf("parent resource %q is not a metrics view", e.metricsView.Parent)
	}
	if res.GetMetricsView().State.ValidSpec == nil {
		return fmt.Errorf("parent metrics view %q is invalid", e.metricsView.Parent)
	}
	parent := res.GetMetricsView().State.ValidSpec

	e.metricsView.Connector = parent.Connector
	e.metricsView.Database = parent.Database
	e.metricsView.DatabaseSchema = parent.DatabaseSchema
	e.metricsView.Table = parent.Table
	e.metricsView.Model = parent.Model
	e.metricsView.CacheEnabled = parent.CacheEnabled
	e.metricsView.CacheKeySql = parent.CacheKeySql
	e.metricsView.CacheKeyTtlSeconds = parent.CacheKeyTtlSeconds
	// If the metrics view doesn't have a time dimension, use the parent's time dimension
	if e.metricsView.TimeDimension == "" {
		e.metricsView.TimeDimension = parent.TimeDimension
	}

	// Override the dimensions and measures in the normalized metrics view if defined in the current metrics view.
	names := make([]string, 0, len(parent.Dimensions))
	timeDim := ""
	for _, d := range parent.Dimensions {
		if strings.EqualFold(d.Name, e.metricsView.TimeDimension) {
			timeDim = d.Name
		}
		names = append(names, d.Name)
	}
	names, err = fieldselectorpb.Resolve(e.metricsView.ParentDimensions, names)
	if err != nil {
		return fmt.Errorf("failed to resolve parent dimensions selector: %w", err)
	}
	// add timeDim to the list of names if it exists and not selected by field selector
	if timeDim != "" && !slices.Contains(names, timeDim) {
		names = append(names, timeDim)
	}
	filteredDims := make([]*runtimev1.MetricsViewSpec_Dimension, 0, len(parent.Dimensions))
	for _, d := range parent.Dimensions {
		if slices.Contains(names, d.Name) {
			filteredDims = append(filteredDims, d)
		}
	}
	// The derived metrics view's own dimensions only override the presentation of the selected parent dimensions.
	for _, o := range e.metricsView.Dimensions {
		i, err := overriddenFieldIndex("dimension", "parent_dimensions", e.metricsView.Parent, o.Name, filteredDims, parent.Dimensions)
		if err != nil {
			return err
		}
		d := filteredDims[i]
		if o.DisplayName != "" {
			d.DisplayName = o.DisplayName
		}
		if o.Description != "" {
			d.Description = o.Description
		}
		if len(o.Tags) > 0 {
			d.Tags = o.Tags
		}
	}
	e.metricsView.Dimensions = filteredDims

	names = make([]string, 0, len(parent.Measures))
	for _, m := range parent.Measures {
		names = append(names, m.Name)
	}
	names, err = fieldselectorpb.Resolve(e.metricsView.ParentMeasures, names)
	if err != nil {
		return fmt.Errorf("failed to resolve parent measures selector: %w", err)
	}
	filteredMeasures := make([]*runtimev1.MetricsViewSpec_Measure, 0, len(parent.Measures))
	for _, m := range parent.Measures {
		if slices.Contains(names, m.Name) {
			filteredMeasures = append(filteredMeasures, m)
		}
	}
	// The derived metrics view's own measures only override the presentation of the selected parent measures.
	for _, o := range e.metricsView.Measures {
		i, err := overriddenFieldIndex("measure", "parent_measures", e.metricsView.Parent, o.Name, filteredMeasures, parent.Measures)
		if err != nil {
			return err
		}
		m := filteredMeasures[i]
		if o.DisplayName != "" {
			m.DisplayName = o.DisplayName
		}
		if o.Description != "" {
			m.Description = o.Description
		}
		if len(o.Tags) > 0 {
			m.Tags = o.Tags
		}
		// A measure has either a format preset or a d3 format, so setting one replaces the parent's other one.
		if o.FormatPreset != "" {
			m.FormatPreset = o.FormatPreset
			m.FormatD3 = ""
			m.FormatD3Locale = nil
		}
		if o.FormatD3 != "" {
			m.FormatD3 = o.FormatD3
			m.FormatPreset = ""
		}
		if o.FormatD3Locale != nil {
			if m.FormatD3 == "" {
				return fmt.Errorf(`measure %q: "format_d3_locale" can only be overridden on a measure that has a "format_d3"`, o.Name)
			}
			m.FormatD3Locale = o.FormatD3Locale
		}
		// The parser only accepts true for these flags, so an override can turn them on but not off.
		m.LowerIsBetter = m.LowerIsBetter || o.LowerIsBetter
		m.ValidPercentOfTotal = m.ValidPercentOfTotal || o.ValidPercentOfTotal
	}
	e.metricsView.Measures = filteredMeasures

	// set selectors to nil now that they are resolved
	e.metricsView.ParentDimensions = nil
	e.metricsView.ParentMeasures = nil

	hasAccessRule := false
	for _, rule := range e.metricsView.SecurityRules {
		if rule.GetAccess() != nil {
			hasAccessRule = true
			break
		}
	}
	// append all parent security rules to the metrics view, except access if its already defined in the metrics view
	for _, rule := range parent.SecurityRules {
		if rule.GetAccess() != nil && hasAccessRule {
			continue // skip access rules if already defined in the metrics view
		}
		e.metricsView.SecurityRules = append(e.metricsView.SecurityRules, rule)
	}

	// If the metrics view doesn't have a watermark expression, use the parent's watermark expression
	if e.metricsView.WatermarkExpression == "" {
		e.metricsView.WatermarkExpression = parent.WatermarkExpression
	}
	// If the metrics view doesn't have a first day of week, use the parent's first day of week
	if e.metricsView.FirstDayOfWeek == 0 {
		e.metricsView.FirstDayOfWeek = parent.FirstDayOfWeek
	}
	// If the metrics view doesn't have a first month of year, use the parent's first month of year
	if e.metricsView.FirstMonthOfYear == 0 {
		e.metricsView.FirstMonthOfYear = parent.FirstMonthOfYear
	}
	// If the metrics view has a smallest time grain, make sure it is greater than or equal to the parent's smallest time grain.
	if e.metricsView.SmallestTimeGrain != runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED {
		if e.metricsView.SmallestTimeGrain < parent.SmallestTimeGrain {
			return fmt.Errorf("invalid smallest time grain %s in metrics view %q, must be greater than or equal to parent metrics view smallest time grain %s", e.metricsView.SmallestTimeGrain, e.metricsView.Parent, parent.SmallestTimeGrain)
		}
	} else {
		e.metricsView.SmallestTimeGrain = parent.SmallestTimeGrain
	}
	// If the metrics view doesn't have ai instructions, use the parent's ai instructions
	if e.metricsView.AiInstructions == "" {
		e.metricsView.AiInstructions = parent.AiInstructions
	}
	// If the metrics view doesn't have a tag order, use the parent's tag order,
	// leaving out tags that none of the selected dimensions and measures have.
	if len(e.metricsView.TagOrder) == 0 {
		tags := fieldTags(e.metricsView)
		for _, tag := range parent.TagOrder {
			if tags[tag] {
				e.metricsView.TagOrder = append(e.metricsView.TagOrder, tag)
			}
		}
	}

	return nil
}

// overriddenFieldIndex returns the index in selected of the parent field that a derived metrics view overrides.
// The kind is "dimension" or "measure", and selectorKey is the YAML key that selects the parent's fields of that kind.
func overriddenFieldIndex[T interface{ GetName() string }](kind, selectorKey, parentName, name string, selected, all []T) (int, error) {
	matches := func(f T) bool { return strings.EqualFold(f.GetName(), name) }
	if i := slices.IndexFunc(selected, matches); i >= 0 {
		return i, nil
	}
	if slices.ContainsFunc(all, matches) {
		return -1, fmt.Errorf("%s %q is overridden, but %q does not select it", kind, name, selectorKey)
	}
	return -1, fmt.Errorf("%s %q is overridden, but parent metrics view %q has no %s with that name", kind, name, parentName, kind)
}

// validateAllDimensionsAndMeasures validates all dimensions and measures with one query. It returns an error if any of the expressions are invalid.
func (e *Executor) validateAllDimensionsAndMeasures(ctx context.Context, t *drivers.OlapTable, mv *runtimev1.MetricsViewSpec) error {
	dialect := e.olap.Dialect()
	var dimExprs []string
	var unnestClauses []string
	var groupIndexes []string
	escapeTable := dialect.EscapeTable(t.Database, t.DatabaseSchema, t.Name)
	for idx, d := range mv.Dimensions {
		dimExpr, unnestClause, err := dialect.DimensionSelect(escapeTable, d)
		if err != nil {
			return fmt.Errorf("failed to validate dimension %q: %w", d.Name, err)
		}
		dimExprs = append(dimExprs, dimExpr)
		if unnestClause != "" {
			unnestClauses = append(unnestClauses, unnestClause)
		}
		groupIndexes = append(groupIndexes, strconv.Itoa(idx+1))
	}
	var metricExprs []string
	for _, m := range mv.Measures {
		if m.Type != runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE || m.Window != nil { // TODO: Validate advanced measures
			continue
		}
		metricExprs = append(metricExprs, "("+m.Expression+")")
		if m.ExactExpression != "" {
			metricExprs = append(metricExprs, "("+m.ExactExpression+")")
		}
	}
	var query string
	if len(dimExprs) == 0 && len(metricExprs) == 0 {
		// No metric and dimension, nothing to check
		return nil
	}
	if len(dimExprs) == 0 {
		// Only metrics
		query = fmt.Sprintf("SELECT 1, %s FROM %s GROUP BY 1", strings.Join(metricExprs, ","), e.olap.Dialect().EscapeTable(t.Database, t.DatabaseSchema, t.Name))
	} else if len(metricExprs) == 0 {
		// No metrics
		query = fmt.Sprintf(
			"SELECT %s FROM %s %s GROUP BY %s",
			strings.Join(dimExprs, ","),
			e.olap.Dialect().EscapeTable(t.Database, t.DatabaseSchema, t.Name),
			strings.Join(unnestClauses, ""),
			strings.Join(groupIndexes, ","),
		)
	} else {
		query = fmt.Sprintf(
			"SELECT %s, %s FROM %s %s GROUP BY %s",
			strings.Join(dimExprs, ","),
			strings.Join(metricExprs, ","),
			e.olap.Dialect().EscapeTable(t.Database, t.DatabaseSchema, t.Name),
			strings.Join(unnestClauses, ""),
			strings.Join(groupIndexes, ","),
		)
	}
	err := e.olap.Exec(ctx, &drivers.Statement{
		Query:           query,
		DryRun:          true,
		QueryAttributes: e.queryAttributes,
	})
	if err != nil {
		return fmt.Errorf("failed to validate dims and metrics: %w", err)
	}
	return nil
}

// validateIndividualDimensionsAndMeasures validates each dimension and measure individually.
// It adds validation errors to the provided res.
func (e *Executor) validateIndividualDimensionsAndMeasures(ctx context.Context, t *drivers.OlapTable, mv *runtimev1.MetricsViewSpec, cols map[string]*runtimev1.StructType_Field, res *ValidateMetricsViewResult) {
	// Validate dimensions and measures concurrently with a limit of 10 concurrent validations
	var mu sync.Mutex
	var grp errgroup.Group
	grp.SetLimit(validateConcurrencyLimit)

	// Check dimension expressions are valid
	for idx, d := range mv.Dimensions {
		idx := idx
		d := d
		grp.Go(func() error {
			err := e.validateDimension(ctx, t, d, cols)
			if err != nil {
				mu.Lock()
				defer mu.Unlock()

				res.DimensionErrs = append(res.DimensionErrs, IndexErr{
					Idx: idx,
					Err: err,
				})
			}
			return nil
		})
	}

	// Check measure expressions are valid
	for idx, m := range mv.Measures {
		if m.Type != runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE || m.Window != nil { // TODO: Validate advanced measures
			continue
		}

		idx := idx
		m := m
		grp.Go(func() error {
			err := e.validateMeasureExpression(ctx, t, m.Expression)
			if err != nil {
				mu.Lock()
				defer mu.Unlock()

				res.MeasureErrs = append(res.MeasureErrs, IndexErr{
					Idx: idx,
					Err: fmt.Errorf("invalid expression for measure %q: %w", m.Name, err),
				})
			}
			return nil
		})

		if m.ExactExpression == "" {
			continue
		}
		grp.Go(func() error {
			err := e.validateMeasureExpression(ctx, t, m.ExactExpression)
			if err != nil {
				mu.Lock()
				defer mu.Unlock()

				res.MeasureErrs = append(res.MeasureErrs, IndexErr{
					Idx: idx,
					Err: fmt.Errorf("invalid exact_expression for measure %q: %w", m.Name, err),
				})
			}
			return nil
		})
	}

	// Wait for all validations to complete.
	// The goroutines report validation errors in res, so Wait only fails if one of them panicked;
	// that must still fail validation rather than pass it.
	if err := grp.Wait(); err != nil {
		errgroup.LogPanic(e.rt.Logger, "panic while validating metrics view", err, zap.String("instance_id", e.instanceID), observability.ZapCtx(ctx))
		res.OtherErrs = append(res.OtherErrs, fmt.Errorf("failed to validate dimensions and measures: %w", err))
	}

	// Sort errors by index (for stable output)
	slices.SortFunc(res.DimensionErrs, func(a, b IndexErr) int { return a.Idx - b.Idx })
	slices.SortFunc(res.MeasureErrs, func(a, b IndexErr) int { return a.Idx - b.Idx })
}

// validateAndNormalizeAnnotations validates the annotations by checking the model/table defined with expected columns.
// Rewrites the annotations to use the resolved table name from the defined model.
// Resolves the measure selector and stores the resolved measures in the annotation.
func (e *Executor) validateAndNormalizeAnnotations(ctx context.Context, mv *runtimev1.MetricsViewSpec, res *ValidateMetricsViewResult) error {
	allMeasures := make([]string, 0, len(mv.Measures))
	for _, m := range mv.Measures {
		allMeasures = append(allMeasures, m.Name)
	}

	// Get the controller used for getting the annotation's model
	ct, err := e.rt.Controller(ctx, e.instanceID)
	if err != nil {
		return fmt.Errorf("failed to get controller: %w", err)
	}

	// Different models could be in the same or different connector. Maintain a map to reuse connections.
	olaps := make(map[string]drivers.OLAPStore)
	olapReleases := make([]func(), 0)
	for _, annotation := range mv.Annotations {
		// Resolve the measures selector
		annotation.Measures, err = fieldselectorpb.ResolveFields(annotation.Measures, annotation.MeasuresSelector, allMeasures)
		if err != nil {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf("invalid measures for annotation %q: %w", annotation.Name, err))
		}
		annotation.MeasuresSelector = nil

		if annotation.Model != "" {
			res, err := ct.Get(ctx, &runtimev1.ResourceName{Name: annotation.Model, Kind: runtime.ResourceKindModel}, false)
			if err == nil && res.GetModel().State.ResultTable != "" {
				annotation.Table = res.GetModel().State.ResultTable
				annotation.Connector = res.GetModel().State.ResultConnector
			} else {
				annotation.Table = annotation.Model
			}
		}

		// Get the connector for the model either from the map or acquire a new one
		olap, ok := olaps[annotation.Connector]
		if !ok {
			var release func()
			olap, release, err = e.rt.OLAP(ctx, e.instanceID, annotation.Connector)
			if err != nil {
				res.OtherErrs = append(res.OtherErrs, fmt.Errorf("failed to acquire connection to table %q for annotation %q: %w", annotation.Table, annotation.Name, err))
				break // other connections might fail as well
			}
			olapReleases = append(olapReleases, release)
		}

		// Get the table schema
		tableSchema, err := olap.InformationSchema().Lookup(ctx, annotation.Database, annotation.DatabaseSchema, annotation.Table)
		if err != nil {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf("failed to get table details %q for annotation %q: %w", annotation.Table, annotation.Name, err))
			continue
		}

		// Validate the table for required columns and save metadata about optional columns. This metadata will be used during querying the table.
		var hasTime, hasDesc bool
		for _, field := range tableSchema.Schema.Fields {
			switch field.Name {
			case "time":
				hasTime = true

			case "time_end":
				annotation.HasTimeEnd = true

			case "duration":
				annotation.HasDuration = true

			case "description":
				hasDesc = true
			}
		}

		if !hasTime {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf(`table %q for annotation %q does not have the required "time" column`, annotation.Table, annotation.Name))
		}
		if !hasDesc {
			res.OtherErrs = append(res.OtherErrs, fmt.Errorf(`table %q for annotation %q does not have the required "description" column`, annotation.Table, annotation.Name))
		}
	}

	for _, release := range olapReleases {
		release()
	}

	return nil
}

// validateTimeDimension validates the time dimension in the metrics view.
func (e *Executor) validateTimeDimension(ctx context.Context, t *drivers.OlapTable, tableSchema map[string]*runtimev1.StructType_Field, res *ValidateMetricsViewResult) {
	if e.metricsView.TimeDimension == "" {
		return
	}

	// Time dimension should either be defined in the metrics view or exist in the table schema if referring to a model column directly
	for _, d := range e.metricsView.Dimensions {
		if !strings.EqualFold(d.Name, e.metricsView.TimeDimension) {
			continue
		}

		dialect := e.olap.Dialect()
		expr, err := dialect.MetricsViewDimensionExpression(d)
		if err != nil {
			res.TimeDimensionErr = fmt.Errorf("failed to validate time dimension %q: %w", e.metricsView.TimeDimension, err)
			return
		}

		query := fmt.Sprintf("SELECT %s FROM %s LIMIT 0", expr, dialect.EscapeTable(t.Database, t.DatabaseSchema, t.Name))
		schema, err := e.olap.QuerySchema(ctx, query, nil)
		if err != nil {
			res.TimeDimensionErr = fmt.Errorf("failed to validate time dimension %q: %w", e.metricsView.TimeDimension, err)
			return
		}
		if len(schema.Fields) == 0 {
			res.TimeDimensionErr = fmt.Errorf("time dimension %q is not a column in table %q or defined in metrics view", e.metricsView.TimeDimension, e.metricsView.Table)
			return
		}
		typeCode := schema.Fields[0].Type.Code

		if typeCode != runtimev1.Type_CODE_TIMESTAMP && typeCode != runtimev1.Type_CODE_DATE && !(e.olap.Dialect().String() == drivers.DialectNamePinot && typeCode == runtimev1.Type_CODE_INT64) {
			res.TimeDimensionErr = fmt.Errorf("time dimension %q is not a TIMESTAMP column, got %s", e.metricsView.TimeDimension, typeCode)
		}
		return
	}

	// If the time dimension is not defined in the metrics view dimensions, check if it exists in the table schema
	f, ok := tableSchema[strings.ToLower(e.metricsView.TimeDimension)]
	if !ok {
		res.TimeDimensionErr = fmt.Errorf("timeseries %q is not a column in table %q or defined in metrics view", e.metricsView.TimeDimension, e.metricsView.Table)
		return
	} else if f.Type.Code != runtimev1.Type_CODE_TIMESTAMP && f.Type.Code != runtimev1.Type_CODE_DATE && !(e.olap.Dialect().String() == drivers.DialectNamePinot && f.Type.Code == runtimev1.Type_CODE_INT64) {
		res.TimeDimensionErr = fmt.Errorf("time dimension %q is not a TIMESTAMP column, got %s", e.metricsView.TimeDimension, f.Type.Code)
		return
	}
}

// validateDimensionFilterScope validates a dimension's scope against the underlying table.
func (e *Executor) validateDimensionFilterScope(ctx context.Context, t *drivers.OlapTable, d *runtimev1.MetricsViewSpec_Dimension) error {
	if len(e.metricsView.Rollups) > 0 {
		return fmt.Errorf("dimension %q: filter_scope is not supported with rollups", d.Name)
	}
	dialect := e.olap.Dialect()
	err := e.olap.Exec(ctx, &drivers.Statement{
		Query:           fmt.Sprintf("SELECT CASE WHEN (%s) THEN TRUE ELSE FALSE END FROM %s", d.FilterScope, dialect.EscapeTable(t.Database, t.DatabaseSchema, t.Name)),
		DryRun:          true,
		QueryAttributes: e.queryAttributes,
	})
	if err != nil {
		return fmt.Errorf("failed to validate filter_scope for dimension %q: %w", d.Name, err)
	}
	return nil
}

// validateDimension validates a metrics view dimension.
func (e *Executor) validateDimension(ctx context.Context, t *drivers.OlapTable, d *runtimev1.MetricsViewSpec_Dimension, fields map[string]*runtimev1.StructType_Field) error {
	// Validate with a simple check if it's a column
	if d.Column != "" {
		if _, isColumn := fields[strings.ToLower(d.Column)]; !isColumn {
			return fmt.Errorf("failed to validate dimension %q: column %q not found in table", d.Name, d.Column)
		}
		if !d.Unnest && d.LookupTable == "" {
			// for dimensions that have column and no unnest or lookup skip the expr validation since the above validation is enough
			return nil
		}
	}

	dialect := e.olap.Dialect()
	escapeTable := dialect.EscapeTable(t.Database, t.DatabaseSchema, t.Name)
	expr, unnestClause, err := dialect.DimensionSelect(escapeTable, d)
	if err != nil {
		return fmt.Errorf("failed to validate dimension %q: %w", d.Name, err)
	}

	// Validate with a query if it's an expression
	err = e.olap.Exec(ctx, &drivers.Statement{
		Query:           fmt.Sprintf("SELECT %s FROM %s %s GROUP BY 1", expr, escapeTable, unnestClause),
		DryRun:          true,
		QueryAttributes: e.queryAttributes,
	})
	if err != nil {
		return fmt.Errorf("failed to validate expression for dimension %q: %w", d.Name, err)
	}
	return nil
}

// validateLookupGroupByKeyDimensions dry-runs, for each dimension with lookup_group_by_key, the two-level query that the flag generates:
// the key grouped in a sub-select and the lookup resolved over it.
// It catches a lookup_default_expression that references anything but constants and the key column, which no other validation sees.
// Without a lookup_default_expression, the query only resolves the key with the lookup expression that the dimension validation already checks, so it is skipped,
// as are dimensions that already failed validation.
func (e *Executor) validateLookupGroupByKeyDimensions(ctx context.Context, t *drivers.OlapTable, mv *runtimev1.MetricsViewSpec, res *ValidateMetricsViewResult) {
	failed := make(map[int]bool, len(res.DimensionErrs))
	for _, ie := range res.DimensionErrs {
		failed[ie.Idx] = true
	}
	for idx, d := range mv.Dimensions {
		if !d.GetLookupGroupByKey() || d.LookupDefaultExpression == "" || failed[idx] {
			continue
		}
		err := e.validateLookupGroupByKey(ctx, t, d)
		if err != nil {
			res.DimensionErrs = append(res.DimensionErrs, IndexErr{Idx: idx, Err: err})
		}
	}
	slices.SortFunc(res.DimensionErrs, func(a, b IndexErr) int { return a.Idx - b.Idx })
}

// validateLookupGroupByKey dry-runs the two-level query that lookup_group_by_key generates for one dimension.
func (e *Executor) validateLookupGroupByKey(ctx context.Context, t *drivers.OlapTable, d *runtimev1.MetricsViewSpec_Dimension) error {
	dialect := e.olap.Dialect()
	const innerAlias = "t0"
	keyAlias := lookupKeyAlias(d)
	expr, err := dialect.LookupExpr(d.LookupTable, d.LookupValueColumn, dialect.EscapeMemberAlias(innerAlias, keyAlias), d.LookupDefaultExpression)
	if err != nil {
		return fmt.Errorf("failed to validate dimension %q: %w", d.Name, err)
	}

	err = e.olap.Exec(ctx, &drivers.Statement{
		Query: fmt.Sprintf(
			"SELECT (%s) AS %s FROM (SELECT (%s) AS %s FROM %s GROUP BY 1) %s GROUP BY 1",
			expr, dialect.EscapeAlias(d.Name), metricsview.LookupKeyExpr(dialect, d), dialect.EscapeAlias(keyAlias), dialect.EscapeTable(t.Database, t.DatabaseSchema, t.Name), innerAlias,
		),
		DryRun:          true,
		QueryAttributes: e.queryAttributes,
	})
	if err != nil {
		return fmt.Errorf("failed to validate dimension %q with lookup_group_by_key (lookup_default_expression may only reference constants and the key column): %w", d.Name, err)
	}
	return nil
}

// validateMeasureExpression validates a metrics view measure's expression (or exact_expression) with a dry run.
func (e *Executor) validateMeasureExpression(ctx context.Context, t *drivers.OlapTable, expr string) error {
	err := e.olap.Exec(ctx, &drivers.Statement{
		Query:           fmt.Sprintf("SELECT 1, (%s) FROM %s GROUP BY 1", expr, e.olap.Dialect().EscapeTable(t.Database, t.DatabaseSchema, t.Name)),
		DryRun:          true,
		QueryAttributes: e.queryAttributes,
	})
	return err
}

// validateAndRewriteSchema validates that the metrics view's measures are numeric.
// Makes two changes to the spec -
//  1. Populates the DataType field of each measure and dimension in the metrics view.
//  2. Separates the time dimensions from regular dimensions and populates the TimeDimensions field in the metrics view.
func (e *Executor) validateAndRewriteSchema(ctx context.Context, res *ValidateMetricsViewResult) error {
	// Resolve the schema of the metrics view's dimensions and measures
	schema, err := e.Schema(ctx)
	if err != nil {
		return err
	}
	types := make(map[string]*runtimev1.Type, len(schema.Fields))
	for _, f := range schema.Fields {
		types[strings.ToLower(f.Name)] = f.Type
	}

	// Check that the measures are not strings
	for i, m := range e.metricsView.Measures {
		typ, ok := types[strings.ToLower(m.Name)]
		if !ok {
			// Don't error: schemas are not always reliable
			continue
		}

		if !isNumericMeasureType(typ) {
			res.MeasureErrs = append(res.MeasureErrs, IndexErr{
				Idx: i,
				Err: fmt.Errorf("measure %q is of type %s, but must be a numeric type", m.Name, typ.Code),
			})
		}
		m.DataType = typ
	}

	// Check that the exact expressions are not strings either. The DataType stays that of the default expression.
	err = e.validateExactExpressionTypes(ctx, res)
	if err != nil {
		return err
	}

	// Populate the dimension types and data types
	for _, d := range e.metricsView.Dimensions {
		// Find the dimension's data type, and infer the dimension type
		var code runtimev1.Type_Code
		typ, ok := types[strings.ToLower(d.Name)]
		if ok {
			code = typ.Code
			d.DataType = typ
		}

		// Don't infer the dimension type if it's already set
		if d.Type != runtimev1.MetricsViewSpec_DIMENSION_TYPE_UNSPECIFIED {
			continue
		}

		// Infer the dimension type
		switch code {
		case runtimev1.Type_CODE_TIMESTAMP, runtimev1.Type_CODE_TIME:
			// TIMESTAMP and TIME types always default to the TIME dimension type
			d.Type = runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME
		case runtimev1.Type_CODE_UNSPECIFIED, runtimev1.Type_CODE_DATE:
			// Unspecified types (e.g. if type detection failed) or DATE types only default to the TIME dimension type if they are the default time dimension.
			// Otherwise they default to CATEGORICAL.
			if strings.EqualFold(d.Name, e.metricsView.TimeDimension) {
				d.Type = runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME
			} else {
				d.Type = runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL
			}
		case runtimev1.Type_CODE_POINT, runtimev1.Type_CODE_POLYGON:
			d.Type = runtimev1.MetricsViewSpec_DIMENSION_TYPE_GEOSPATIAL
		default:
			// All other types default to CATEGORICAL
			d.Type = runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL
		}
	}

	return nil
}

// validateExactExpressionTypes checks that measures with an exact_expression produce a numeric type when computed exactly.
// It is a no-op when no measure defines an exact_expression, so the extra schema query only runs for metrics views that use the feature.
func (e *Executor) validateExactExpressionTypes(ctx context.Context, res *ValidateMetricsViewResult) error {
	hasExact := false
	for _, m := range e.metricsView.Measures {
		if m.ExactExpression != "" {
			hasExact = true
			break
		}
	}
	if !hasExact {
		return nil
	}

	schema, err := e.ExactSchema(ctx)
	if err != nil {
		return err
	}
	types := make(map[string]*runtimev1.Type, len(schema.Fields))
	for _, f := range schema.Fields {
		types[strings.ToLower(f.Name)] = f.Type
	}

	for i, m := range e.metricsView.Measures {
		if m.ExactExpression == "" {
			continue
		}
		typ, ok := types[strings.ToLower(m.Name)]
		if !ok {
			// Don't error: schemas are not always reliable
			continue
		}
		if !isNumericMeasureType(typ) {
			res.MeasureErrs = append(res.MeasureErrs, IndexErr{
				Idx: i,
				Err: fmt.Errorf("exact_expression of measure %q is of type %s, but must be a numeric type", m.Name, typ.Code),
			})
		}
	}

	return nil
}

// isNumericMeasureType returns false for types that a measure must not have (strings, timestamps, composite types).
func isNumericMeasureType(typ *runtimev1.Type) bool {
	switch typ.Code {
	case runtimev1.Type_CODE_TIMESTAMP, runtimev1.Type_CODE_DATE, runtimev1.Type_CODE_TIME, runtimev1.Type_CODE_STRING, runtimev1.Type_CODE_BYTES, runtimev1.Type_CODE_ARRAY, runtimev1.Type_CODE_STRUCT, runtimev1.Type_CODE_MAP, runtimev1.Type_CODE_JSON, runtimev1.Type_CODE_UUID:
		return false
	default:
		return true
	}
}

// fieldTags returns the tags set on the metrics view's dimensions and measures.
// It trims them the same way dashboards do.
func fieldTags(mv *runtimev1.MetricsViewSpec) map[string]bool {
	tags := make(map[string]bool)
	for _, d := range mv.Dimensions {
		for _, tag := range d.Tags {
			tags[strings.TrimSpace(tag)] = true
		}
	}
	for _, m := range mv.Measures {
		for _, tag := range m.Tags {
			tags[strings.TrimSpace(tag)] = true
		}
	}
	return tags
}
