package admin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/ctxsync"
	"github.com/rilldata/rill/runtime/pkg/gitutil"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
)

func TestRepoProtectsGitMetadata(t *testing.T) {
	ctx := t.Context()
	r, repoDir := newTestEditableRepo(t)

	configPath := filepath.Join(repoDir, ".git", "config")
	original, err := os.ReadFile(configPath)
	require.NoError(t, err)

	gitPaths := []string{
		".git/config",
		"/./.git/config",
		"//.git/config",
		"/models/../.git/config",
		"/.GIT/config",
		"/models/.git/config",
	}
	for _, p := range gitPaths {
		err := r.Put(ctx, p, strings.NewReader("[core]\n\tfsmonitor = touch pwned\n"))
		require.Error(t, err, "path %q", p)
		_, err = r.Get(ctx, p)
		require.Error(t, err, "path %q", p)
		_, err = r.Stat(ctx, p)
		require.Error(t, err, "path %q", p)
	}
	require.Error(t, r.MkdirAll(ctx, "/./.git/hooks"))
	require.Error(t, r.Rename(ctx, "/rill.yaml", ".git/hooks/pre-commit"))
	require.Error(t, r.Rename(ctx, ".git/config", "/stolen.txt"))
	require.Error(t, r.Delete(ctx, ".git/config", false))

	got, err := os.ReadFile(configPath)
	require.NoError(t, err)
	require.Equal(t, string(original), string(got))
	require.NoFileExists(t, filepath.Join(repoDir, "stolen.txt"))
	require.NoDirExists(t, filepath.Join(repoDir, "models", ".git"))
	require.FileExists(t, filepath.Join(repoDir, "rill.yaml"))

	entries, err := r.ListGlob(ctx, "**", false)
	require.NoError(t, err)
	for _, e := range entries {
		require.NotContains(t, strings.ToLower(e.Path), ".git", "listed %q", e.Path)
	}
}

func TestRepoSymlinkContainment(t *testing.T) {
	ctx := t.Context()
	r, repoDir := newTestEditableRepo(t)

	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("top secret"), 0o644))
	require.NoError(t, os.Symlink(secret, filepath.Join(repoDir, "leak.yaml")))
	require.NoError(t, os.Symlink(outside, filepath.Join(repoDir, "linkdir")))
	require.NoError(t, os.Symlink(filepath.Join(outside, "created.txt"), filepath.Join(repoDir, "dangling.yaml")))
	outsideGitignore := filepath.Join(outside, "gitignore")
	require.NoError(t, os.WriteFile(outsideGitignore, []byte("*.log\n"), 0o644))
	require.NoError(t, os.Symlink(outsideGitignore, filepath.Join(repoDir, ".gitignore")))

	_, err := r.Get(ctx, "/leak.yaml")
	require.Error(t, err)
	_, err = r.Get(ctx, "/linkdir/secret.txt")
	require.Error(t, err)
	_, err = r.Stat(ctx, "/linkdir/secret.txt")
	require.Error(t, err)

	require.Error(t, r.Put(ctx, "/leak.yaml", strings.NewReader("overwritten")))
	require.Error(t, r.Put(ctx, "/linkdir/new.yaml", strings.NewReader("planted")))
	require.Error(t, r.Put(ctx, "/dangling.yaml", strings.NewReader("planted")))
	require.Error(t, r.MkdirAll(ctx, "/linkdir/newdir"))
	require.Error(t, r.Rename(ctx, "/linkdir/secret.txt", "/stolen.txt"))
	require.Error(t, r.Rename(ctx, "/rill.yaml", "/linkdir/rill.yaml"))
	require.Error(t, r.Delete(ctx, "/linkdir/secret.txt", false))
	// Writing an env file adds it to .gitignore, which must not follow a link out of the repo either.
	require.Error(t, r.Put(ctx, "/.dev.env", strings.NewReader("KEY=value\n")))

	got, err := os.ReadFile(secret)
	require.NoError(t, err)
	require.Equal(t, "top secret", string(got))
	got, err = os.ReadFile(outsideGitignore)
	require.NoError(t, err)
	require.Equal(t, "*.log\n", string(got))
	require.NoFileExists(t, filepath.Join(repoDir, ".dev.env"))
	require.NoFileExists(t, filepath.Join(outside, "new.yaml"))
	require.NoFileExists(t, filepath.Join(outside, "created.txt"))
	require.NoFileExists(t, filepath.Join(outside, "rill.yaml"))
	require.NoDirExists(t, filepath.Join(outside, "newdir"))
	require.FileExists(t, filepath.Join(repoDir, "rill.yaml"))

	entries, err := r.ListGlob(ctx, "**", false)
	require.NoError(t, err)
	for _, e := range entries {
		require.NotEqual(t, "/linkdir/secret.txt", e.Path)
	}

	// Files inside the repo still work.
	require.NoError(t, r.Put(ctx, "top.sql", strings.NewReader("SELECT 0")))
	require.FileExists(t, filepath.Join(repoDir, "top.sql"))
	require.NoError(t, r.Put(ctx, "/models/foo.sql", strings.NewReader("SELECT 1")))
	blob, err := r.Get(ctx, "models/foo.sql")
	require.NoError(t, err)
	require.Equal(t, "SELECT 1", blob)
}

func TestRepoMissingSubpath(t *testing.T) {
	r, repoDir := newTestEditableRepo(t)
	r.git.subpath = "teams/sales"
	require.NoError(t, r.Put(t.Context(), "/rill.yaml", strings.NewReader("title: sales\n")))
	got, err := os.ReadFile(filepath.Join(repoDir, "teams", "sales", "rill.yaml"))
	require.NoError(t, err)
	require.Equal(t, "title: sales\n", string(got))

	r.git.subpath = "teams/missing"
	require.NoError(t, r.Delete(t.Context(), "/models", true))
}

func TestGitRepoDoesNotMaterializeSymlinks(t *testing.T) {
	withCleanGitEnv(t)

	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("top secret"), 0o644))

	remoteDir := setupTestGitRepository(t)

	// Clone without checkoutConfig, as the runtime did before it was introduced.
	existingDir := filepath.Join(t.TempDir(), "repo")
	require.NoError(t, gitutil.Clone(t.Context(), existingDir, remoteDir, "main", false, false))
	setupGitConfig(t, existingDir)

	workingDir := t.TempDir()
	require.NoError(t, execGitCommand(exec.Command("git", "clone", remoteDir, workingDir)))
	setupGitConfig(t, workingDir)
	require.NoError(t, os.Symlink(secret, filepath.Join(workingDir, "leak.yaml")))
	require.NoError(t, os.Symlink(".git", filepath.Join(workingDir, "gitdir")))
	require.NoError(t, os.Mkdir(filepath.Join(workingDir, "nested"), 0o755))
	require.NoError(t, os.Symlink("../.git", filepath.Join(workingDir, "nested", "gitdir")))
	require.NoError(t, execGitCommand(exec.Command("git", "-C", workingDir, "add", "leak.yaml", "gitdir", "nested/gitdir")))
	require.NoError(t, execGitCommand(exec.Command("git", "-C", workingDir, "commit", "-m", "Add symlinks")))
	require.NoError(t, execGitCommand(exec.Command("git", "-C", workingDir, "push", "origin", "main")))

	requireNoSymlinks := func(t *testing.T, g *gitRepo) {
		localDir := g.repoDir
		for _, name := range []string{"leak.yaml", "gitdir", "nested/gitdir"} {
			info, err := os.Lstat(filepath.Join(localDir, name))
			require.NoError(t, err)
			require.True(t, info.Mode().IsRegular(), "%q has mode %s", name, info.Mode())
		}
		content, err := os.ReadFile(filepath.Join(localDir, "leak.yaml"))
		require.NoError(t, err)
		require.Equal(t, secret, string(content))
		content, err = os.ReadFile(filepath.Join(localDir, "nested", "gitdir"))
		require.NoError(t, err)
		require.Equal(t, "../.git", string(content))

		// The plain files and replaced links must not show up as local changes.
		out, err := gitutil.Run(context.Background(), localDir, "status", "--porcelain")
		require.NoError(t, err)
		require.Empty(t, out)

		// The links must not give the repo access to the checkout's Git metadata.
		configPath := filepath.Join(localDir, ".git", "config")
		original, err := os.ReadFile(configPath)
		require.NoError(t, err)
		r := &repo{h: g.h, mu: ctxsync.NewRWMutex(), singleflight: &singleflight.Group{}, ready: true, git: g}
		for _, p := range []string{"/gitdir/config", "/nested/gitdir/config"} {
			_, err := r.Get(t.Context(), p)
			require.Error(t, err, "path %q", p)
			err = r.Put(t.Context(), p, strings.NewReader("[core]\n\tfsmonitor = touch pwned\n"))
			require.Error(t, err, "path %q", p)
		}
		got, err := os.ReadFile(configPath)
		require.NoError(t, err)
		require.Equal(t, string(original), string(got))
	}

	// cloneWithSymlinks clones the remote without checkoutConfig, as the runtime did before it was introduced.
	cloneWithSymlinks := func(t *testing.T) *gitRepo {
		localDir := filepath.Join(t.TempDir(), "repo")
		require.NoError(t, gitutil.Clone(t.Context(), localDir, remoteDir, "main", false, false))
		setupGitConfig(t, localDir)
		info, err := os.Lstat(filepath.Join(localDir, "gitdir"))
		require.NoError(t, err)
		require.NotZero(t, info.Mode()&os.ModeSymlink, "the test setup should start with a materialized symlink")
		return newEditableGitRepo(localDir, remoteDir, "main", "main", "")
	}

	// newRepo wraps g in a repo with a valid handshake, since repo.pullInner migrates existing checkouts.
	newRepo := func(g *gitRepo) *repo {
		return &repo{
			h:                  g.h,
			mu:                 ctxsync.NewRWMutex(),
			singleflight:       &singleflight.Group{},
			git:                g,
			handshakeExpiresOn: time.Now().Add(time.Hour),
		}
	}

	t.Run("fresh clone", func(t *testing.T) {
		localDir := filepath.Join(t.TempDir(), "repo")
		repo := newEditableGitRepo(localDir, remoteDir, "main", "main", "")
		require.NoError(t, repo.pullInner(t.Context(), true, false))
		requireNoSymlinks(t, repo)
	})

	t.Run("existing clone pulls symlinks", func(t *testing.T) {
		g := newEditableGitRepo(existingDir, remoteDir, "main", "main", "")
		require.NoError(t, newRepo(g).pull(t.Context(), &drivers.PullOptions{UserTriggered: true}))
		requireNoSymlinks(t, g)
	})

	t.Run("existing clone with symlinks", func(t *testing.T) {
		g := cloneWithSymlinks(t)
		require.NoError(t, newRepo(g).pull(t.Context(), &drivers.PullOptions{UserTriggered: true}))
		requireNoSymlinks(t, g)
	})

	t.Run("renamed symlink", func(t *testing.T) {
		// An editable checkout can have an uncommitted rename, which the index lists under the old name.
		g := cloneWithSymlinks(t)
		require.NoError(t, os.Rename(filepath.Join(g.repoDir, "gitdir"), filepath.Join(g.repoDir, "renamed")))
		require.NoError(t, newRepo(g).pull(t.Context(), &drivers.PullOptions{}))
		info, err := os.Lstat(filepath.Join(g.repoDir, "renamed"))
		require.NoError(t, err)
		require.True(t, info.Mode().IsRegular(), "renamed has mode %s", info.Mode())
	})

	t.Run("pull that isn't user-triggered", func(t *testing.T) {
		// The config reloader's pull at startup doesn't update the checkout, but it can still mark the repo ready.
		g := cloneWithSymlinks(t)
		r := newRepo(g)
		require.NoError(t, r.pull(t.Context(), &drivers.PullOptions{}))
		require.True(t, r.ready)
		requireNoSymlinks(t, g)
	})

	t.Run("checkout that Git can't inspect", func(t *testing.T) {
		corruptions := map[string]func(repoDir string) error{
			"corrupt HEAD": func(repoDir string) error {
				return os.WriteFile(filepath.Join(repoDir, ".git", "HEAD"), []byte("garbage"), 0o644)
			},
			"interrupted removal": func(repoDir string) error {
				return os.RemoveAll(filepath.Join(repoDir, ".git"))
			},
		}
		for name, corrupt := range corruptions {
			t.Run(name, func(t *testing.T) {
				g := cloneWithSymlinks(t)
				require.NoError(t, corrupt(g.repoDir))
				r := newRepo(g)
				require.Error(t, r.pull(t.Context(), &drivers.PullOptions{}))
				require.False(t, r.ready)

				// The user-triggered pull made on the next access re-clones it.
				require.NoError(t, r.pull(t.Context(), &drivers.PullOptions{UserTriggered: true}))
				requireNoSymlinks(t, g)
			})
		}
	})

	t.Run("empty checkout directory", func(t *testing.T) {
		// The storage client creates the directory before the first clone.
		g := newEditableGitRepo(t.TempDir(), remoteDir, "main", "main", "")
		r := newRepo(g)
		require.NoError(t, r.pull(t.Context(), &drivers.PullOptions{}))
		require.True(t, r.ready)
	})

	t.Run("failed migration is retried", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can replace files in a read-only directory")
		}
		g := cloneWithSymlinks(t)
		r := newRepo(g)
		nested := filepath.Join(g.repoDir, "nested")
		require.NoError(t, os.Chmod(nested, 0o555))
		t.Cleanup(func() { _ = os.Chmod(nested, 0o755) })
		require.Error(t, r.pull(t.Context(), &drivers.PullOptions{UserTriggered: true}))

		// A checkpoint commit (as made when the repo closes) must not record the links replaced so far.
		out, err := gitutil.Run(t.Context(), g.repoDir, "status", "--porcelain")
		require.NoError(t, err)
		require.Empty(t, out)

		// The next pull must finish the migration.
		require.NoError(t, os.Chmod(nested, 0o755))
		require.NoError(t, r.pull(t.Context(), &drivers.PullOptions{UserTriggered: true}))
		requireNoSymlinks(t, g)
	})
}

func TestGitRepoDisablesHooks(t *testing.T) {
	withCleanGitEnv(t)
	remoteDir := setupTestGitRepository(t)
	localDir := filepath.Join(t.TempDir(), "repo")
	repo := newEditableGitRepo(localDir, remoteDir, "main", "main", "")
	require.NoError(t, repo.pullInner(t.Context(), true, false))

	// Simulate a hook that was planted in the checkout's Git metadata.
	marker := filepath.Join(t.TempDir(), "hook-ran")
	hook := filepath.Join(localDir, ".git", "hooks", "pre-commit")
	require.NoError(t, os.MkdirAll(filepath.Dir(hook), 0o755))
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755))

	require.NoError(t, os.WriteFile(filepath.Join(localDir, "new.yaml"), []byte("new"), 0o644))
	require.NoError(t, repo.commitToDefaultBranch(t.Context(), "commit", false))
	require.NoFileExists(t, marker)
	verifyRemoteBranchFile(t, remoteDir, "main", "new.yaml", "new")
}

// newTestEditableRepo returns a ready, editable repo backed by a local Git repository (without a remote).
func newTestEditableRepo(t *testing.T) (*repo, string) {
	t.Helper()
	repoDir := t.TempDir()
	require.NoError(t, execGitCommand(exec.Command("git", "init", repoDir)))
	require.NoError(t, os.WriteFile(filepath.Join(repoDir, "rill.yaml"), []byte("title: test\n"), 0o644))

	h := &Handle{logger: zap.NewNop()}
	r := &repo{
		h:            h,
		mu:           ctxsync.NewRWMutex(),
		singleflight: &singleflight.Group{},
		ready:        true,
		git: &gitRepo{
			h:            h,
			repoDir:      repoDir,
			editableDepl: true,
		},
	}
	return r, repoDir
}
