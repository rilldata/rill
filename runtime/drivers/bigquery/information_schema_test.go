package bigquery_test

import (
	"testing"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/testruntime/testmode"
	"github.com/stretchr/testify/require"
)

func TestListDatabaseSchemas(t *testing.T) {
	testmode.Expensive(t)
	conn, _ := acquireTestBigQuery(t)
	is, ok := conn.AsInformationSchema()
	require.True(t, ok)

	all, next, err := is.ListDatabaseSchemas(t.Context(), 1000, "")
	require.NoError(t, err)
	require.Empty(t, next)
	require.Contains(t, all, &drivers.DatabaseSchemaInfo{Database: "rilldata", DatabaseSchema: "integration_test"})
	require.Contains(t, all, &drivers.DatabaseSchemaInfo{Database: "rilldata", DatabaseSchema: "integration_test_2"})

	// Paginating one at a time returns the same schemas.
	var paged []*drivers.DatabaseSchemaInfo
	for {
		res, tok, err := is.ListDatabaseSchemas(t.Context(), 1, next)
		require.NoError(t, err)
		require.Len(t, res, 1)
		paged = append(paged, res...)
		if tok == "" {
			break
		}
		next = tok
	}
	require.Equal(t, all, paged)
}

func TestListTables(t *testing.T) {
	testmode.Expensive(t)
	conn, _ := acquireTestBigQuery(t)
	is, ok := conn.AsInformationSchema()
	require.True(t, ok)

	all, next, err := is.ListTables(t.Context(), "rilldata", "integration_test", 1000, "")
	require.NoError(t, err)
	require.Empty(t, next)
	require.Contains(t, all, &drivers.TableInfo{Name: "all_datatypes", View: false})
	require.Contains(t, all, &drivers.TableInfo{Name: "ad_bids", View: false})
	require.Contains(t, all, &drivers.TableInfo{Name: "ad_bids_view", View: true})
	require.Contains(t, all, &drivers.TableInfo{Name: "ad_bids_mv", View: true})

	// Paginating one at a time returns the same tables.
	var paged []*drivers.TableInfo
	for {
		res, tok, err := is.ListTables(t.Context(), "rilldata", "integration_test", 1, next)
		require.NoError(t, err)
		require.LessOrEqual(t, len(res), 1)
		paged = append(paged, res...)
		if tok == "" {
			break
		}
		next = tok
	}
	require.Equal(t, all, paged)
}

func TestLookupView(t *testing.T) {
	testmode.Expensive(t)
	conn, _ := acquireTestBigQuery(t)
	is, ok := conn.AsInformationSchema()
	require.True(t, ok)

	for name, view := range map[string]bool{"ad_bids": false, "ad_bids_view": true, "ad_bids_mv": true} {
		tbl, err := is.Lookup(t.Context(), "rilldata", "integration_test", name)
		require.NoError(t, err)
		require.Equal(t, view, tbl.View, name)
	}
}

// TestInformationSchemaNamesAreQuoted checks that a project or dataset name cannot end the quoted INFORMATION_SCHEMA path
// and add SQL to the metadata queries, such as a UNION that reads another table.
func TestInformationSchemaNamesAreQuoted(t *testing.T) {
	testmode.Expensive(t)
	conn, olap := acquireTestBigQuery(t)
	is, ok := conn.AsInformationSchema()
	require.True(t, ok)

	// The same calls succeed with plain names, so the errors below come from the injected names and not from the connection.
	tables, _, err := is.ListTables(t.Context(), "rilldata", "integration_test", 10, "")
	require.NoError(t, err)
	require.NotEmpty(t, tables)
	table := &drivers.OlapTable{Database: "rilldata", DatabaseSchema: "integration_test", Name: "all_datatypes"}
	require.NoError(t, olap.InformationSchema().LoadDDL(t.Context(), table))
	require.NotEmpty(t, table.DDL)

	// union reads a row count from another table; it is valid SQL after a closed path, with the rest of the query commented out.
	union := func(cols string) string {
		return " WHERE FALSE UNION ALL SELECT " + cols + " FROM `rilldata.integration_test.all_datatypes` -- "
	}
	tests := []struct {
		name  string
		names func(cols string) (database, schema string)
	}{
		{
			name: "backtick in dataset",
			names: func(cols string) (string, string) {
				return "rilldata", "integration_test.INFORMATION_SCHEMA.TABLES`" + union(cols)
			},
		},
		{
			name: "backtick in project",
			names: func(cols string) (string, string) {
				return "rilldata.integration_test.INFORMATION_SCHEMA.TABLES`" + union(cols), "x"
			},
		},
		{
			name: "backslash before backtick",
			names: func(cols string) (string, string) {
				return "rilldata", "integration_test.INFORMATION_SCHEMA.TABLES\\`" + union(cols)
			},
		},
		{
			name: "trailing backslash",
			names: func(string) (string, string) {
				return "rilldata", `integration_test\`
			},
		},
		{
			name: "newline",
			names: func(cols string) (string, string) {
				return "rilldata", "integration_test.INFORMATION_SCHEMA.TABLES`\n" + union(cols)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			database, schema := tt.names("CAST(COUNT(*) AS STRING), 'BASE TABLE'")
			tables, _, err := is.ListTables(t.Context(), database, schema, 10, "")
			require.Error(t, err)
			require.Empty(t, tables)

			database, schema = tt.names("CAST(COUNT(*) AS STRING)")
			table := &drivers.OlapTable{Database: database, DatabaseSchema: schema, Name: "all_datatypes"}
			require.Error(t, olap.InformationSchema().LoadDDL(t.Context(), table))
			require.Empty(t, table.DDL)
		})
	}
}
