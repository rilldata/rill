package clickhouse

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/stretchr/testify/require"
)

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
