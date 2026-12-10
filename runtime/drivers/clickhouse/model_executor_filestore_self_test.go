package clickhouse

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/stretchr/testify/require"
)

func TestInferColumns(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "data.csv")
	require.NoError(t, os.WriteFile(csvPath, []byte("id,name\n1,a\n"), 0o644))
	jsonPath := filepath.Join(dir, "data.json")
	require.NoError(t, os.WriteFile(jsonPath, []byte(`{"id":1,"name":"a"}`+"\n"), 0o644))
	parquetPath := filepath.Join(dir, "data.parquet")
	db, err := sql.Open("duckdb", "")
	require.NoError(t, err)
	_, err = db.Exec(fmt.Sprintf("COPY (SELECT 1::BIGINT AS id, 'a' AS name) TO '%s'", parquetPath))
	require.NoError(t, err)
	require.NoError(t, db.Close())

	opts := &drivers.ModelExecuteOptions{TempDir: t.TempDir()}
	e := &fileStoreToSelfExecutor{}
	for format, path := range map[string]string{"CSV": csvPath, "JSONEachRow": jsonPath, "Parquet": parquetPath} {
		columns, err := e.inferColumns(t.Context(), opts, format, []string{path})
		require.NoError(t, err, format)
		require.Equal(t, `("id" BIGINT, "name" String)`, columns, format)
	}
}

func TestFileExtToFormatCase(t *testing.T) {
	for _, ext := range []string{".parquet", ".PARQUET", ".Parquet"} {
		format, err := fileExtToFormat(ext)
		require.NoError(t, err, ext)
		require.Equal(t, "Parquet", format, ext)
	}
}

// TestInferColumnsQuoting checks that file paths and inferred column names are quoted when inferring the schema of local files,
// since both come from outside Rill: file names from the project or a remote URL, and column names from the file contents.
func TestInferColumnsQuoting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "it's.csv")
	require.NoError(t, os.WriteFile(path, []byte("id,x\\,\"a\"\"b\"\n1,2,3\n"), 0o600))

	e := &fileStoreToSelfExecutor{}
	columns, err := e.inferColumns(t.Context(), &drivers.ModelExecuteOptions{TempDir: dir}, "CSV", []string{path})
	require.NoError(t, err)
	require.Equal(t, `("id" BIGINT, "x\\" BIGINT, "a""b" BIGINT)`, columns)
}
