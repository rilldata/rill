package project

import (
	"testing"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/clickhouse"
	"github.com/rilldata/rill/runtime/drivers/duckdb"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/stretchr/testify/require"
)

// A table's name comes from the database, so it must reach the database as one quoted name,
// instead of being evaluated as template code or ending the quotes around it.
func TestRowCountSQL(t *testing.T) {
	names := []string{
		`orders`,
		`my "table"`,
		"my `table`",
		`a\" UNION ALL SELECT 1 --`,
		`{{ repeat 2000000000 "x" }}`,
		`{{ .env.secret }}`,
	}
	for _, dialect := range []drivers.Dialect{duckdb.DialectDuckDB, clickhouse.DialectClickhouse} {
		for _, name := range names {
			resolved, err := parser.ResolveTemplate(rowCountSQL, parser.TemplateData{
				Dialect:   dialect,
				Variables: map[string]string{"secret": "hunter2"},
				Args:      map[string]any{"table": name},
			}, false)
			require.NoError(t, err, name)
			require.Equal(t, "SELECT COUNT(*) FROM "+dialect.EscapeIdentifier(name), resolved, name)
		}
	}
}
