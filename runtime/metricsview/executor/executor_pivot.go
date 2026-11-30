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

// rewriteQueryForPivot rewrites a query for pivoting if qry.PivotOn is not empty.
// It rewrites queries with PivotOn fields to a simpler underlying query,
// and returns a pivotAST that represents a PIVOT query against the results of the underlying query.
func (e *Executor) rewriteQueryForPivot(qry *metricsview.Query) (*pivotAST, bool, error) {
	// Skip if we're not pivoting
	if len(qry.PivotOn) == 0 {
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
	for _, m := range qry.Measures {
		ast.using = append(ast.using, m.Name)
	}
	for _, f := range qry.Sort {
		ast.orderBy = append(ast.orderBy, metricsview.OrderFieldNode(f))
	}

	// Remove parameters from the underlying query that are now handled in the pivot AST
	qry.PivotOn = nil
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
		underlyingSQL = fmt.Sprintf("SELECT * FROM '%s'", path)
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
		defer func() {
			err = olap.Exec(ensuredCtx, &drivers.Statement{
				Query:           fmt.Sprintf("DROP TABLE %s", alias),
				QueryAttributes: e.queryAttributes,
			})
			if err != nil {
				l, err2 := e.rt.InstanceLogger(ctx, e.instanceID)
				if err2 == nil {
					l.Error("duckdb: failed to cleanup temporary table for pivot export", zap.Error(err))
				}
			}
		}()

		// Guard against pivots that would generate too many columns.
		// A pivot produces one column per distinct combination of the pivoted dimension values, times the number of measures.
		// Pivots are executed in DuckDB, an overly wide pivot fails with an opaque error; we detect it up front to return a clear, actionable message instead.
		if err := e.checkPivotColumns(wrappedCtx, olap, alias, pivot); err != nil {
			return err
		}

		// Build the PIVOT query
		pivotSQL, err := pivot.SQL(ast, alias)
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

// pivotAST represents config for generating a PIVOT query.
type pivotAST struct {
	keep    []string
	on      []string
	using   []string
	orderBy []metricsview.OrderFieldNode
	limit   *int64
	offset  *int64

	useDisplayNames bool
	dialect         drivers.Dialect
}

// SQL generates a query that outputs a pivoted table based on the pivot config and data in the underlying query.
// The underlyingAlias must be an alias for a table that holds the data produced by underlyingAST.SQL().
func (a *pivotAST) SQL(underlyingAST *metricsview.AST, underlyingAlias string) (string, error) {
	if !a.dialect.CanPivot() {
		return "", fmt.Errorf("pivot queries not supported for dialect %q", a.dialect.String())
	}

	b := &strings.Builder{}

	// If we need to alias display names for some fields (in practice, this will be non-pivoted dims during exports),
	// we emit a query like: SELECT d1 AS "L1", d2 AS "L2", * EXCLUDE (d1, d2) FROM (PIVOT ...)
	wrapWithDisplayNames := a.useDisplayNames && len(a.keep) > 0
	if wrapWithDisplayNames {
		b.WriteString("SELECT ")
		for _, fn := range a.keep {
			f, ok := findField(fn, underlyingAST.Root.DimFields)
			if !ok {
				return "", fmt.Errorf("pivot keep dimension %q not found in underlying query", fn)
			}

			b.WriteString(a.dialect.EscapeIdentifier(f.Name))
			if f.DisplayName != "" {
				b.WriteString(" AS ")
				b.WriteString(a.dialect.EscapeAlias(a.dialect.SanitizeDisplayName(f.DisplayName)))
			}
			b.WriteString(", ")
		}

		b.WriteString("* EXCLUDE (")
		for i, fn := range a.keep {
			f, ok := findField(fn, underlyingAST.Root.DimFields)
			if !ok {
				return "", fmt.Errorf("pivot keep dimension %q not found in underlying query", fn)
			}

			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(a.dialect.EscapeIdentifier(f.Name))
		}

		b.WriteString(") FROM (")
	}

	// Build a PIVOT query like: PIVOT (<underlyingSQL>) ON <dimensions> USING <measures> ORDER BY <sort> LIMIT <limit> OFFSET <offset>
	b.WriteString("PIVOT ")
	b.WriteString(underlyingAlias)
	b.WriteString(" ON ")
	for i, fn := range a.on {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(a.dialect.EscapeIdentifier(fn))
	}

	if len(a.using) > 0 {
		b.WriteString(" USING ")
		for i, fn := range a.using {
			f, ok := findField(fn, underlyingAST.Root.MeasureFields)
			if !ok {
				return "", fmt.Errorf("pivot using measure %q not found in underlying query", fn)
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

	if len(a.orderBy) > 0 {
		b.WriteString(" ORDER BY ")
		for i, f := range a.orderBy {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(a.dialect.OrderByAliasExpression(f.Name, f.Desc))
		}
	}

	if a.limit != nil {
		b.WriteString(" LIMIT ")
		b.WriteString(strconv.FormatInt(*a.limit, 10))
	}

	if a.offset != nil {
		b.WriteString(" OFFSET ")
		b.WriteString(strconv.FormatInt(*a.offset, 10))
	}

	if wrapWithDisplayNames {
		b.WriteString(")")
	}

	return b.String(), nil
}

// conditionalFormats locates the columns of the measures in the output of SQL.
// The output has a column per kept dimension, followed by a group of columns per combination of pivoted values,
// each group holding a column per measure in the order of a.using.
func (a *pivotAST) conditionalFormats(cfs []*runtimev1.MetricsViewAggregationConditionalFormat) []driverutil.XLSXConditionalFormat {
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
