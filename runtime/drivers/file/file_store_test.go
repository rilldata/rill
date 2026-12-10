package file

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFilePathsSymlinkContainment(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.csv")
	require.NoError(t, os.WriteFile(secret, []byte("a,b\n1,2\n"), 0o644))

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "data"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "data", "ok.csv"), []byte("a\n1\n"), 0o644))
	require.NoError(t, os.Symlink(secret, filepath.Join(root, "data", "leak.csv")))

	c := newFileConnection(t, root)

	paths, _, err := c.FilePaths(t.Context(), map[string]any{"path": "data/ok.csv"})
	require.NoError(t, err)
	require.Equal(t, []string{filepath.Join(root, "data", "ok.csv")}, paths)

	// A glob that matches a symlink to a file outside the repo must be rejected.
	_, _, err = c.FilePaths(t.Context(), map[string]any{"path": "data/*.csv"})
	require.Error(t, err)

	// So must globs that match Git metadata,
	// or a file name with glob characters, which DuckDB would expand again when it reads the list of matches.
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".git", "config"), []byte("[remote]"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "[.]git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "[.]git", "config"), []byte("literal"), 0o644))
	for _, p := range []string{".gi?/config", "[.]git/config", "**/config", "?.]git/config"} {
		_, _, err = c.FilePaths(t.Context(), map[string]any{"path": p})
		require.Error(t, err, "path %q", p)
	}
	paths, _, err = c.FilePaths(t.Context(), map[string]any{"path": "data/ok*.csv"})
	require.NoError(t, err)
	require.Equal(t, []string{filepath.Join(root, "data", "ok.csv")}, paths)

	// With host access, the symlink is followed as before.
	c.driverConfig.AllowHostAccess = true
	paths, _, err = c.FilePaths(t.Context(), map[string]any{"path": "data/*.csv"})
	require.NoError(t, err)
	require.Len(t, paths, 2)
}
