package fieldselectorpb

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rilldata/rill/runtime/drivers/duckdb"

	// Import the DuckDB driver
	_ "github.com/duckdb/duckdb-go/v2"
)

// resolveDuckDBExpression implements Resolve for FieldSelector.duckdb_expression.
// It evaluates the expression as the select list of "SELECT <expr> FROM t", where t has a column for each field, and returns the selected columns.
//
// The expression comes from project files but runs in the runtime process, so the database has no access to external state.
func resolveDuckDBExpression(expr string, all []string) ([]string, error) {
	qry := fmt.Sprintf("SELECT %s FROM t", expr)

	var res []string
	err := withEphemeralDuckDBConn(func(ctx context.Context, conn *sql.Conn) error {
		var cte strings.Builder
		cte.WriteString("WITH t AS (SELECT ")
		for i, f := range all {
			if i > 0 {
				cte.WriteString(", ")
			}
			cte.WriteString("1 AS ")
			cte.WriteString(duckdb.DialectDuckDB.EscapeIdentifier(f))
		}
		cte.WriteString(") ")

		rows, err := conn.QueryContext(ctx, cte.String()+qry)
		if err != nil {
			return err
		}
		defer rows.Close()

		res, err = rows.Columns()
		if err != nil {
			return err
		}

		return rows.Err()
	})
	if err != nil {
		return nil, err
	}

	// The select list may compute or rename columns, so check that it only selected fields.
	for _, f := range res {
		if !slices.Contains(all, f) {
			return nil, fmt.Errorf("field %q not found", f)
		}
	}

	return res, nil
}

// withEphemeralDuckDBConn opens a fresh in-memory DuckDB, so each call starts clean.
// It has no access to files, the network or extensions, and queries cannot change its configuration.
func withEphemeralDuckDBConn(fn func(ctx context.Context, conn *sql.Conn) error) error {
	db, err := sql.Open("duckdb", "?enable_external_access=false&autoinstall_known_extensions=false&autoload_known_extensions=false&lock_configuration=true")
	if err != nil {
		return err
	}
	defer db.Close()

	// Prepare a short-lived context. This should never take long, but better be safe in case of panics that don't release connections or such.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	return fn(ctx, conn)
}
