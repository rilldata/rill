package queries_test

import (
	"bytes"
	"os"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	_ "github.com/rilldata/rill/runtime/drivers/duckdb"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/queries"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestDuckDBCopyExportHosted checks that DuckDB exports work without host access, where DuckDB can only write to the instance's directories.
func TestDuckDBCopyExportHosted(t *testing.T) {
	// Lay out storage like the runtime does (see Runtime.TempDir and runtime/connection_cache.go).
	st := storage.MustNew(t.TempDir(), nil)
	handle, err := drivers.Open(t.Context(), "duckdb", "duckdb", "instance", map[string]any{}, st.WithPrefix("instance", "duckdb"), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer handle.Close()
	olap, ok := handle.AsOLAP("instance")
	require.True(t, ok)
	instanceTempDir, err := st.WithPrefix("instance").TempDir()
	require.NoError(t, err)

	for _, format := range []runtimev1.ExportFormat{runtimev1.ExportFormat_EXPORT_FORMAT_CSV, runtimev1.ExportFormat_EXPORT_FORMAT_PARQUET} {
		var buf bytes.Buffer
		err = queries.DuckDBCopyExport(t.Context(), &buf, &runtime.ExportOptions{Format: format}, instanceTempDir, "SELECT 42 AS x", nil, "export", olap, format)
		require.NoError(t, err, format)
		require.NotZero(t, buf.Len(), format)
		if format == runtimev1.ExportFormat_EXPORT_FORMAT_CSV {
			require.Equal(t, "x\n42\n", buf.String())
		}
	}

	// The system temporary directory is outside the instance's directories.
	var buf bytes.Buffer
	err = queries.DuckDBCopyExport(t.Context(), &buf, &runtime.ExportOptions{Format: runtimev1.ExportFormat_EXPORT_FORMAT_CSV}, os.TempDir(), "SELECT 42 AS x", nil, "export", olap, runtimev1.ExportFormat_EXPORT_FORMAT_CSV)
	require.ErrorContains(t, err, "Permission Error")
}
