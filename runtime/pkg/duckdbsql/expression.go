package duckdbsql

import (
	"database/sql"
	"encoding/json"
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
	res, err := EvaluateNullBool(expr)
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
	_, err := EvaluateNullBool(expr)
	return err
}

// EvaluateNullBool uses DuckDB to evaluate the given expression as a boolean value that may be NULL.
func EvaluateNullBool(expr string) (sql.NullBool, error) {
	// NOTE: Doing type check in SQL instead of in Go to protect against expressions that return huge values.
	qry := fmt.Sprintf("SELECT v::BOOLEAN AS b, TYPEOF(v) = 'BOOLEAN' AS is_bool FROM (SELECT (%s) AS v)", expr)

	// The expression can come from a template, and could end the query and add statements of its own,
	// which would run in the database that every caller in the process shares, such as one that replaces a function with a macro.
	// DuckDB runs every statement of a query, so the query must parse as a single SELECT, which can't change the database.
	parsed, err := queryString("SELECT system.main.json_serialize_sql(?::VARCHAR)::BLOB", qry)
	if err != nil {
		return sql.NullBool{}, err
	}
	var stmts struct {
		Error        bool              `json:"error"`
		ErrorMessage string            `json:"error_message"`
		Statements   []json.RawMessage `json:"statements"`
	}
	if err := json.Unmarshal(parsed, &stmts); err != nil {
		return sql.NullBool{}, err
	}
	if stmts.Error {
		return sql.NullBool{}, fmt.Errorf("invalid expression: %s", stmts.ErrorMessage)
	}
	if len(stmts.Statements) != 1 {
		return sql.NullBool{}, errors.New("invalid expression: it ends the query")
	}

	rows, err := query(qry)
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
