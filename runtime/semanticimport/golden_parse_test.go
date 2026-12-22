package semanticimport_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	_ "github.com/rilldata/rill/runtime/drivers/file"
)

// TestGoldenFilesParse checks that every generated golden file parses as a valid metrics view.
func TestGoldenFilesParse(t *testing.T) {
	dirs, err := filepath.Glob("testdata/golden/*")
	require.NoError(t, err)
	require.NotEmpty(t, dirs)
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, "rill.yaml"), nil, 0o644))
			files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
			require.NoError(t, err)
			for _, f := range files {
				data, err := os.ReadFile(f)
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(filepath.Join(root, filepath.Base(f)), data, 0o644))
			}

			handle, err := drivers.Open(t.Context(), "file", "", "default", map[string]any{"dsn": root}, storage.MustNew(root, nil), activity.NewNoopClient(), zap.NewNop())
			require.NoError(t, err)
			t.Cleanup(func() { _ = handle.Close() })
			repo, ok := handle.AsRepoStore("")
			require.True(t, ok)

			p, err := parser.Parse(t.Context(), repo, "", "", "duckdb", false)
			require.NoError(t, err)
			for _, pe := range p.Errors {
				require.Failf(t, "parse error", "%s: %s", pe.FilePath, pe.Message)
			}
			for _, f := range files {
				name := strings.TrimSuffix(filepath.Base(f), ".yaml")
				_, ok := p.Resources[parser.ResourceName{Kind: parser.ResourceKindMetricsView, Name: name}]
				require.True(t, ok, "no metrics view %q", name)
			}
		})
	}
}
