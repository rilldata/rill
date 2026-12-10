package salesforce

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	force "github.com/ForceCLI/force/lib"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestBulkJobTempDir checks that batch results are written to the connector's storage, inside the instance's temporary directory.
// In hosted environments, DuckDB can only read files in the instance's directories (see the duckdb driver's restrictedAccess).
func TestBulkJobTempDir(t *testing.T) {
	st := storage.MustNew(t.TempDir(), nil).WithPrefix("instance", "salesforce")
	connectorTempDir, err := st.TempDir()
	require.NoError(t, err)
	instanceTempDir := filepath.Dir(connectorTempDir)
	tempDir, err := st.RandomTempDir("salesforce")
	require.NoError(t, err)

	j := makeBulkJob(nil, "Account", "SELECT Id FROM Account", false, tempDir, zap.NewNop())
	// A failed batch has no results to fetch, so this does not call Salesforce.
	j.results = []batchResult{{batch: &force.BatchInfo{State: "Failed"}, resultID: "r1"}}
	path, err := j.retrieveJobResult(t.Context(), 0)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(path, tempDir+string(filepath.Separator)), path)
	require.True(t, strings.HasPrefix(path, instanceTempDir+string(filepath.Separator)), path)

	require.NoError(t, j.Close())
	require.NoFileExists(t, path)
	_, err = os.Stat(tempDir)
	require.True(t, os.IsNotExist(err))
}
