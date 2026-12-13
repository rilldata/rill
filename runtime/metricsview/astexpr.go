package metricsview

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
)

// SQLForExpression generates a SQL expression for a query expression.
// pseudoHaving is true if the expression is allowed to reference measure expressions.
// visible is true if the expression is only allowed to reference dimensions and measures that are exposed by the security policy.
func (ast *AST) SQLForExpression(e *Expression, n *SelectNode, pseudoHaving, visible bool) (string, []any, error) {
	if ast.budget == nil {
		ast.budget = &exprBudget{}
	}
	b := &sqlExprBuilder{
		ast:          ast,
		node:         n,
		pseudoHaving: pseudoHaving,
		visible:      visible,
		out:          &strings.Builder{},
		budget:       ast.budget,
	}

	err := b.writeExpression(e)
	if err != nil {
		return "", nil, err
	}
	if b.budget.exceeded() {
		return "", nil, errExpressionTooLarge
	}

	return b.out.String(), b.args, nil
}

// Limits on the SQL that the expressions of a query write, together with those of its subqueries,
// counting the bytes of string arguments with the SQL.
// They are a backstop for large but linear filters, such as long IN lists.
// The SQL can't grow exponentially with nesting: operands that the builder writes more than once are kept simple (see isSimpleOperand),
// and subqueries, whose where clause a comparison measure renders twice, can only be nested maxSubqueryDepth deep.
const (
	maxExpressionSQLBytes = 16 << 20
	maxExpressionArgs     = 1 << 20
	maxSubqueryDepth      = 3
)

var errExpressionTooLarge = errors.New("the filter expression is too large")

// exprBudget counts what the expression builders of a query and its subqueries have written (see maxExpressionSQLBytes).
type exprBudget struct {
	bytes int
	args  int
}

func (b *exprBudget) exceeded() bool {
	return b.bytes > maxExpressionSQLBytes || b.args > maxExpressionArgs
}

type sqlExprBuilder struct {
	ast          *AST
	node         *SelectNode
	pseudoHaving bool
	visible      bool
	out          *strings.Builder
	args         []any
	budget       *exprBudget
}

// writeExpression writes the SQL expression for the given expression.
// The output is guaranteed to be wrapped in parentheses.
func (b *sqlExprBuilder) writeExpression(e *Expression) error {
	if e == nil {
		return nil
	}
	// Every write counts against the budget, and every sub-expression passes through here,
	// so the work done between checks is a single write.
	if b.budget.exceeded() {
		return errExpressionTooLarge
	}
	if e.Name != "" {
		return b.writeName(e.Name)
	}
	if e.Value != nil {
		return b.writeValue(e.Value)
	}
	if e.Subquery != nil {
		return b.writeSubquery(e.Subquery)
	}
	if e.Condition != nil {
		return b.writeCondition(e.Condition)
	}
	return errors.New("invalid expression (must contain one of name, val, cond, subquery)")
}

func (b *sqlExprBuilder) writeName(name string) error {
	expr, unnest, _, err := b.sqlForName(name)
	if err != nil {
		return err
	}

	if unnest {
		// We currently only handle unnest for the left expression in binary conditions (see writeBinaryCondition).
		return fmt.Errorf("cannot apply expression to dimension %q because it requires unnesting, which is not supported for expressions of this structure", name)
	}

	b.writeParenthesizedString(expr)
	return nil
}

func (b *sqlExprBuilder) writeValue(val any) error {
	b.writeString("?")
	return b.addArgs(val)
}

// addArgs appends to the builder's args and counts them, and the size of string and binary values, against the budget.
// It rejects maps, which a filter value from the API can be (a JSON object):
// drivers that bind args on the client, such as ClickHouse's, render a map's keys into the SQL without escaping them.
func (b *sqlExprBuilder) addArgs(vals ...any) error {
	for _, v := range vals {
		if hasMap(reflect.ValueOf(v)) {
			return fmt.Errorf("invalid value of type %T: a value must be a scalar or a list of scalars", v)
		}
	}
	b.budget.args += len(vals)
	b.budget.bytes += argBytes(vals)
	b.args = append(b.args, vals...)
	return nil
}

func (b *sqlExprBuilder) writeSubquery(sub *Subquery) error {
	// We construct a Query that combines the parent Query's contextual info with that of the Subquery.
	outer := b.ast.Query
	inner := &Query{
		MetricsView:         outer.MetricsView,
		Dimensions:          []Dimension{sub.Dimension},
		Measures:            sub.Measures,
		PivotOn:             nil,
		PivotMeasuresOnRows: false,
		Spine:               nil,
		Sort:                nil,
		TimeRange:           outer.TimeRange,
		ComparisonTimeRange: outer.ComparisonTimeRange,
		Where:               sub.Where,
		Having:              sub.Having,
		Limit:               nil,
		Offset:              nil,
		TimeZone:            outer.TimeZone,
		UseDisplayNames:     false,
		Rows:                false,
		QueryLimits:         outer.QueryLimits,
		ExactMeasures:       b.ast.exactMeasures,
		UnusedFields:        nil,
	} //exhaustruct:enforce

	// A subquery that selects a comparison measure renders its where clause twice (in its base and comparison selects),
	// so each level of nesting can double the SQL.
	if b.ast.subqueryDepth >= maxSubqueryDepth {
		return fmt.Errorf("invalid expression: subqueries nested more than %d levels deep are not supported", maxSubqueryDepth)
	}

	// Generate SQL for the subquery.
	// The subquery copies the exact measures resolved for the outer query, which already account for the subquery's own flags (see ExactMeasureSet), so both compute a shared measure with the same precision.
	// It shares this query's budget, so its expressions count against the same limits.
	innerSecurity := b.ast.Security
	if !b.visible {
		innerSecurity = skipMetricsViewSecurity{}
	}
	before := *b.budget
	innerAST, err := newAST(b.ast.MetricsView, innerSecurity, inner, b.ast.Dialect, b.ast)
	if err != nil {
		return fmt.Errorf("failed to create AST for subquery: %w", err)
	}
	sql, args, err := innerAST.SQL()
	if err != nil {
		return fmt.Errorf("failed to generate SQL for subquery: %w", err)
	}
	// The subquery's expressions counted against the budget while it was built, which stops a large one early.
	// Its SQL can repeat them (in base and comparison selects), so what counts is the SQL written below, checked before writing it.
	*b.budget = before
	if b.budget.bytes+len(sql)+argBytes(args) > maxExpressionSQLBytes || b.budget.args+len(args) > maxExpressionArgs {
		return errExpressionTooLarge
	}

	// Output: (SELECT <dimension> FROM (<subquery>))
	b.writeString("(SELECT ")
	b.writeString(b.ast.Dialect.EscapeAlias(sub.Dimension.Name))
	b.writeString(" FROM (")
	b.writeString(sql)
	b.writeString("))")
	return b.addArgs(args...)
}

func (b *sqlExprBuilder) writeCondition(cond *Condition) error {
	switch cond.Operator {
	case OperatorOr:
		return b.writeJoinedExpressions(cond.Expressions, " OR ")
	case OperatorAnd:
		return b.writeJoinedExpressions(cond.Expressions, " AND ")
	case OperatorCast:
		return b.writeCast(cond)
	default:
		if !cond.Operator.Valid() {
			return fmt.Errorf("invalid expression operator %q", cond.Operator)
		}
		return b.writeBinaryCondition(cond.Expressions, cond.Operator)
	}
}

func (b *sqlExprBuilder) writeCast(cond *Condition) error {
	b.writeString("CAST(")
	err := b.writeExpression(cond.Expressions[0])
	if err != nil {
		return err
	}
	b.writeString(" AS ")
	switch v := cond.Expressions[1].Value.(type) {
	case runtimev1.Type:
		typeStr, err := b.ast.Dialect.CastToDataType(v.Code)
		if err != nil {
			return fmt.Errorf("unsupported cast type code: %v", cond.Expressions[1].Value)
		}
		b.writeString(typeStr)
	case map[string]any:
		// runtimev1.Type will be serialized as map[string]any
		codeVal, ok := v["code"]
		if !ok {
			return fmt.Errorf("unsupported cast type code: %v", cond.Expressions[1].Value)
		}
		codeFloat, ok := codeVal.(float64)
		if !ok {
			return fmt.Errorf("unsupported cast type code: %v", cond.Expressions[1].Value)
		}
		code := runtimev1.Type_Code(int32(codeFloat))
		typeStr, err := b.ast.Dialect.CastToDataType(code)
		if err != nil {
			return fmt.Errorf("unsupported cast type code: %v", cond.Expressions[1].Value)
		}
		b.writeString(typeStr)
	default:
		return fmt.Errorf("unsupported cast type: %T", cond.Expressions[1].Value)
	}
	b.writeByte(')')
	return nil
}

func (b *sqlExprBuilder) writeJoinedExpressions(exprs []*Expression, joiner string) error {
	if len(exprs) == 0 {
		return nil
	}

	b.writeByte('(')

	for i, e := range exprs {
		if i > 0 {
			b.writeString(joiner)
		}
		if e != nil && e.Value != nil && reflect.TypeOf(e.Value).Kind() == reflect.Slice {
			return fmt.Errorf("invalid operand for %q: expected a condition, got a list value", strings.ToLower(strings.TrimSpace(joiner)))
		}
		err := b.writeExpression(e)
		if err != nil {
			return err
		}
	}

	b.writeByte(')')

	return nil
}

func (b *sqlExprBuilder) writeBinaryCondition(exprs []*Expression, op Operator) error {
	// Backwards compatibility: For IN and NIN, the right hand side may be a flattened list of values, not a single list.
	if op == OperatorIn || op == OperatorNin {
		if len(exprs) == 1 {
			// A flattened list with no values is just the left hand side; treat it as an empty list.
			exprs = []*Expression{exprs[0], {Value: []any{}}}
		}
		if len(exprs) == 2 {
			rhs := exprs[1]
			typ := reflect.TypeOf(rhs.Value)
			isListVal := typ != nil && typ.Kind() == reflect.Slice
			if rhs.Name == "" && !isListVal && rhs.Condition == nil && rhs.Subquery == nil {
				// Convert the right hand side to a list
				exprs[1] = &Expression{Value: []any{rhs.Value}}
			}
		}
		if len(exprs) > 2 {
			vals := make([]any, 0, len(exprs)-1)
			for _, e := range exprs[1:] {
				vals = append(vals, e.Value)
			}
			exprs = []*Expression{exprs[0], {Value: vals}}
		}
	}

	if len(exprs) != 2 {
		return fmt.Errorf("binary condition must have exactly 2 expressions: %q condition has %d", op, len(exprs))
	}

	left := exprs[0]
	if left == nil {
		return fmt.Errorf("left expression is nil")
	}

	right := exprs[1]
	if right == nil {
		return fmt.Errorf("right expression is nil")
	}

	if op == OperatorEq || op == OperatorNeq {
		if typ := reflect.TypeOf(right.Value); typ != nil && typ.Kind() == reflect.Slice {
			in := OperatorIn
			if op == OperatorNeq {
				in = OperatorNin
			}
			return fmt.Errorf("%q takes a single value, got a list; use %q for a list of values", op, in)
		}
	}

	// Check there isn't an unnest on the right side
	if right.Name != "" {
		_, unnest, _, err := b.sqlForName(right.Name)
		if err != nil {
			return err
		}
		if unnest {
			return fmt.Errorf("cannot apply expression to dimension %q because it requires unnesting, which is only supported for the left side of an operation", right.Name)
		}
	}

	// Handle unnest on the left side
	if left.Name != "" {
		leftExpr, unnest, lookup, err := b.sqlForName(left.Name)
		if err != nil {
			return err
		}

		// If not unnested, write the expression as-is or if its a lookup rewrite as per dialect
		if !unnest {
			if lookup != nil {
				return b.writeLookupCondition(left, right, leftExpr, lookup, op)
			}

			// The left expression is passed along with its rendered SQL so the inner writers can look up the dimension's data type.
			return b.writeBinaryConditionInner(left, right, leftExpr, op)
		}

		// For IN/NIN on unnest dimensions, prefer a native array-contains expression over an unnest join where the dialect supports it.
		// It avoids scanning the unnested rows and double-counting rows whose array contains multiple matching values.
		if op == OperatorIn || op == OperatorNin {
			if handled, err := b.writeArrayContainsCondition(leftExpr, right, op == OperatorNin); handled || err != nil {
				return err
			}
		}

		// Generate unnest join
		unnestTableAlias := b.ast.GenerateIdentifier()
		unnestFrom, tupleStyle, auto, err := b.ast.Dialect.LateralUnnest(leftExpr, unnestTableAlias, left.Name)
		if err != nil {
			return err
		}
		if auto {
			// Means the DB automatically unnests, so we can treat it as a normal value
			leftExpr = b.ast.Dialect.AutoUnnest(leftExpr)
			return b.writeBinaryConditionInner(left, right, leftExpr, op)
		}
		// A filter on an unnest dimension that is not selected should match each source row once, even if several of its elements match.
		// Prefer the dialect's native any-element expression, otherwise use a correlated EXISTS subquery over the unnest join.
		open, elem, closing, ok := b.ast.Dialect.ArrayAnyExpression(leftExpr, unnestTableAlias)
		if ok && right.Subquery != nil {
			return fmt.Errorf("dialect %s does not support subquery filters on unnest dimension %q", b.ast.Dialect, left.Name)
		}
		if !ok && !tupleStyle {
			return fmt.Errorf("dialect %s cannot filter on unnest dimension %q: it must support tuple-style unnest or an array any-element expression", b.ast.Dialect, left.Name)
		}
		if !ok {
			open = "EXISTS (SELECT 1 FROM " + unnestFrom + " WHERE "
			elem = b.ast.Dialect.UnnestedColumn(unnestTableAlias, left.Name)
			closing = ")"
		}

		// Need to move "NOT" to outside of the subquery
		var not bool
		switch op {
		case OperatorNeq:
			op = OperatorEq
			not = true
		case OperatorNin:
			op = OperatorIn
			not = true
		case OperatorNilike:
			op = OperatorIlike
			not = true
		}

		if not {
			b.writeString("NOT ")
		}
		b.writeString(open)
		err = b.writeBinaryConditionInner(nil, right, elem, op)
		if err != nil {
			return err
		}
		b.writeString(closing)
		return nil
	}

	// Handle netiher side is a name
	return b.writeBinaryConditionInner(left, right, "", op)
}

// writeLookupCondition writes a binary condition whose left side is a lookup dimension.
// The dimension's value is the lookup table's value for the row's key,
// so the condition is rewritten to one on the key: "key IN (SELECT key FROM lookup WHERE <condition on value>)".
// This lets the database use an index on the key column instead of evaluating the lookup for every row.
//
// Keys that are absent from the lookup table are not covered by the rewrite.
// Their value is NULL, or the lookup default expression if one is set,
// and a condition that matches that value must include those rows as well.
// The NULL case assumes the lookup table's value column is nullable without a custom default;
// otherwise absent keys resolve to that column's default value, which this rewrite does not account for.
func (b *sqlExprBuilder) writeLookupCondition(left, right *Expression, leftExpr string, lookup *lookupMeta, op Operator) error {
	// Rows whose value is NULL cannot be found through the lookup table, so a condition that matches NULL is applied to the dimension expression itself.
	// Such conditions (selecting NULL, or excluding values) could not use an index on the key column anyway.
	if conditionMatchesNull(right, op) {
		return b.writeBinaryConditionInner(left, right, leftExpr, op)
	}
	// From here on, right is a value (conditionMatchesNull sends names, conditions and subqueries to the plain condition above),
	// so writing it a second time for the default expression below doesn't compound when conditions nest.

	selectKeys, err := b.ast.Dialect.LookupSelectExpr(lookup.table, lookup.keyCol)
	if err != nil {
		return err
	}

	if lookup.defaultExpr != "" {
		b.writeByte('(')
	}
	b.writeString(lookup.keyExpr)
	b.writeString(" IN (")
	b.writeString(selectKeys)
	b.writeString(" WHERE ")
	err = b.writeBinaryConditionInner(nil, right, lookup.valueCol, op)
	if err != nil {
		return err
	}
	b.writeByte(')')

	if lookup.defaultExpr != "" {
		// Absent keys resolve to the default expression, so they match when the condition holds for it.
		// When the default expression is a constant, the database folds the condition on it: when it is false, only the indexed condition above remains.
		b.writeString(" OR (")
		err = b.writeBinaryConditionInner(nil, right, lookup.defaultExpr, op)
		if err != nil {
			return err
		}
		b.writeString(" AND ")
		b.writeString(lookup.keyExpr)
		b.writeString(" NOT IN (")
		b.writeString(selectKeys)
		b.writeString(")))")
	}

	return nil
}

func (b *sqlExprBuilder) writeBinaryConditionInner(left, right *Expression, leftOverride string, op Operator) error {
	// IN and ILIKE conditions may write their left operand twice, for example "x NOT IN (...)" becomes "(x NOT IN (...) OR x IS NULL)".
	// A condition as that operand would be written twice too, so nesting it would double the SQL at every level.
	// It has no meaning in a metrics filter anyway.
	switch op {
	case OperatorIn, OperatorNin, OperatorIlike, OperatorNilike:
		if leftOverride == "" && !isSimpleOperand(left) {
			return fmt.Errorf("invalid expression: the left side of an IN or LIKE condition must be a dimension, a measure, a value or a cast of one")
		}
	}

	var joiner string
	switch op {
	case OperatorEq:
		joiner = " = "
	case OperatorNeq:
		joiner = " != "
	case OperatorLt:
		joiner = " < "
	case OperatorLte:
		joiner = " <= "
	case OperatorGt:
		joiner = " > "
	case OperatorGte:
		joiner = " >= "
	case OperatorIlike:
		return b.writeILikeCondition(left, right, leftOverride, false)
	case OperatorNilike:
		return b.writeILikeCondition(left, right, leftOverride, true)
	case OperatorIn:
		return b.writeInCondition(left, right, leftOverride, false)
	case OperatorNin:
		return b.writeInCondition(left, right, leftOverride, true)
	default:
		return fmt.Errorf("invalid binary condition operator %q", op)
	}

	b.writeByte('(')

	if leftOverride != "" {
		b.writeParenthesizedString(leftOverride)
	} else {
		err := b.writeExpression(left)
		if err != nil {
			return err
		}
	}
	if hasNilValue(right) {
		// Special cases:
		// "dim = NULL" should be written as "dim IS NULL"
		// "dim != NULL" should be written as "dim IS NOT NULL"
		if op == OperatorEq {
			b.writeString(" IS NULL)")
			return nil
		} else if op == OperatorNeq {
			b.writeString(" IS NOT NULL)")
			return nil
		}
	}
	b.writeString(joiner)
	err := b.writeExpression(right)
	if err != nil {
		return err
	}

	b.writeByte(')')

	return nil
}

func (b *sqlExprBuilder) writeILikeCondition(left, right *Expression, leftOverride string, not bool) error {
	b.writeByte('(')

	if b.ast.Dialect.SupportsILike() {
		// Output: <left> [NOT] ILIKE <right>

		if leftOverride != "" {
			b.writeParenthesizedString(leftOverride)
		} else {
			err := b.writeExpression(left)
			if err != nil {
				return err
			}
		}

		b.writeString(b.ast.Dialect.GetCastExprForLike())

		if not {
			b.writeString(" NOT ILIKE ")
		} else {
			b.writeString(" ILIKE ")
		}

		err := b.writeExpression(right)
		if err != nil {
			return err
		}

		b.writeString(b.ast.Dialect.GetCastExprForLike())
	} else if b.ast.Dialect.SupportsRegexMatch() {
		// Output: [NOT] <regexFunc>(<left>, <regex>) [OR <left> IS NULL]
		if not {
			b.writeString(" NOT ")
		}
		regexFunc, err := b.ast.Dialect.GetRegexMatchFunction()
		if err != nil {
			return err
		}
		b.writeString(regexFunc)
		b.writeByte('(')
		if leftOverride != "" && b.needsStringCastForRegexMatch(left) {
			// Regex match functions only accept string operands, so a known non-string dimension is cast.
			// A dimension reference always arrives with its rendered SQL in leftOverride (see writeBinaryCondition).
			expr, err := b.ast.Dialect.GetRegexMatchCastExpr("(" + leftOverride + ")")
			if err != nil {
				return err
			}
			b.writeString(expr)
		} else if leftOverride != "" {
			b.writeParenthesizedString(leftOverride)
		} else {
			err := b.writeExpression(left)
			if err != nil {
				return err
			}
		}
		b.writeString(", ")
		expr, err := convertLikeExpressionToRegexExpression(right)
		if err != nil {
			return fmt.Errorf("failed to convert LIKE expression to regex pattern: %w", err)
		}
		err = b.writeExpression(expr)
		if err != nil {
			return fmt.Errorf("failed to write regex pattern expression: %w", err)
		}
		b.writeByte(')')
		if not {
			b.writeString(" OR ")
			if leftOverride != "" {
				b.writeParenthesizedString(leftOverride)
			} else {
				err := b.writeExpression(left)
				if err != nil {
					return err
				}
			}
			b.writeString(" IS NULL")
		}

		b.writeByte(')')

		return nil
	} else {
		// Output: LOWER(<left>) [NOT] LIKE LOWER(<right>)

		b.writeString("LOWER(")
		if leftOverride != "" {
			b.writeString(leftOverride)
		} else {
			err := b.writeExpression(left)
			if err != nil {
				return err
			}
		}
		b.writeString(b.ast.Dialect.GetCastExprForLike())
		b.writeByte(')')

		if not {
			b.writeString(" NOT LIKE ")
		} else {
			b.writeString(" LIKE ")
		}

		b.writeString("LOWER(")
		err := b.writeExpression(right)
		if err != nil {
			return err
		}
		b.writeString(b.ast.Dialect.GetCastExprForLike())
		b.writeByte(')')
	}

	// When you have "dim NOT ILIKE <val>", then NULL values are always excluded. We need to explicitly include it.
	if not {
		b.writeString(" OR ")
		if leftOverride != "" {
			b.writeParenthesizedString(leftOverride)
		} else {
			err := b.writeExpression(left)
			if err != nil {
				return err
			}
		}
		b.writeString(" IS NULL")
	}

	b.writeByte(')')

	return nil
}

// needsStringCastForRegexMatch reports whether the left operand of a regex match must be cast to a string.
// A dimension is cast if its resolved data type is known and not a string.
// Dimensions of unknown type and expressions that are not a plain dimension reference are never cast.
func (b *sqlExprBuilder) needsStringCastForRegexMatch(left *Expression) bool {
	if left == nil || left.Name == "" {
		return false
	}
	dim, err := b.ast.LookupDimension(left.Name, b.visible)
	if err != nil || dim.DataType == nil {
		return false
	}
	return dim.DataType.Code != runtimev1.Type_CODE_UNSPECIFIED && dim.DataType.Code != runtimev1.Type_CODE_STRING
}

func (b *sqlExprBuilder) writeInCondition(left, right *Expression, leftOverride string, not bool) error {
	if right.Value != nil {
		vals, ok := right.Value.([]any)
		if !ok {
			return fmt.Errorf("the right value must be a list of values for an IN condition")
		}

		return b.writeInConditionForValues(left, leftOverride, vals, not)
	}

	b.writeByte('(')

	if leftOverride != "" {
		b.writeParenthesizedString(leftOverride)
	} else {
		err := b.writeExpression(left)
		if err != nil {
			return err
		}
	}

	if not {
		b.writeString(" NOT IN ")
	} else {
		b.writeString(" IN ")
	}

	err := b.writeExpression(right)
	if err != nil {
		return err
	}

	b.writeByte(')')

	return nil
}

func (b *sqlExprBuilder) writeInConditionForValues(left *Expression, leftOverride string, vals []any, not bool) error {
	var hasNull, hasNonNull bool
	for _, v := range vals {
		if v == nil {
			hasNull = true
		} else {
			hasNonNull = true
		}
		if hasNull && hasNonNull {
			break
		}
	}

	if len(vals) == 0 {
		if not {
			b.writeString("TRUE")
		} else {
			b.writeString("FALSE")
		}
		return nil
	}

	b.writeByte('(')

	if hasNonNull {
		if leftOverride != "" {
			b.writeParenthesizedString(leftOverride)
		} else {
			err := b.writeExpression(left)
			if err != nil {
				return err
			}
		}

		if not {
			b.writeString(" NOT IN ")
		} else {
			b.writeString(" IN ")
		}

		b.writeByte('(')
		var comma bool
		for _, val := range vals {
			if val == nil {
				continue
			}
			if comma {
				b.writeString(",?")
			} else {
				comma = true
				b.writeString("?")
			}
			if err := b.addArgs(val); err != nil {
				return err
			}
		}
		b.writeByte(')')
	}

	if hasNull {
		if hasNonNull {
			if not {
				b.writeString(" AND ")
			} else {
				b.writeString(" OR ")
			}
		}

		if leftOverride != "" {
			b.writeParenthesizedString(leftOverride)
		} else {
			err := b.writeExpression(left)
			if err != nil {
				return err
			}
		}

		if not {
			b.writeString(" IS NOT NULL")
		} else {
			b.writeString(" IS NULL")
		}
	}

	// When you have "dim NOT IN (...)", then NULL values are always excluded. We need to explicitly include it.
	if not && !hasNull {
		b.writeString(" OR ")
		if leftOverride != "" {
			b.writeParenthesizedString(leftOverride)
		} else {
			err := b.writeExpression(left)
			if err != nil {
				return err
			}
		}
		b.writeString(" IS NULL")
	}

	b.writeByte(')')

	return nil
}

// writeArrayContainsCondition writes a native array-contains condition for a list of values.
// It returns false without writing anything if the dialect has no such expression.
func (b *sqlExprBuilder) writeArrayContainsCondition(leftExpr string, right *Expression, not bool) (bool, error) {
	vals, isList := right.Value.([]any)
	if isList && len(vals) == 0 {
		if not {
			b.writeString("TRUE")
		} else {
			b.writeString("FALSE")
		}
		return true, nil
	}

	// NULL values in the list are not handled separately: ClickHouse's hasAny matches them, while DuckDB's list_has_any and Databricks' arrays_overlap ignore them.
	// There is no reliable way to check for NULL elements; leftExpr IS NULL checks for a NULL array, not NULL elements.
	expr, ok := b.ast.Dialect.ArrayContainsAnyExpression("("+leftExpr+")", strings.TrimSuffix(strings.Repeat("?,", len(vals)), ","))
	if !ok {
		return false, nil
	}
	if !isList {
		return false, fmt.Errorf("the right value must be a list of values for an array IN condition")
	}

	b.writeByte('(')
	if not {
		b.writeString("NOT ")
	}
	b.writeString(expr)
	b.writeByte(')')
	if err := b.addArgs(vals...); err != nil {
		return false, err
	}

	return true, nil
}

func (b *sqlExprBuilder) writeByte(v byte) {
	b.budget.bytes++
	_ = b.out.WriteByte(v)
}

func (b *sqlExprBuilder) writeString(s string) {
	b.budget.bytes += len(s)
	_, _ = b.out.WriteString(s)
}

func (b *sqlExprBuilder) writeParenthesizedString(s string) {
	b.budget.bytes += len(s) + 2
	_ = b.out.WriteByte('(')
	_, _ = b.out.WriteString(s)
	_ = b.out.WriteByte(')')
}

// argBytes returns the size of the string and binary values in args.
func argBytes(args []any) int {
	var n int
	for _, v := range args {
		switch v := v.(type) {
		case string:
			n += len(v)
		case []byte:
			n += len(v)
		}
	}
	return n
}

// hasMap reports whether v is a map or a list that contains one.
func hasMap(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Map:
		return true
	case reflect.Interface, reflect.Pointer:
		return !v.IsNil() && hasMap(v.Elem())
	case reflect.Slice, reflect.Array:
		switch v.Type().Elem().Kind() {
		case reflect.Interface, reflect.Pointer, reflect.Map, reflect.Slice, reflect.Array:
			for i := range v.Len() {
				if hasMap(v.Index(i)) {
					return true
				}
			}
		}
	}
	return false
}

// isSimpleOperand reports whether e is a name, a value, or a cast of one, which the builder can write more than once without compounding.
func isSimpleOperand(e *Expression) bool {
	switch {
	case e == nil:
		return false
	case e.Name != "" || e.Value != nil:
		return true
	case e.Condition != nil && e.Condition.Operator == OperatorCast && len(e.Condition.Expressions) > 0:
		return isSimpleOperand(e.Condition.Expressions[0])
	default:
		return false
	}
}

// conditionMatchesNull reports whether a binary condition, as written by writeBinaryConditionInner, holds when its left operand is NULL.
// For IN and NOT IN the right operand is a list of values; for the other operators it is a single value.
// It returns true when the right operand is not a plain value, since the outcome cannot be determined in that case.
func conditionMatchesNull(right *Expression, op Operator) bool {
	if right.Name != "" || right.Condition != nil || right.Subquery != nil {
		return true
	}
	switch op {
	case OperatorEq:
		// "dim = NULL" is written as "dim IS NULL"; a comparison with any other value is not true for NULL.
		return right.Value == nil
	case OperatorIn:
		// A NULL in the list is written as "OR dim IS NULL".
		vals, _ := right.Value.([]any)
		return slices.Contains(vals, nil)
	case OperatorNin:
		// NOT IN is written with "OR dim IS NULL" unless NULL is one of the excluded values, and an empty list is written as TRUE.
		vals, _ := right.Value.([]any)
		return !slices.Contains(vals, nil)
	case OperatorNilike:
		// NOT ILIKE is written with "OR dim IS NULL".
		return true
	default:
		// "dim != NULL" is written as "dim IS NOT NULL"; the remaining comparisons are never true for NULL.
		return false
	}
}

func (b *sqlExprBuilder) sqlForName(name string) (expr string, unnest bool, lookup *lookupMeta, err error) {
	// If node is nil, we are evaluating the expression against the underlying table.
	// In this case, we only allow filters to reference dimension names.
	if b.node == nil {
		// First, search for the dimension in the ASTs dimension fields (this also covers any computed dimension)
		for _, f := range b.ast.dimFields {
			if f.Name == name {
				// Note that we return "false" even though it may be an unnest dimension because it will already have been unnested since it's one of the dimensions included in the query.
				// So we can filter against it as if it's a normal dimension.
				return f.Expr, false, f.LookupMeta, nil
			}
		}

		// Second, search for the dimension in the metrics view's dimensions (since expressions are allowed to reference dimensions not included in the query)
		dim, err := b.ast.LookupDimension(name, b.visible)
		if err != nil {
			return "", false, nil, fmt.Errorf("invalid dimension reference %q: %w", name, err)
		}

		ex, err := b.ast.Dialect.MetricsViewDimensionExpression(dim)
		if err != nil {
			return "", false, nil, fmt.Errorf("invalid dimension reference %q: %w", name, err)
		}

		// Note: If dim.Unnest is true, we need to unnest it inside of the generated expression (because it's not part of the dimFields and therefore not unnested with a LATERAL JOIN).
		return ex, dim.Unnest, newLookupMeta(b.ast.Dialect, dim), nil
	}

	// Since node is not nil, we're in the context of a wrapped SELECT.
	// We only allow expressions against the node's dimensions and measures (not those in scope within sub-queries).

	// Check if it's a dimension name
	for _, f := range b.node.DimFields {
		if f.Name == name {
			// NOTE: We don't need to handle Unnest here because it's always applied at the innermost query (i.e. when node==nil).
			return f.Expr, false, nil, nil
		}
	}

	// Can't have expressions against a measure field unless it's a pseudo-HAVING clause (pseudo because we currently output it as a WHERE in an outer SELECT)
	if !b.pseudoHaving {
		return "", false, nil, fmt.Errorf("name %q in expression is not a dimension available in the current context", name)
	}

	// Check measure fields
	for _, f := range b.node.MeasureFields {
		if f.Name == name {
			return f.Expr, false, nil, nil
		}
	}

	return "", false, nil, fmt.Errorf("name %q in expression is not a dimension or measure available in the current context", name)
}

func convertLikeExpressionToRegexExpression(like *Expression) (*Expression, error) {
	val, ok := like.Value.(string)
	if !ok {
		return nil, fmt.Errorf("the pattern expression for regex match function must be a string value, got %T", like.Value)
	}
	return &Expression{Value: LikePatternToRegex(val)}, nil
}

// LikePatternToRegex converts a SQL LIKE pattern to a case insensitive regex match pattern, e.g. "%foo%" becomes "^(?i).*foo.*$".
// It is exported so that rewrites which narrow a dimension to the values matching an ILIKE filter (see the Druid MVD executor rewrite) use exactly the regex the filter is compiled with.
func LikePatternToRegex(pattern string) string {
	return fmt.Sprintf("^(?i)%s$", strings.ReplaceAll(pattern, "%", ".*"))
}

// skipMetricsViewSecurity implements the MetricsViewSecurity interface in a way that allows all access.
type skipMetricsViewSecurity struct{}

var _ MetricsViewSecurity = skipMetricsViewSecurity{}

func (s skipMetricsViewSecurity) CanAccessField(field string) bool {
	return true
}

func (s skipMetricsViewSecurity) RowFilter(dialect drivers.Dialect) (string, error) {
	return "", nil
}

func (s skipMetricsViewSecurity) QueryFilter() *runtimev1.Expression {
	return nil
}
