package metricssql

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pingcap/tidb/pkg/parser"
	"github.com/pingcap/tidb/pkg/parser/ast"
	"github.com/pingcap/tidb/pkg/parser/format"
	"github.com/pingcap/tidb/pkg/parser/mysql"
	"github.com/pingcap/tidb/pkg/parser/opcode"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/metricsview"

	// need to import parser driver as well
	_ "github.com/pingcap/tidb/pkg/parser/test_driver"
)

// Compiler is responsible for parsing metrics SQL queries into metricsview.Query objects.
//
// Internally, it creates and re-uses a TiDB parser object.
// It's not lightweight, so re-use the Compiler when possible.
// However, note that it is not concurrency safe.
type Compiler struct {
	p    *parser.Parser
	opts *CompilerOptions
}

// CompilerOptions provide options for the Compiler.
type CompilerOptions struct {
	// GetMetricsView is a callback to lookup a referenced metrics view.
	// It is required for parsing full queries, but optional when parsing only filters.
	GetMetricsView func(ctx context.Context, name string) (*runtimev1.Resource, error)
	// GetTimestamps is a callback to resolve timestamps for a given time dimension.
	// It is optional, but if not provided, queries that use rilltime expressions will error.
	// TODO: Ideally we should replace this with support for rilltime expressions in *metricsview.Expression itself, so evaluation can be delayed until query execution.
	GetTimestamps func(ctx context.Context, mv *runtimev1.Resource, timeDim string) (metricsview.TimestampsResult, error)
}

// New creates a new Compiler.
func New(opts *CompilerOptions) *Compiler {
	p := parser.New()
	// Weirdly setting just ModeANSI which is a combination having ModeANSIQuotes doesn't ensure double quotes are used to identify SQL identifiers
	p.SetSQLMode(mysql.ModeANSI | mysql.ModeANSIQuotes)

	return &Compiler{
		p:    p,
		opts: opts,
	}
}

// Parse parses a metrics SQL query into a metricview.Query.
// It uses the tidb parser (which is a MySQL compliant parser) and transforms over the generated AST to generate query.
// We use MySQL's ANSI SQL Mode to conform more closely to standard SQL.
//
// Whenever adding transform method over new node type also look at its `Restore` method to get an idea how it can be parsed into a SQL query.
func (c *Compiler) Parse(ctx context.Context, sql string) (*metricsview.Query, error) {
	stmt, err := parseSelectStmt(c.p, sql)
	if err != nil {
		return nil, err
	}

	// check the statement doesn't use SELECT features that metrics SQL doesn't support
	if err := validateSelectStmt(stmt); err != nil {
		return nil, err
	}

	q := &query{
		q:    &metricsview.Query{},
		opts: c.opts,
	}

	// parse from clause
	if err := q.parseFrom(ctx, stmt.From); err != nil {
		return nil, err
	}

	// parse select fields
	if err := q.parseSelect(stmt.Fields); err != nil {
		return nil, err
	}

	// check the GROUP BY clause matches the selected dimensions if provided
	if stmt.GroupBy != nil {
		if err := q.validateGroupBy(stmt.GroupBy); err != nil {
			return nil, err
		}
	}

	// parse where clause
	if stmt.Where != nil {
		expr, err := parseFilter(ctx, stmt.Where, nil, q)
		if err != nil {
			return nil, err
		}
		q.q.Where = expr
	}

	// parse limit clause
	if stmt.Limit != nil {
		if err := q.parseLimit(stmt.Limit); err != nil {
			return nil, err
		}
	}

	// parse order by
	if stmt.OrderBy != nil {
		if err := q.parseOrderBy(stmt.OrderBy); err != nil {
			return nil, err
		}
	}

	// parse having
	if stmt.Having != nil {
		if err := q.parseHaving(ctx, stmt.Having); err != nil {
			return nil, err
		}
	}
	return q.q, nil
}

// MetricsViewName returns the name of the metrics view that a metrics SQL query selects from, as written in its FROM clause.
// Unlike Compiler.Parse, it doesn't look up the metrics view or check the rest of the query,
// so it works before the metrics view exists, e.g. while parsing project files.
func MetricsViewName(sql string) (string, error) {
	p := parser.New()
	p.SetSQLMode(mysql.ModeANSI | mysql.ModeANSIQuotes)
	stmt, err := parseSelectStmt(p, sql)
	if err != nil {
		return "", err
	}
	return fromMetricsViewName(stmt.From)
}

// parseSelectStmt parses a SQL string that must hold exactly one SELECT statement.
func parseSelectStmt(p *parser.Parser, sql string) (*ast.SelectStmt, error) {
	stmtNodes, _, err := p.ParseSQL(sql)
	if err != nil {
		return nil, err
	}

	if len(stmtNodes) != 1 {
		return nil, errors.New("metrics sql: expected exactly one SQL statement")
	}

	stmt, ok := stmtNodes[0].(*ast.SelectStmt)
	if !ok {
		return nil, errors.New("metrics sql: expected a SELECT statement")
	}
	return stmt, nil
}

// validateSelectStmt checks that the SELECT statement doesn't use SQL features that metrics SQL doesn't support.
// It contains the checks that apply to both top-level queries and subqueries;
// clauses that are only supported in one of the two contexts (such as ORDER BY, LIMIT and GROUP BY) are validated by the callers.
// Note that DISTINCT is deliberately allowed as a no-op:
// metrics SQL queries always group by the selected dimensions, so the results are already distinct.
func validateSelectStmt(sel *ast.SelectStmt) error {
	switch {
	case sel.Kind != ast.SelectStmtKindSelect:
		return fmt.Errorf("metrics sql: SELECT of kind %s is not supported", sel.Kind.String())
	case len(sel.WindowSpecs) > 0:
		return errors.New("metrics sql: window specifications are not supported")
	case sel.LockInfo != nil:
		return errors.New("metrics sql: lock info is not supported")
	case len(sel.TableHints) > 0:
		return errors.New("metrics sql: table hints are not supported")
	case sel.IsInBraces:
		return errors.New("metrics sql: SELECT in braces is not supported")
	case sel.WithBeforeBraces:
		return errors.New("metrics sql: WITH before braces is not supported")
	case sel.QueryBlockOffset != 0:
		return errors.New("metrics sql: query block offset is not supported")
	case sel.SelectIntoOpt != nil:
		return errors.New("metrics sql: SELECT INTO is not supported")
	case sel.AfterSetOperator != nil:
		return errors.New("metrics sql: set operations are not supported")
	case len(sel.Lists) > 0:
		return errors.New("metrics sql: row expressions are not supported")
	case sel.With != nil:
		return errors.New("metrics sql: WITH clause is not supported")
	case sel.AsViewSchema:
		return errors.New("metrics sql: view schema is not supported")
	}
	return nil
}

type query struct {
	q    *metricsview.Query
	opts *CompilerOptions

	// fields available after parsing FROM clause
	metricsView     *runtimev1.Resource
	metricsViewSpec *runtimev1.MetricsViewSpec
	dims            map[string]any
	measures        map[string]any

	// selectFields tracks the select list in order; used to resolve positional references in the GROUP BY clause
	selectFields []selectField
}

// selectField describes one output column of the query's select list.
type selectField struct {
	name  string
	isDim bool
}

func (q *query) parseFrom(ctx context.Context, node *ast.TableRefsClause) error {
	name, err := fromMetricsViewName(node)
	if err != nil {
		return err
	}

	if q.opts == nil || q.opts.GetMetricsView == nil {
		return fmt.Errorf("metrics sql: must provide the GetMetricsView option to the compiler")
	}
	mv, err := q.opts.GetMetricsView(ctx, name)
	if err != nil {
		if errors.Is(err, drivers.ErrNotFound) {
			return fmt.Errorf("metrics sql: metrics view `%s` not found", name)
		}
		return err
	}
	q.metricsView = mv
	q.q.MetricsView = mv.Meta.Name.Name

	spec := mv.GetMetricsView().State.ValidSpec
	if spec == nil {
		return fmt.Errorf("metrics view %q is not valid", mv.Meta.Name.Name)
	}
	q.metricsViewSpec = spec

	q.measures = make(map[string]any, len(spec.Measures))
	for _, measure := range spec.Measures {
		q.measures[measure.Name] = nil
	}

	q.dims = make(map[string]any, len(spec.Dimensions))
	for _, dim := range spec.Dimensions {
		q.dims[dim.Name] = nil
	}
	return nil
}

// fromMetricsViewName returns the name of the metrics view in a FROM clause, which must name exactly one metrics view.
func fromMetricsViewName(node *ast.TableRefsClause) (string, error) {
	if node == nil || node.TableRefs == nil || node.TableRefs.Left == nil {
		return "", fmt.Errorf("metrics sql: need `FROM metrics_view` clause")
	}
	n := node.TableRefs
	if n.Right != nil {
		return "", fmt.Errorf("metrics sql: join is not supported")
	}

	tblSrc, ok := n.Left.(*ast.TableSource)
	if !ok {
		// if left is not a table source, then it must be a join
		return "", fmt.Errorf("metrics sql: join is not supported")
	}

	tblName, ok := tblSrc.Source.(*ast.TableName)
	if !ok {
		return "", fmt.Errorf("metrics sql: only FROM `metrics_view` is supported")
	}
	return tblName.Name.String(), nil
}

func (q *query) parseSelect(node *ast.FieldList) error {
	for _, field := range node.Fields {
		switch v := field.Expr.(type) {
		case *ast.ColumnNameExpr:
			col, typ, err := q.parseColumnNameExpr(v)
			if err != nil {
				return err
			}
			// The result columns must keep the metrics view's dimension/measure names, so an alias that renames the column cannot be honored.
			if alias := field.AsName.String(); alias != "" && alias != col {
				return fmt.Errorf("metrics sql: aliasing a dimension or measure is not supported (found `%s AS %s`)", col, alias)
			}
			if typ == "DIMENSION" {
				q.q.Dimensions = append(q.q.Dimensions, metricsview.Dimension{Name: col})
			} else {
				q.q.Measures = append(q.q.Measures, metricsview.Measure{Name: col})
			}
			q.selectFields = append(q.selectFields, selectField{name: col, isDim: typ == "DIMENSION"})
		case *ast.FuncCallExpr:
			alias := field.AsName.String()
			res, err := q.parseFuncCallExpr(v)
			if err != nil {
				return err
			}
			if alias == "" {
				alias = restore(v)
			}
			q.q.Dimensions = append(q.q.Dimensions, metricsview.Dimension{
				Name:    alias,
				Compute: res,
			})
			q.selectFields = append(q.selectFields, selectField{name: alias, isDim: true})
		default:
			return fmt.Errorf("metrics sql: unsupported expression in select field")
		}
	}
	return nil
}

// validateGroupBy checks that an explicit GROUP BY clause matches the selected dimensions.
// Metrics SQL implicitly groups results by all selected dimensions,
// so an explicit GROUP BY is redundant but allowed when it matches the selected dimensions;
// a mismatch is rejected because the results would silently differ from what the SQL asks for.
func (q *query) validateGroupBy(node *ast.GroupByClause) error {
	if node.Rollup {
		return errors.New("metrics sql: ROLLUP in GROUP BY is not supported")
	}

	seen := make(map[string]bool, len(node.Items))
	for _, item := range node.Items {
		var name string
		switch expr := item.Expr.(type) {
		case *ast.ColumnNameExpr:
			col, err := parseColumnNameExpr(expr)
			if err != nil {
				return err
			}
			name = col
		case *ast.PositionExpr:
			// positional reference like GROUP BY 1
			if expr.N < 1 || expr.N > len(q.selectFields) {
				return fmt.Errorf("metrics sql: GROUP BY position %d is not in the select list", expr.N)
			}
			name = q.selectFields[expr.N-1].name
		default:
			return fmt.Errorf("metrics sql: unsupported expression %q in GROUP BY", restore(item.Expr))
		}

		found := false
		for _, f := range q.selectFields {
			if f.isDim && f.name == name {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("metrics sql: GROUP BY column %q must be a selected dimension", name)
		}
		seen[name] = true
	}

	for _, f := range q.selectFields {
		if f.isDim && !seen[f.name] {
			return fmt.Errorf("metrics sql: GROUP BY must include all selected dimensions (missing %q)", f.name)
		}
	}
	return nil
}

func (q *query) parseLimit(node *ast.Limit) error {
	limitVal, err := parseValueExpr(node.Count)
	if err != nil {
		return err
	}
	limit, ok := limitVal.(int)
	if !ok {
		return fmt.Errorf("metrics sql: expected int for limit, got %T", limitVal)
	}
	limit64 := int64(limit)
	q.q.Limit = &limit64

	if node.Offset != nil {
		offsetVal, err := parseValueExpr(node.Offset)
		if err != nil {
			return err
		}
		offset, ok := offsetVal.(int)
		if !ok {
			return fmt.Errorf("metrics sql: expected int for offset, got %T", offsetVal)
		}
		offset64 := int64(offset)
		q.q.Offset = &offset64
	}
	return nil
}

func (q *query) parseOrderBy(node *ast.OrderByClause) error {
	for _, item := range node.Items {
		col, err := parseColumnNameExpr(item.Expr)
		if err != nil {
			return err
		}
		q.q.Sort = append(q.q.Sort, metricsview.Sort{
			Name: col,
			Desc: item.Desc,
		})
	}
	return nil
}

func (q *query) parseHaving(ctx context.Context, node *ast.HavingClause) error {
	expr, err := parseFilter(ctx, node.Expr, nil, q)
	if err != nil {
		return err
	}
	q.q.Having = expr
	return nil
}

func (q *query) parseColumnNameExpr(in ast.Node) (string, string, error) {
	node, ok := in.(*ast.ColumnNameExpr)
	if !ok {
		return "", "", fmt.Errorf("metrics sql: expected column name expression")
	}
	if node.Name == nil {
		return "", "", fmt.Errorf("metrics sql: can only have dimension/measure name(s) in select list")
	}
	if node.Name.Schema.String() != "" || node.Name.Table.String() != "" {
		return "", "", fmt.Errorf("metrics sql: no alias or table reference is supported in column name. Found in `%s`", node.Name.String())
	}

	col := node.Name.Name.O
	if _, ok := q.dims[col]; ok {
		return col, "DIMENSION", nil
	} else if _, ok := q.measures[col]; ok {
		return col, "MEASURE", nil
	} else if q.metricsViewSpec.TimeDimension == col {
		return col, "DIMENSION", nil
	}
	return "", "", fmt.Errorf("metrics sql: selected column `%s` not found in dimensions/measures in metrics view", col)
}

func (q *query) parseFuncCallExpr(node *ast.FuncCallExpr) (*metricsview.DimensionCompute, error) {
	fncName := node.FnName
	if fncName.L != "date_trunc" {
		return nil, fmt.Errorf("metrics sql: function `%s` not supported in select field", fncName.L)
	}

	// example date_trunc(MONTH, COL)
	if len(node.Args) != 2 {
		return nil, fmt.Errorf("metrics sql: expected 2 arguments in date_trunc function")
	}
	grainVal, err := parseValueExpr(node.Args[0]) // handling of MONTH
	if err != nil {
		return nil, err
	}
	grain, ok := grainVal.(string)
	if !ok {
		return nil, fmt.Errorf("metrics sql: expected string for grain, got %T", grainVal)
	}

	col, typ, err := q.parseColumnNameExpr(node.Args[1]) // handling of col
	if err != nil {
		return nil, err
	}
	if typ != "DIMENSION" {
		return nil, fmt.Errorf("metrics sql: expected dimension in date_trunc function")
	}

	return &metricsview.DimensionCompute{
		TimeFloor: &metricsview.DimensionComputeTimeFloor{
			Dimension: col,
			Grain:     metricsview.TimeGrain(strings.ToLower(grain)),
		},
	}, nil
}

func restore(node ast.Node) string {
	var sb strings.Builder
	rctx := format.NewRestoreCtx(format.RestoreStringSingleQuotes|format.RestoreKeyWordUppercase|format.RestoreNameDoubleQuotes|format.RestoreStringWithoutCharset, &sb)
	_ = node.Restore(rctx)
	return sb.String()
}

func add(t time.Time, unit string, amount int) (time.Time, error) {
	switch strings.ToLower(unit) {
	case "second":
		return t.Add(time.Duration(amount) * time.Second), nil
	case "minute":
		return t.Add(time.Duration(amount) * time.Minute), nil
	case "hour":
		return t.Add(time.Duration(amount) * time.Hour), nil
	case "day":
		return t.AddDate(0, 0, amount), nil
	case "week":
		return t.AddDate(0, 0, 7*amount), nil
	case "month":
		return t.AddDate(0, amount, 0), nil
	case "year":
		return t.AddDate(amount, 0, 0), nil
	default:
		return time.Time{}, fmt.Errorf("invalid time unit %q", unit)
	}
}

func sub(t time.Time, unit string, amount int) (time.Time, error) {
	switch strings.ToLower(unit) {
	case "second":
		return t.Add(-time.Duration(amount) * time.Second), nil
	case "minute":
		return t.Add(-time.Duration(amount) * time.Minute), nil
	case "hour":
		return t.Add(-time.Duration(amount) * time.Hour), nil
	case "day":
		return t.AddDate(0, 0, -amount), nil
	case "week":
		return t.AddDate(0, 0, -7*amount), nil
	case "month":
		return t.AddDate(0, -amount, 0), nil
	case "year":
		return t.AddDate(-amount, 0, 0), nil
	default:
		return time.Time{}, fmt.Errorf("invalid time unit %q", unit)
	}
}

func operator(op opcode.Op) metricsview.Operator {
	switch op {
	case opcode.LT:
		return metricsview.OperatorLt
	case opcode.LE:
		return metricsview.OperatorLte
	case opcode.GT:
		return metricsview.OperatorGt
	case opcode.GE:
		return metricsview.OperatorGte
	case opcode.EQ:
		return metricsview.OperatorEq
	case opcode.NE:
		return metricsview.OperatorNeq
	case opcode.In:
		return metricsview.OperatorIn
	case opcode.Like:
		return metricsview.OperatorIlike
	case opcode.Or:
		return metricsview.OperatorOr
	case opcode.And:
		return metricsview.OperatorAnd
	default:
		// let the underlying ast parser through errors
		return metricsview.Operator(op.String())
	}
}
