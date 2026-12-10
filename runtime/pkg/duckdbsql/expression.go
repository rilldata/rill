package duckdbsql

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// EscapeStringValue escapes a string value for use in an expression passed to EvaluateBool.
func EscapeStringValue(s string) string {
	return fmt.Sprintf("'%s'", strings.ReplaceAll(s, "'", "''"))
}

// EvaluateBool uses DuckDB to evaluate the given expression as a boolean value.
// An expression that evaluates to NULL is an error.
func EvaluateBool(expr string) (bool, error) {
	res, err := evaluateNullBool(expr)
	if err != nil {
		return false, err
	}
	if !res.Valid {
		return false, errors.New("expression evaluated to NULL")
	}
	return res.Bool, nil
}

// ValidateBool checks that the given expression evaluates to a boolean value.
// Unlike EvaluateBool, it accepts NULL, which an expression can render to when it is validated without its real inputs.
func ValidateBool(expr string) error {
	_, err := evaluateNullBool(expr)
	return err
}

// evaluateNullBool uses DuckDB to evaluate the given expression as a boolean value that may be NULL.
func evaluateNullBool(expr string) (sql.NullBool, error) {
	// NOTE: Doing type check in SQL instead of in Go to protect against expressions that return huge values.
	rows, err := query(fmt.Sprintf("SELECT v::BOOLEAN AS b, TYPEOF(v) = 'BOOLEAN' AS is_bool FROM (SELECT (%s) AS v)", expr))
	if err != nil {
		return sql.NullBool{}, err
	}
	defer func() { _ = rows.Close() }()

	var res sql.NullBool
	var isBool bool
	for rows.Next() {
		err := rows.Scan(&res, &isBool)
		if err != nil {
			return sql.NullBool{}, err
		}
	}
	if err := rows.Err(); err != nil {
		return sql.NullBool{}, err
	}
	if !isBool {
		return sql.NullBool{}, errors.New("expression did not evaluate to a bool")
	}
	return res, nil
}
