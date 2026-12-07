package executor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/duckdb"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/pkg/driverutil"
	"go.uber.org/zap"
)

// rewriteQueryForPivot rewrites a query for pivoting if qry.PivotOn is not empty or qry.PivotMeasuresOnRows is set.
// It rewrites queries with PivotOn fields to a simpler underlying query,
// and returns a pivotAST that represents a PIVOT query against the results of the underlying query.
func (e *Executor) rewriteQueryForPivot(qry *metricsview.Query) (*pivotAST, bool, error) {
	// Skip if we're not pivoting.
	// Measures on rows without pivoted dimensions still counts: the measures are transposed into rows.
	if len(qry.PivotOn) == 0 && !qry.PivotMeasuresOnRows {
		return nil, false, nil
	}

	// Check pivot fields are dims (not measures)
	for _, f := range qry.PivotOn {
		var found bool
		for _, d := range qry.Dimensions {
			if d.Name == f {
				found = true
				break
			}
		}
		if !found {
			return nil, false, fmt.Errorf("pivot field %q not found in dimensions", f)
		}
	}

	// Check sort fields are non-pivoted dims
	for _, s := range qry.Sort {
		var found bool
		for _, d := range qry.Dimensions {
			if d.Name == s.Name {
				found = true
				break
			}
		}
		if !found {
			return nil, false, fmt.Errorf("sort field %q is not a dimension (pivot queries can only sort on non-pivoted dimensions)", s.Name)
		}

		for _, f := range qry.PivotOn {
			if f == s.Name {
				return nil, false, fmt.Errorf("sort field %q is a pivot field (pivot queries can only sort on non-pivoted dimensions)", s.Name)
			}
		}
	}

	// Determine dialect for the PIVOT (in practice, this currently always becomes DuckDB because it's the only OLAP that supports pivoting)
	dialect := e.olap.Dialect()
	if !dialect.CanPivot() {
		dialect = duckdb.DialectDuckDB
	}

	// Build a pivotAST based on fields to apply during and after the pivot (instead of in the underlying query)
	ast := &pivotAST{
		keep:            nil, // Populated below
		on:              qry.PivotOn,
		using:           nil, // Populated below
		orderBy:         nil, // Populated below
		limit:           qry.Limit,
		offset:          qry.Offset,
		measuresOnRows:  qry.PivotMeasuresOnRows,
		useDisplayNames: qry.UseDisplayNames,
		dialect:         dialect,
	}
	for _, d := range qry.Dimensions {
		var found bool
		for _, f := range qry.PivotOn {
			if f == d.Name {
				found = true
				break
			}
		}
		if !found {
			ast.keep = append(ast.keep, d.Name)
		}
	}
	if ast.measuresOnRows {
		// The measures are unpivoted into value slots before the PIVOT, so the slots are what gets pivoted.
		ast.measureGroups = pivotMeasureGroups(qry.Measures)
		for _, slot := range pivotSlots(ast.measureGroups) {
			ast.using = append(ast.using, slot.name)
		}
	} else {
		for _, m := range qry.Measures {
			ast.using = append(ast.using, m.Name)
		}
	}
	for _, f := range qry.Sort {
		ast.orderBy = append(ast.orderBy, metricsview.OrderFieldNode(f))
	}

	// Remove parameters from the underlying query that are now handled in the pivot AST
	qry.PivotOn = nil
	qry.PivotMeasuresOnRows = false
	qry.Sort = nil
	qry.Limit = nil
	qry.Offset = nil
	qry.UseDisplayNames = false

	return ast, true, nil
}

// executePivotExport executes a PIVOT query prepared using rewriteQueryForPivot, and exports the result to a file in the given format.
func (e *Executor) executePivotExport(ctx context.Context, ast *metricsview.AST, pivot *pivotAST, format drivers.FileFormat, headers []string, conditionalFormats []*runtimev1.MetricsViewAggregationConditionalFormat) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, defaultPivotExportTimeout)
	defer cancel()

	// Build underlying SQL
	underlyingSQL, args, err := ast.SQL()
	if err != nil {
		return "", err
	}

	// If the metrics view's connector doesn't support pivoting, we export the underlying (non-pivoted) data to a Parquet file, and handover to DuckDB to do the pivot.
	pivotConnector := e.metricsView.Connector
	if !e.olap.Dialect().CanPivot() {
		// Export non-pivoted data to a temporary Parquet file
		path, err := e.executeExport(ctx, "parquet", e.metricsView.Connector, map[string]any{
			"sql":  underlyingSQL,
			"args": args,
		}, driverutil.FileOptions{})
		if err != nil {
			return "", fmt.Errorf("failed to execute pre-pivot export: %w", err)
		}
		defer os.Remove(path)

		// Hard-code DuckDB as the connector that executes the pivot
		pivotConnector = "duckdb"
		underlyingSQL = fmt.Sprintf("SELECT * FROM %s", duckdb.DialectDuckDB.EscapeStringValue(path))
		args = nil

		// Check for consistency with rewriteQueryForPivot
		if pivot.dialect.String() != drivers.DialectNameDuckDB {
			return "", fmt.Errorf("cannot execute pivot: the pivot AST fell back to dialect %q, not DuckDB", pivot.dialect.String())
		}
	}

	// Unfortunately, DuckDB does not support passing args to a PIVOT query.
	// So we stage the underlying data in a temporary table and run the PIVOT against that table instead.
	olap, release, err := e.rt.OLAP(ctx, e.instanceID, pivotConnector)
	if err != nil {
		return "", fmt.Errorf("failed to acquire OLAP for serving pivot: %w", err)
	}
	defer release()

	var path string
	err = olap.WithConnection(ctx, e.priority, func(wrappedCtx context.Context, ensuredCtx context.Context) error {
		// Stage the underlying data in a temporary table
		alias, err := randomString("t", 8)
		if err != nil {
			return fmt.Errorf("failed to generate random alias: %w", err)
		}
		err = olap.Exec(wrappedCtx, &drivers.Statement{
			Query:           fmt.Sprintf("CREATE TEMPORARY TABLE %s AS (%s)", alias, underlyingSQL),
			Args:            args,
			QueryAttributes: e.queryAttributes,
		})
		if err != nil {
			return fmt.Errorf("failed to stage underlying data for pivot: %w", err)
		}

		// Defer cleanup of the temporary table
		defer e.dropPivotTable(ctx, ensuredCtx, olap, alias)

		// Guard against pivots that would generate too many columns.
		// A pivot produces one column per distinct combination of the pivoted dimension values, times the number of measures.
		// Pivots are executed in DuckDB, an overly wide pivot fails with an opaque error; we detect it up front to return a clear, actionable message instead.
		if err := e.checkPivotColumns(wrappedCtx, olap, alias, pivot); err != nil {
			return err
		}

		// With measures on rows, stage the unpivoted data (one row per underlying row and measure) in a second temporary table that the PIVOT runs against.
		if pivot.measuresOnRows {
			types, err := e.pivotColumnTypes(wrappedCtx, olap, alias)
			if err != nil {
				return err
			}
			unpivotSQL, err := pivot.unpivotSQL(ast, alias, types)
			if err != nil {
				return err
			}
			unpivotAlias := alias + "_measures"
			err = olap.Exec(wrappedCtx, &drivers.Statement{
				Query:           fmt.Sprintf("CREATE TEMPORARY TABLE %s AS (%s)", unpivotAlias, unpivotSQL),
				QueryAttributes: e.queryAttributes,
			})
			if err != nil {
				return fmt.Errorf("failed to stage unpivoted measures for pivot: %w", err)
			}
			defer e.dropPivotTable(ctx, ensuredCtx, olap, unpivotAlias)
			alias = unpivotAlias
		}

		// With measures on rows and pivoted dimensions, the measure column takes a name none of the pivoted columns has.
		// The pivoted columns are named by the pivoted values, so their names are read from the data first.
		var pivotedColumns []string
		if pivot.measuresOnRows && len(pivot.on) > 0 {
			b := &strings.Builder{}
			b.WriteString("(")
			if err := pivot.writePivot(b, ast, alias); err != nil {
				return err
			}
			b.WriteString(")")
			types, err := e.pivotColumnTypes(wrappedCtx, olap, b.String())
			if err != nil {
				return err
			}
			for name := range types {
				if !slices.Contains(pivot.keep, name) && name != pivotMeasureKeyColumn && name != pivotMeasureOrderColumn {
					pivotedColumns = append(pivotedColumns, name)
				}
			}
		}

		// Build the PIVOT query
		pivotSQL, err := pivot.SQL(ast, alias, pivotedColumns)
		if err != nil {
			return err
		}

		// Execute the pivot export
		opts := driverutil.FileOptions{
			Headers:            headers,
			ConditionalFormats: pivot.conditionalFormats(conditionalFormats),
		}
		// Only the XLSX writer formats numbers and times.
		if format == drivers.FileFormatXLSX {
			opts.NumberFormats = pivot.numberFormats(func(measure string) (driverutil.MeasureFormat, bool) {
				return e.xlsxMeasureFormat(ast.Query, measure)
			})
			opts.TimeColumns = pivot.timeColumns(ast.Query)
		}
		path, err = e.executeExport(wrappedCtx, format, pivotConnector, map[string]any{
			"sql": pivotSQL,
		}, opts)
		if err != nil {
			// Backstop for wide pivots that slip past checkPivotColumns (e.g. wide column types overflow the block size
			// at a lower column count than the limit). DuckDB reports this as a "tuple width exceeds block size" error.
			if strings.Contains(err.Error(), "tuple width exceeds block size") {
				return fmt.Errorf("pivot produced too many columns to export; reduce the number of pivoted dimensions or filter the data to fewer values")
			}
			return fmt.Errorf("failed to execute pivot export: %w", err)
		}

		return nil
	})
	if err != nil {
		return "", err
	}
	return path, nil
}

// dropPivotTable drops a temporary table staged for a pivot export, logging instead of failing when the cleanup fails.
func (e *Executor) dropPivotTable(ctx, ensuredCtx context.Context, olap drivers.OLAPStore, alias string) {
	err := olap.Exec(ensuredCtx, &drivers.Statement{
		Query:           fmt.Sprintf("DROP TABLE %s", alias),
		QueryAttributes: e.queryAttributes,
	})
	if err != nil {
		l, err2 := e.rt.InstanceLogger(ctx, e.instanceID)
		if err2 == nil {
			l.Error("duckdb: failed to cleanup temporary table for pivot export", zap.Error(err))
		}
	}
}

// checkPivotColumns returns an error if the pivot would produce more columns than the configured limit.
// The staged data in tableName is queried for the number of distinct combinations of the pivoted dimensions,
// which is multiplied by the number of measures to estimate the resulting column count.
// The limit is a conservative safety cap (configurable via rill.metrics.pivot_export_column_limit); a limit of 0 disables the check.
func (e *Executor) checkPivotColumns(ctx context.Context, olap drivers.OLAPStore, tableName string, pivot *pivotAST) error {
	limit := e.instanceCfg.MetricsPivotExportColumnLimit
	if limit <= 0 || len(pivot.on) == 0 {
		return nil
	}

	var cols strings.Builder
	for i, on := range pivot.on {
		if i > 0 {
			cols.WriteString(", ")
		}
		cols.WriteString(pivot.dialect.EscapeIdentifier(on))
	}

	res, err := olap.Query(ctx, &drivers.Statement{
		Query:           fmt.Sprintf("SELECT count(*) FROM (SELECT DISTINCT %s FROM %s)", cols.String(), tableName),
		QueryAttributes: e.queryAttributes,
	})
	if err != nil {
		return fmt.Errorf("failed to check pivot cardinality: %w", err)
	}
	defer res.Close()

	if !res.Next() {
		return errors.New("failed to check pivot cardinality: no rows returned")
	}
	var distinctCombinations int64
	if err := res.Scan(&distinctCombinations); err != nil {
		return fmt.Errorf("failed to check pivot cardinality: %w", err)
	}

	measures := int64(len(pivot.using))
	if measures < 1 {
		measures = 1
	}
	columns := distinctCombinations * measures
	if columns > limit {
		return fmt.Errorf("pivot would produce %d columns (%d distinct combinations of the pivoted dimensions times %d measures), which exceeds the limit of %d; reduce the number of pivoted dimensions or filter the data to fewer values", columns, distinctCombinations, measures, limit)
	}

	return nil
}

// pivotColumnTypes returns the types of the columns of a staged table, or of a parenthesized query over one, by column name.
func (e *Executor) pivotColumnTypes(ctx context.Context, olap drivers.OLAPStore, from string) (map[string]runtimev1.Type_Code, error) {
	res, err := olap.Query(ctx, &drivers.Statement{
		Query:           fmt.Sprintf("SELECT * FROM %s LIMIT 0", from),
		QueryAttributes: e.queryAttributes,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to read the schema of the staged pivot data: %w", err)
	}
	defer res.Close()

	types := make(map[string]runtimev1.Type_Code, len(res.Schema.Fields))
	for _, f := range res.Schema.Fields {
		types[f.Name] = f.Type.Code
	}
	return types, nil
}

// pivotAST represents config for generating a PIVOT query.
type pivotAST struct {
	keep    []string
	on      []string
	using   []string
	orderBy []metricsview.OrderFieldNode
	limit   *int64
	offset  *int64

	// measuresOnRows transposes the measures onto rows: the underlying data is unpivoted into one row per measure group
	// with the measure's values in slots (see pivotSlot), and the slots are pivoted by the on dimensions instead of the measures.
	// The output has the kept dimensions first, then a measure column, then one column per pivoted value (and slot).
	// Without on dimensions, the output has the slots as columns instead.
	measuresOnRows bool
	measureGroups  []pivotMeasureGroup

	useDisplayNames bool
	dialect         drivers.Dialect
}

// pivotMeasureGroup is a measure that becomes a row when measures are on rows, with the comparison measures derived from it.
// The comparison measures fill the extra slots of the row instead of becoming rows of their own.
type pivotMeasureGroup struct {
	base     string
	previous string
	delta    string
	percent  string
}

// pivotMeasureGroups groups the query's measures by the measure they derive from.
// A comparison measure whose base is not in the query becomes a group of its own.
func pivotMeasureGroups(measures []metricsview.Measure) []pivotMeasureGroup {
	isComparison := func(m metricsview.Measure) bool {
		c := m.Compute
		return c != nil && (c.ComparisonValue != nil || c.ComparisonDelta != nil || c.ComparisonRatio != nil)
	}

	var groups []pivotMeasureGroup
	index := map[string]int{}
	for _, m := range measures {
		if isComparison(m) {
			continue
		}
		index[m.Name] = len(groups)
		groups = append(groups, pivotMeasureGroup{base: m.Name})
	}
	for _, m := range measures {
		if !isComparison(m) {
			continue
		}
		var base string
		switch {
		case m.Compute.ComparisonValue != nil:
			base = m.Compute.ComparisonValue.Measure
		case m.Compute.ComparisonDelta != nil:
			base = m.Compute.ComparisonDelta.Measure
		case m.Compute.ComparisonRatio != nil:
			base = m.Compute.ComparisonRatio.Measure
		}
		i, ok := index[base]
		if !ok {
			index[m.Name] = len(groups)
			groups = append(groups, pivotMeasureGroup{base: m.Name})
			continue
		}
		switch {
		case m.Compute.ComparisonValue != nil:
			groups[i].previous = m.Name
		case m.Compute.ComparisonDelta != nil:
			groups[i].delta = m.Name
		case m.Compute.ComparisonRatio != nil:
			groups[i].percent = m.Name
		}
	}
	return groups
}

// pivotSlot is a value column of the unpivoted data when measures are on rows: the measure's value, or one of its comparison values.
// Every group fills the same slots, so a group without a comparison measure gets NULL in that slot.
type pivotSlot struct {
	// name is the column in the unpivoted data
	name string
	// label is the alias of the pivoted column in exports with display names; rawLabel the alias without
	label    string
	rawLabel string
	// measure returns the measure of a group that fills the slot, or "" when the group has none
	measure func(g pivotMeasureGroup) string
}

// pivotSlots returns the slots the measure groups fill: the value, then the comparison slots at least one group has.
func pivotSlots(groups []pivotMeasureGroup) []pivotSlot {
	slots := []pivotSlot{{
		name:     "__value",
		label:    "Value",
		rawLabel: "value",
		measure:  func(g pivotMeasureGroup) string { return g.base },
	}}
	optional := []pivotSlot{
		{
			name:     "__previous",
			label:    "Previous",
			rawLabel: "previous",
			measure:  func(g pivotMeasureGroup) string { return g.previous },
		},
		{
			name:     "__delta",
			label:    "Δ",
			rawLabel: "delta",
			measure:  func(g pivotMeasureGroup) string { return g.delta },
		},
		{
			name:     "__delta_pct",
			label:    "Δ %",
			rawLabel: "delta_pct",
			measure:  func(g pivotMeasureGroup) string { return g.percent },
		},
	}
	for _, slot := range optional {
		for _, g := range groups {
			if slot.measure(g) != "" {
				slots = append(slots, slot)
				break
			}
		}
	}
	return slots
}

// The columns of the unpivoted data that hold the measure of a row when measures are on rows, and keep the rows in the query's measure order.
// They have internal names, since a dimension can be named "measure" (and DuckDB identifiers are case-insensitive);
// the final projection names the measure column for the output (see writeMeasureColumn) and drops the order column.
const (
	pivotMeasureKeyColumn   = "__rill_measure"
	pivotMeasureOrderColumn = "__rill_measure_order"
)

// slotAlias returns the alias of a slot's column in the output.
func (a *pivotAST) slotAlias(slot pivotSlot) string {
	if a.useDisplayNames {
		return slot.label
	}
	return slot.rawLabel
}

// unpivotSQL generates a query over the staged underlying data that has one row per underlying row and measure group:
// the kept and pivoted dimensions, the group's position, the measure's name (or display name) and the group's values in the slots.
// The groups are unioned, so each slot takes a type its measures share (see slotCast); types are the staged data's column types.
func (a *pivotAST) unpivotSQL(underlyingAST *metricsview.AST, underlyingAlias string, types map[string]runtimev1.Type_Code) (string, error) {
	if len(a.measureGroups) == 0 {
		return "", errors.New("pivot with measures on rows requires at least one measure")
	}
	slots := pivotSlots(a.measureGroups)
	casts := make(map[string]string, len(slots))
	for _, slot := range slots {
		casts[slot.name] = a.slotCast(slot, types)
	}

	var dims strings.Builder
	for _, fn := range append(append([]string{}, a.keep...), a.on...) {
		dims.WriteString(a.dialect.EscapeIdentifier(fn))
		dims.WriteString(", ")
	}

	b := &strings.Builder{}
	for i, g := range a.measureGroups {
		if i > 0 {
			b.WriteString(" UNION ALL ")
		}
		label := g.base
		if a.useDisplayNames {
			f, ok := findField(g.base, underlyingAST.Root.MeasureFields)
			if !ok {
				return "", fmt.Errorf("pivot measure %q not found in underlying query", g.base)
			}
			if f.DisplayName != "" {
				label = f.DisplayName
			}
		}

		b.WriteString("SELECT ")
		b.WriteString(dims.String())
		b.WriteString(strconv.Itoa(i))
		b.WriteString(" AS ")
		b.WriteString(a.dialect.EscapeIdentifier(pivotMeasureOrderColumn))
		b.WriteString(", ")
		b.WriteString(drivers.EscapeStringValue(label))
		b.WriteString(" AS ")
		b.WriteString(a.dialect.EscapeIdentifier(pivotMeasureKeyColumn))
		for _, slot := range slots {
			b.WriteString(", ")
			m := slot.measure(g)
			switch {
			case m == "":
				b.WriteString("NULL")
			case casts[slot.name] != "":
				b.WriteString("CAST(")
				b.WriteString(a.dialect.EscapeIdentifier(m))
				b.WriteString(" AS ")
				b.WriteString(casts[slot.name])
				b.WriteString(")")
			default:
				b.WriteString(a.dialect.EscapeIdentifier(m))
			}
			b.WriteString(" AS ")
			b.WriteString(a.dialect.EscapeIdentifier(slot.name))
		}
		b.WriteString(" FROM ")
		b.WriteString(underlyingAlias)
	}

	return b.String(), nil
}

// slotCast returns the type to cast the measures that fill a slot to, or "" to keep their types.
// Measures of one type keep it, so an exact integer stays exact.
// Numeric measures keep theirs too, and the union widens them to a common type: BIGINT for INTEGER and BIGINT, DOUBLE once a floating-point measure is in the slot.
// Any other mix is cast to VARCHAR, which keeps every value as text instead of failing the union.
func (a *pivotAST) slotCast(slot pivotSlot, types map[string]runtimev1.Type_Code) string {
	var codes []runtimev1.Type_Code
	for _, g := range a.measureGroups {
		m := slot.measure(g)
		if m == "" {
			continue
		}
		code, ok := types[m]
		if !ok {
			return "VARCHAR"
		}
		codes = append(codes, code)
	}

	same, numeric := true, true
	for _, code := range codes {
		same = same && code == codes[0]
		// Numbers: integers, decimals and floats
		switch code {
		case runtimev1.Type_CODE_INT8, runtimev1.Type_CODE_INT16, runtimev1.Type_CODE_INT32, runtimev1.Type_CODE_INT64, runtimev1.Type_CODE_INT128, runtimev1.Type_CODE_INT256,
			runtimev1.Type_CODE_UINT8, runtimev1.Type_CODE_UINT16, runtimev1.Type_CODE_UINT32, runtimev1.Type_CODE_UINT64, runtimev1.Type_CODE_UINT128, runtimev1.Type_CODE_UINT256,
			runtimev1.Type_CODE_FLOAT32, runtimev1.Type_CODE_FLOAT64, runtimev1.Type_CODE_DECIMAL:
		default:
			numeric = false
		}
	}
	if same || numeric {
		return ""
	}
	return "VARCHAR"
}

// SQL generates a query that outputs a pivoted table based on the pivot config and data in the underlying query.
// The underlyingAlias must be an alias for a table that holds the data produced by underlyingAST.SQL(),
// or by unpivotSQL when measures are on rows.
// With measures on rows, pivotedColumns holds the names of the pivoted columns, which the measure column's name avoids.
func (a *pivotAST) SQL(underlyingAST *metricsview.AST, underlyingAlias string, pivotedColumns []string) (string, error) {
	if !a.dialect.CanPivot() {
		return "", fmt.Errorf("pivot queries not supported for dialect %q", a.dialect.String())
	}

	// Without pivoted dimensions the unpivoted data is the result, so no PIVOT is needed.
	if a.measuresOnRows && len(a.on) == 0 {
		return a.flatSQL(underlyingAST, underlyingAlias)
	}

	b := &strings.Builder{}

	// If we need to alias display names for some fields (in practice, this will be non-pivoted dims during exports),
	// we emit a query like: SELECT d1 AS "L1", d2 AS "L2", * EXCLUDE (d1, d2) FROM (PIVOT ...)
	// With measures on rows the wrapper always runs: it places the measure column after the kept dimensions and drops the ordering column.
	wrap := a.measuresOnRows || (a.useDisplayNames && len(a.keep) > 0)
	if wrap {
		b.WriteString("SELECT ")
		keepNames, err := a.writeKeepColumns(b, underlyingAST)
		if err != nil {
			return "", err
		}
		excluded := make([]string, 0, len(a.keep)+2)
		if a.measuresOnRows {
			a.writeMeasureColumn(b, append(keepNames, pivotedColumns...))
			b.WriteString(", ")
			excluded = append(excluded, a.dialect.EscapeIdentifier(pivotMeasureKeyColumn), a.dialect.EscapeIdentifier(pivotMeasureOrderColumn))
		}
		for _, fn := range a.keep {
			excluded = append(excluded, a.dialect.EscapeIdentifier(fn))
		}

		b.WriteString("* EXCLUDE (")
		b.WriteString(strings.Join(excluded, ", "))
		b.WriteString(") FROM (")
	}

	if err := a.writePivot(b, underlyingAST, underlyingAlias); err != nil {
		return "", err
	}
	a.writeOrderByLimitOffset(b, "")

	if wrap {
		b.WriteString(")")
	}

	return b.String(), nil
}

// writePivot writes a PIVOT query like: PIVOT <underlyingAlias> ON <dimensions> USING <measures>.
func (a *pivotAST) writePivot(b *strings.Builder, underlyingAST *metricsview.AST, underlyingAlias string) error {
	b.WriteString("PIVOT ")
	b.WriteString(underlyingAlias)
	b.WriteString(" ON ")
	for i, fn := range a.on {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(a.dialect.EscapeIdentifier(fn))
	}

	if a.measuresOnRows {
		// The slots are pivoted. A single slot gets no alias, so the pivoted columns are named by the pivoted values alone;
		// several slots are told apart by their alias, which DuckDB appends to the value.
		slots := pivotSlots(a.measureGroups)
		b.WriteString(" USING ")
		for i, slot := range slots {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString("ANY_VALUE(")
			b.WriteString(a.dialect.EscapeIdentifier(slot.name))
			b.WriteString(")")
			if len(slots) > 1 {
				b.WriteString(" AS ")
				b.WriteString(a.dialect.EscapeAlias(a.slotAlias(slot)))
			}
		}
	} else if len(a.using) > 0 {
		b.WriteString(" USING ")
		for i, fn := range a.using {
			f, ok := findField(fn, underlyingAST.Root.MeasureFields)
			if !ok {
				return fmt.Errorf("pivot using measure %q not found in underlying query", fn)
			}

			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString("ANY_VALUE(")
			b.WriteString(a.dialect.EscapeIdentifier(fn))
			b.WriteString(")")
			b.WriteString(" AS ")
			if a.useDisplayNames && f.DisplayName != "" {
				b.WriteString(a.dialect.EscapeAlias(a.dialect.SanitizeDisplayName(f.DisplayName)))
			} else {
				b.WriteString(a.dialect.EscapeAlias(f.Name))
			}
		}
	}
	return nil
}

// flatSQL generates the query for measures on rows without pivoted dimensions, where the unpivoted data is already the result:
// the kept dimensions, the measure column and the slots as columns, one row per kept dimension values and measure group.
// The measure and slot columns take names the columns before them don't have.
func (a *pivotAST) flatSQL(underlyingAST *metricsview.AST, underlyingAlias string) (string, error) {
	b := &strings.Builder{}
	b.WriteString("SELECT ")
	names, err := a.writeKeepColumns(b, underlyingAST)
	if err != nil {
		return "", err
	}
	names = append(names, a.writeMeasureColumn(b, names))
	for _, slot := range pivotSlots(a.measureGroups) {
		name := uniqueName(a.slotAlias(slot), names)
		names = append(names, name)
		b.WriteString(", ")
		b.WriteString(a.dialect.EscapeIdentifier(slot.name))
		b.WriteString(" AS ")
		b.WriteString(a.dialect.EscapeAlias(name))
	}
	b.WriteString(" FROM ")
	b.WriteString(underlyingAlias)
	// Qualify the sort fields: in this query an unqualified name resolves to an output alias first,
	// so a dimension named "measure" would sort by the Measure column.
	a.writeOrderByLimitOffset(b, underlyingAlias)
	return b.String(), nil
}

// writeKeepColumns writes the kept dimensions, each followed by a comma, and returns their names in the output:
// the dimension names, or the display names when the pivot uses them.
func (a *pivotAST) writeKeepColumns(b *strings.Builder, underlyingAST *metricsview.AST) ([]string, error) {
	names := make([]string, 0, len(a.keep))
	for _, fn := range a.keep {
		f, ok := findField(fn, underlyingAST.Root.DimFields)
		if !ok {
			return nil, fmt.Errorf("pivot keep dimension %q not found in underlying query", fn)
		}
		name := f.Name
		b.WriteString(a.dialect.EscapeIdentifier(f.Name))
		if a.useDisplayNames && f.DisplayName != "" {
			name = a.dialect.SanitizeDisplayName(f.DisplayName)
			b.WriteString(" AS ")
			b.WriteString(a.dialect.EscapeAlias(name))
		}
		b.WriteString(", ")
		names = append(names, name)
	}
	return names, nil
}

// writeMeasureColumn writes the measure column of a pivot with measures on rows and returns its name:
// "measure", or "Measure" with display names, made unique among the taken names (see uniqueName).
func (a *pivotAST) writeMeasureColumn(b *strings.Builder, taken []string) string {
	name := "measure"
	if a.useDisplayNames {
		name = "Measure"
	}
	name = uniqueName(name, taken)
	b.WriteString(a.dialect.EscapeIdentifier(pivotMeasureKeyColumn))
	b.WriteString(" AS ")
	b.WriteString(a.dialect.EscapeAlias(name))
	return name
}

// writeOrderByLimitOffset writes the ORDER BY, LIMIT and OFFSET clauses of the pivot query.
// With measures on rows the query's sort is followed by every kept dimension and then the measure order,
// so the rows of one dimension combination stay together, one per measure in the query's measure order.
// Every combination has a row per measure group, so the limit and offset are scaled by the number of groups:
// they count dimension combinations, as they do without measures on rows.
// A non-empty qualifier prefixes the sort fields with that table name.
func (a *pivotAST) writeOrderByLimitOffset(b *strings.Builder, qualifier string) {
	orderBy := a.orderBy
	if a.measuresOnRows {
		orderBy = slices.Clone(orderBy)
		for _, fn := range a.keep {
			if !slices.ContainsFunc(orderBy, func(f metricsview.OrderFieldNode) bool { return f.Name == fn }) {
				orderBy = append(orderBy, metricsview.OrderFieldNode{Name: fn})
			}
		}
		orderBy = append(orderBy, metricsview.OrderFieldNode{Name: pivotMeasureOrderColumn})
	}
	if len(orderBy) > 0 {
		b.WriteString(" ORDER BY ")
		for i, f := range orderBy {
			if i > 0 {
				b.WriteString(", ")
			}
			if qualifier != "" {
				b.WriteString(qualifier)
				b.WriteString(".")
			}
			b.WriteString(a.dialect.OrderByAliasExpression(f.Name, f.Desc))
		}
	}

	rowsPerCombination := int64(1)
	if a.measuresOnRows {
		rowsPerCombination = int64(len(a.measureGroups))
	}

	if a.limit != nil {
		b.WriteString(" LIMIT ")
		b.WriteString(strconv.FormatInt(*a.limit*rowsPerCombination, 10))
	}

	if a.offset != nil {
		b.WriteString(" OFFSET ")
		b.WriteString(strconv.FormatInt(*a.offset*rowsPerCombination, 10))
	}
}

// conditionalFormats locates the columns of the measures in the output of SQL.
// The output has a column per kept dimension, followed by a group of columns per combination of pivoted values,
// each group holding a column per measure in the order of a.using.
// With measures on rows a measure is a row of the output instead of a set of columns, so no format applies.
func (a *pivotAST) conditionalFormats(cfs []*runtimev1.MetricsViewAggregationConditionalFormat) []driverutil.XLSXConditionalFormat {
	if a.measuresOnRows {
		return nil
	}

	var res []driverutil.XLSXConditionalFormat
	for _, cf := range cfs {
		i := slices.Index(a.using, cf.Measure)
		if i < 0 {
			continue
		}
		res = append(res, driverutil.XLSXConditionalFormat{
			Column: len(a.keep) + i,
			Stride: len(a.using),
			Format: cf.Format,
		})
	}
	return res
}

// numberFormats locates the columns of the measures in the output of SQL, like conditionalFormats,
// and formats them with the format that format returns for each measure, if any.
func (a *pivotAST) numberFormats(format func(measure string) (driverutil.MeasureFormat, bool)) []driverutil.XLSXNumberFormat {
	var res []driverutil.XLSXNumberFormat
	for i, measure := range a.using {
		if f, ok := format(measure); ok {
			res = append(res, driverutil.XLSXNumberFormat{
				Column: len(a.keep) + i,
				Stride: len(a.using),
				Format: f,
			})
		}
	}
	return res
}

// timeColumns locates the kept dimensions truncated to a time grain in the output of SQL, which come first, and sets how XLSX files show them.
// Pivoted dimensions become parts of column names, not columns.
func (a *pivotAST) timeColumns(qry *metricsview.Query) []driverutil.XLSXTimeColumn {
	var res []driverutil.XLSXTimeColumn
	for i, dimension := range a.keep {
		if c, ok := xlsxTimeColumn(qry, dimension, i); ok {
			res = append(res, c)
		}
	}
	return res
}

func randomString(prefix string, n int) (string, error) {
	b := make([]byte, n)
	_, err := rand.Read(b)
	if err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}

func findField(n string, fs []metricsview.FieldNode) (metricsview.FieldNode, bool) {
	for _, f := range fs {
		if f.Name == n {
			return f, true
		}
	}
	return metricsview.FieldNode{}, false
}

// uniqueName returns name, with a number appended while it matches one of the taken names.
// Names are compared case-insensitively, like DuckDB identifiers, so an output never has two columns of the same name.
func uniqueName(name string, taken []string) string {
	unique := name
	for i := 2; slices.ContainsFunc(taken, func(n string) bool { return strings.EqualFold(n, unique) }); i++ {
		unique = fmt.Sprintf("%s_%d", name, i)
	}
	return unique
}
