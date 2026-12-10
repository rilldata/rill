package parser

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/rilldata/rill/runtime/drivers"
)

// asSQLString returns a value as a SQL string literal in the given dialect, or as NULL if the value is nil.
// It is how a template should render a value that it doesn't control, such as an API argument, a user attribute or a partition value:
// whatever the value contains, the result is a single literal, so the value can't change the SQL around it.
func asSQLString(dialect drivers.Dialect, input any) (string, error) {
	if input == nil {
		return "NULL", nil
	}
	if t, ok := input.(time.Time); ok {
		return dialect.EscapeStringValue(t.Format(time.RFC3339Nano)), nil
	}

	v := reflect.ValueOf(input)
	switch v.Kind() {
	case reflect.String:
		return dialect.EscapeStringValue(v.String()), nil
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return dialect.EscapeStringValue(fmt.Sprint(input)), nil
	default:
		return "", fmt.Errorf("as_sql_string: can't render a value of type %T as a SQL string (use as_sql_list for lists)", input)
	}
}

// asSQLIdentifier returns a name as a quoted identifier in the given dialect.
// It is how a template should render a table or column name that it doesn't control.
// The name must be a non-empty string: rendering a missing name as nothing would change the meaning of the SQL around it.
func asSQLIdentifier(dialect drivers.Dialect, input any) (string, error) {
	name, ok := input.(string)
	if !ok || name == "" {
		return "", fmt.Errorf("as_sql_identifier: the identifier must be a non-empty string")
	}
	switch dialect.String() {
	case drivers.DialectNameBigQuery:
		// BigQuery reads a quoted name with dots as a path, such as `project.dataset.table`, so a name could point to another dataset.
		if strings.Contains(name, ".") {
			return "", fmt.Errorf("as_sql_identifier: the identifier %q contains a dot, which BigQuery reads as a path", name)
		}
	case drivers.DialectNameSnowflake:
		// Snowflake's dialect leaves a plain name unquoted, where it can mean a keyword or a function, such as current_user.
		// An unquoted name stands for its uppercase form, so quoting that keeps its meaning as a name.
		if escaped := dialect.EscapeIdentifier(name); !strings.HasPrefix(escaped, `"`) {
			return `"` + strings.ToUpper(name) + `"`, nil
		}
	}
	return dialect.EscapeIdentifier(name), nil
}
