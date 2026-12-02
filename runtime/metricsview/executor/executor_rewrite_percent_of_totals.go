package executor

import (
	"context"
	"errors"
	"fmt"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/metricsview"
)

// rewritePercentOfTotals runs a totals query for the base measures of the query's percent-of-total measures and stores the totals on them.
// The totals query copies the exact measures resolved for the query (see rewriteQueryExactMeasures), so every total has the same precision as the values it divides.
func (e *Executor) rewritePercentOfTotals(ctx context.Context, qry *metricsview.Query) error {
	var measures []metricsview.Measure
	var measureIndices []int
	for i, measure := range qry.Measures {
		if measure.Compute != nil && measure.Compute.PercentOfTotal != nil {
			// The referenced measure is usually a metrics view measure, but it may also be an expression measure defined in the same query,
			// in which case the totals query must carry its expression compute.
			totalOf := metricsview.Measure{Name: measure.Compute.PercentOfTotal.Measure}
			if qm, ok := queryExpressionMeasure(qry, totalOf.Name); ok {
				totalOf = qm
			}
			measures = append(measures, totalOf)
			measureIndices = append(measureIndices, i)
		}
	}

	if len(measures) == 0 {
		return nil
	}

	totalsQry := &metricsview.Query{
		MetricsView:         qry.MetricsView,
		Dimensions:          nil,
		Measures:            measures,
		PivotOn:             nil,
		PivotMeasuresOnRows: false,
		PivotMeasuresLast:   false,
		Spine:               nil,
		Sort:                nil,
		TimeRange:           qry.TimeRange,
		ComparisonTimeRange: nil,
		Where:               qry.Where,
		Having:              nil, // 'having' should only apply after totals are calculated
		Limit:               nil,
		Offset:              nil,
		TimeZone:            qry.TimeZone,
		UseDisplayNames:     false,
		Rows:                false,
		QueryLimits:         qry.QueryLimits,
		ExactMeasures:       qry.ExactMeasures,
		UnusedFields:        nil,
	} //exhaustruct:enforce

	// Build an AST for the totals query.
	ast, err := metricsview.NewAST(e.metricsView, e.security, totalsQry, e.olap.Dialect())
	if err != nil {
		return fmt.Errorf("percent of totals: failed to build the totals query AST: %w", err)
	}

	// Apply a limited subset of rewrites to the inner query.
	e.rewriteApproxComparisons(ast, false)
	_, err = e.rewriteQueryDruidExactify(ctx, totalsQry)
	if err != nil {
		return err
	}

	// Generate the SQL for and execute the totals query.
	sql, args, err := ast.SQL()
	if err != nil {
		return err
	}
	res, err := e.olap.Query(ctx, &drivers.Statement{
		Query:            sql,
		Args:             args,
		Priority:         e.priority,
		ExecutionTimeout: defaultInteractiveTimeout,
		QueryAttributes:  e.queryAttributes,
	})
	if err != nil {
		return err
	}
	defer res.Close()

	if !res.Next() {
		return errors.New("query returned no results")
	}

	vals := make([]any, len(measures))
	for i := range vals {
		vals[i] = new(float64)
	}
	err = res.Scan(vals...)
	if err != nil {
		return err
	}

	for i, measure := range measures {
		v, ok := vals[i].(*float64)
		if !ok {
			return fmt.Errorf("%q is not a valid number", measure.Name)
		}

		qry.Measures[measureIndices[i]].Compute.PercentOfTotal.Total = v
	}

	return nil
}
