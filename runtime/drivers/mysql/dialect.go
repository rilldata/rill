package mysql

import (
	"fmt"
	"strings"

	"github.com/rilldata/rill/runtime/drivers"
)

type dialect struct {
	drivers.BaseDialect
}

var DialectMySQL drivers.Dialect = func() drivers.Dialect {
	d := &dialect{}
	d.BaseDialect = drivers.NewBaseDialect(drivers.DialectNameMySQL, EscapeIdentifier, EscapeIdentifier)
	return d
}()

func (d *dialect) SupportsILike() bool {
	return false
}

func EscapeIdentifier(ident string) string {
	if ident == "" {
		return ident
	}
	// MySQL uses backticks for quoting identifiers
	// Replace any backticks inside the identifier with double backticks.
	return fmt.Sprintf("`%s`", strings.ReplaceAll(ident, "`", "``"))
}

// EscapeStringValue quotes s as a MySQL string literal.
// MySQL processes backslash escapes in string literals unless the NO_BACKSLASH_ESCAPES SQL mode is set,
// so backslashes are escaped and quotes are doubled, which keeps the literal closed in either mode.
// With NO_BACKSLASH_ESCAPES set, the escaped backslashes stay doubled in the value,
// so pass a value that must round-trip exactly as a query argument instead.
func (d *dialect) EscapeStringValue(s string) string {
	return "'" + stringValueEscaper.Replace(s) + "'"
}

var stringValueEscaper = strings.NewReplacer(`\`, `\\`, `'`, `''`)
