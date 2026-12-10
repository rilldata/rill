package redshift

import (
	"strings"

	"github.com/rilldata/rill/runtime/drivers"
)

type dialect struct {
	drivers.BaseDialect
}

var DialectRedshift drivers.Dialect = func() drivers.Dialect {
	d := &dialect{}
	d.BaseDialect = drivers.NewBaseDialect(drivers.DialectNameRedshift, drivers.DoubleQuotesEscapeIdentifier, drivers.DoubleQuotesEscapeIdentifier)
	return d
}()

// EscapeStringValue quotes s as a Redshift string literal.
// Unlike current PostgreSQL, Redshift processes backslash escapes in string literals (for example, its default LIKE escape is written '\\').
func (d *dialect) EscapeStringValue(s string) string {
	return "'" + stringValueEscaper.Replace(s) + "'"
}

var stringValueEscaper = strings.NewReplacer(`\`, `\\`, `'`, `''`)
