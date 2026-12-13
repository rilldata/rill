package duckdb

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSourceReaderParquetExtensionCase(t *testing.T) {
	for _, ext := range []string{".parquet", ".PARQUET", ".Parquet"} {
		t.Run(ext, func(t *testing.T) {
			reader, err := sourceReader([]string{"events" + ext}, ext, nil)
			require.NoError(t, err)
			require.Equal(t, "read_parquet(['events"+ext+"'],hive_partitioning=true)", reader)
		})
	}
}

// TestSourceReaderQuotesPaths checks that a path can't end the list of paths and add SQL,
// since the keys of the objects that a model downloads from a bucket become the names of local files.
func TestSourceReaderQuotesPaths(t *testing.T) {
	dir := t.TempDir()
	legit := filepath.Join(dir, "a.csv")
	evil := filepath.Join(dir, "a.csv'],sample_size=1) UNION ALL SELECT 'injected' --x.csv")
	require.NoError(t, os.WriteFile(legit, []byte("v\nlegit\n"), 0o600))
	require.NoError(t, os.WriteFile(evil, []byte("v\nevil\n"), 0o600))

	reader, err := sourceReader([]string{legit, evil}, ".csv", nil)
	require.NoError(t, err)

	db, err := sql.Open("duckdb", "")
	require.NoError(t, err)
	defer db.Close()
	rows, err := db.QueryContext(t.Context(), "SELECT v FROM "+reader+"\nORDER BY v")
	require.NoError(t, err)
	defer rows.Close()
	var got []string
	for rows.Next() {
		var v string
		require.NoError(t, rows.Scan(&v))
		got = append(got, v)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []string{"evil", "legit"}, got)
}
