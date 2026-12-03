package file

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRepoSymlinkContainment(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("top secret"), 0o644))

	newRepo := func(t *testing.T, allowHostAccess bool) (*connection, string) {
		root := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(root, "rill.yaml"), []byte("title: test\n"), 0o644))
		require.NoError(t, os.Symlink(secret, filepath.Join(root, "leak.yaml")))
		require.NoError(t, os.Symlink(outside, filepath.Join(root, "linkdir")))
		require.NoError(t, os.Symlink(filepath.Join(outside, "created.txt"), filepath.Join(root, "dangling.yaml")))
		c := newFileConnection(t, root)
		c.driverConfig.AllowHostAccess = allowHostAccess
		return c, root
	}

	t.Run("host access disallowed", func(t *testing.T) {
		ctx := t.Context()
		c, root := newRepo(t, false)

		_, err := c.Get(ctx, "/leak.yaml")
		require.Error(t, err)
		_, err = c.Get(ctx, "/linkdir/secret.txt")
		require.Error(t, err)
		_, err = c.Stat(ctx, "/linkdir/secret.txt")
		require.Error(t, err)
		_, err = c.Hash(ctx, []string{"/leak.yaml"})
		require.Error(t, err)

		require.Error(t, c.Put(ctx, "/leak.yaml", strings.NewReader("overwritten")))
		require.Error(t, c.Put(ctx, "/linkdir/new.yaml", strings.NewReader("planted")))
		require.Error(t, c.Put(ctx, "/dangling.yaml", strings.NewReader("planted")))
		require.Error(t, c.MkdirAll(ctx, "/linkdir/newdir"))
		require.Error(t, c.Rename(ctx, "/linkdir/secret.txt", "/stolen.txt"))
		require.Error(t, c.Rename(ctx, "/rill.yaml", "/linkdir/rill.yaml"))
		require.Error(t, c.Delete(ctx, "/linkdir/secret.txt", false))

		got, err := os.ReadFile(secret)
		require.NoError(t, err)
		require.Equal(t, "top secret", string(got))
		require.NoFileExists(t, filepath.Join(outside, "new.yaml"))
		require.NoFileExists(t, filepath.Join(outside, "created.txt"))
		require.NoFileExists(t, filepath.Join(outside, "rill.yaml"))
		require.NoDirExists(t, filepath.Join(outside, "newdir"))
		require.FileExists(t, filepath.Join(root, "rill.yaml"))

		entries, err := c.ListGlob(ctx, "**", false)
		require.NoError(t, err)
		for _, e := range entries {
			require.NotEqual(t, "/linkdir/secret.txt", e.Path)
		}

		// Renaming a symlink moves the link without touching its target.
		mtime := time.Now().Add(-time.Hour).Truncate(time.Second)
		require.NoError(t, os.Chtimes(secret, mtime, mtime))
		require.NoError(t, c.Rename(ctx, "/leak.yaml", "/moved.yaml"))
		info, err := os.Stat(secret)
		require.NoError(t, err)
		require.True(t, info.ModTime().Equal(mtime), "the symlink's target was touched")
		// A symlink at the destination exists, even when its target doesn't.
		require.ErrorIs(t, c.Rename(ctx, "/rill.yaml", "/dangling.yaml"), os.ErrExist)

		// Files inside the repo still work.
		require.NoError(t, c.Put(ctx, "/models/foo.sql", strings.NewReader("SELECT 1")))
		blob, err := c.Get(ctx, "models/foo.sql")
		require.NoError(t, err)
		require.Equal(t, "SELECT 1", blob)
	})

	t.Run("host access allowed", func(t *testing.T) {
		// Rill Developer runs with host access allowed, where the user's own symlinks keep working.
		ctx := t.Context()
		c, _ := newRepo(t, true)

		blob, err := c.Get(ctx, "/leak.yaml")
		require.NoError(t, err)
		require.Equal(t, "top secret", blob)
		blob, err = c.Get(ctx, "/linkdir/secret.txt")
		require.NoError(t, err)
		require.Equal(t, "top secret", blob)

		// Git metadata stays protected.
		require.Error(t, c.Put(ctx, "/.git/config", strings.NewReader("[core]\n")))
	})
}
