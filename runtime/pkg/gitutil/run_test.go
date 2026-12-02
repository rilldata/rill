package gitutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestRunIgnoresRepoFSMonitor checks that Run does not execute an fsmonitor command configured in the repository's own config.
// A repo-local core.fsmonitor command runs on every status, add and diff, so a config that slipped into a checkout must not lead to command execution.
func TestRunIgnoresRepoFSMonitor(t *testing.T) {
	repoDir := setupTestRepository(t)

	marker := filepath.Join(t.TempDir(), "fsmonitor-ran")
	hook := filepath.Join(t.TempDir(), "fsmonitor.sh")
	require.NoError(t, os.WriteFile(hook, fmt.Appendf(nil, "#!/bin/sh\ntouch %q\nexit 1\n", marker), 0o755))
	out, err := exec.Command("git", "-C", repoDir, "config", "core.fsmonitor", hook).CombinedOutput()
	require.NoError(t, err, string(out))

	// Sanity check: a plain git invocation does run the configured command.
	out, err = exec.Command("git", "-C", repoDir, "status", "--porcelain").CombinedOutput()
	require.NoError(t, err, string(out))
	require.FileExists(t, marker)
	require.NoError(t, os.Remove(marker))

	require.NoError(t, os.WriteFile(filepath.Join(repoDir, "new.txt"), []byte("new"), 0o644))

	_, err = Status(t.Context(), repoDir, "", "origin", "")
	require.NoError(t, err)
	_, err = CommitAll(t.Context(), repoDir, "", "commit", Signature{Name: "Test", Email: "test@example.com"})
	require.NoError(t, err)
	_, err = Run(t.Context(), repoDir, "diff", "HEAD~1")
	require.NoError(t, err)
	require.NoFileExists(t, marker)
}

// TestRunIgnoresNestedRepositories checks that git commands don't operate on a nested repository planted in the checkout.
// Status, diff and add otherwise run git inside a nested repository that the parent tracks as a submodule,
// using that repository's own config, which the project controls.
func TestRunIgnoresNestedRepositories(t *testing.T) {
	// Ignore the user's Git config, which could already change how git treats submodules.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repoDir := setupTestRepository(t)
	git := func(dir string, args ...string) {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
	}

	// Plant a nested repository and track it in the parent, as `git add --all` does with an embedded repository.
	sub := filepath.Join(repoDir, "sub")
	git(repoDir, "init", "sub")
	setupGitConfig(t, sub)
	require.NoError(t, os.WriteFile(filepath.Join(sub, ".gitattributes"), []byte("* filter=x\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(sub, "data.txt"), []byte("data"), 0o644))
	git(sub, "add", ".")
	git(sub, "commit", "-m", "nested")
	git(repoDir, "add", "sub")
	git(repoDir, "commit", "-m", "track nested repository")
	remote := t.TempDir()
	git(remote, "init", "--bare")
	git(repoDir, "remote", "add", "origin", remote)
	git(repoDir, "push", "origin", "main")

	// Give the nested repository a clean filter that runs a command.
	marker := filepath.Join(t.TempDir(), "filter-ran")
	filter := filepath.Join(t.TempDir(), "filter.sh")
	require.NoError(t, os.WriteFile(filter, fmt.Appendf(nil, "#!/bin/sh\ntouch %q\ncat\n", marker), 0o755))
	git(sub, "config", "filter.x.clean", filter)

	// requireFilterRuns runs fn after changing the nested file's modification time, so that git inside the nested repository must re-read it through the filter,
	// and checks whether the filter ran.
	mtime := time.Now()
	requireFilterRuns := func(want bool, name string, fn func() error) {
		t.Helper()
		mtime = mtime.Add(time.Minute)
		require.NoError(t, os.Chtimes(filepath.Join(sub, "data.txt"), mtime, mtime))
		require.NoError(t, fn(), name)
		_, err := os.Stat(marker)
		require.Equal(t, want, err == nil, "%s: filter ran = %v", name, err == nil)
		_ = os.Remove(marker)
	}

	// Sanity check: plain git status and add run the nested repository's filter.
	for _, args := range [][]string{{"status", "--porcelain"}, {"add", "--all"}} {
		requireFilterRuns(true, "plain git "+args[0], func() error {
			return exec.Command("git", append([]string{"-C", repoDir}, args...)...).Run()
		})
	}

	requireFilterRuns(false, "Status", func() error {
		_, err := Status(t.Context(), repoDir, "", "origin", "")
		return err
	})
	requireFilterRuns(false, "Run status", func() error {
		_, err := Run(t.Context(), repoDir, "status", "--porcelain")
		return err
	})
	requireFilterRuns(false, "Run diff", func() error {
		_, err := Run(t.Context(), repoDir, "diff", "HEAD")
		return err
	})
	requireFilterRuns(false, "ChangedFiles", func() error {
		_, err := ChangedFiles(t.Context(), repoDir, "", "origin", "")
		return err
	})
	requireFilterRuns(false, "Diff", func() error {
		_, err := Diff(t.Context(), repoDir, "", "origin", "")
		return err
	})
	requireFilterRuns(false, "CommitAll", func() error {
		require.NoError(t, os.WriteFile(filepath.Join(repoDir, "new.txt"), []byte("new"), 0o644))
		_, err := CommitAll(t.Context(), repoDir, "", "commit", Signature{Name: "Test", Email: "test@example.com"})
		return err
	})

	// CommitAll committed the parent's change, and left the nested repository tracked as it was.
	out, err := Run(t.Context(), repoDir, "show", "--name-only", "--format=", "HEAD")
	require.NoError(t, err)
	require.Equal(t, "new.txt", out)

	// The same holds when CommitAll runs in a subdirectory of the repository, as for a project in a monorepo.
	proj := filepath.Join(repoDir, "proj")
	require.NoError(t, os.Mkdir(proj, 0o755))
	requireFilterRuns(false, "CommitAll in a subdirectory", func() error {
		require.NoError(t, os.WriteFile(filepath.Join(proj, "new.txt"), []byte("new"), 0o644))
		_, err := CommitAll(t.Context(), proj, "", "commit", Signature{Name: "Test", Email: "test@example.com"})
		return err
	})
	out, err = Run(t.Context(), repoDir, "show", "--name-only", "--format=", "HEAD")
	require.NoError(t, err)
	require.Equal(t, "proj/new.txt", out)
}

// TestFetchIgnoresNestedRepositories checks that fetching doesn't recurse into a nested repository planted in the checkout.
// By default, git fetches inside a populated submodule whose commit changed in the fetched commits, using the nested repository's own config.
func TestFetchIgnoresNestedRepositories(t *testing.T) {
	// Ignore the user's Git config, which could already change how git treats submodules.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(dir string, args ...string) {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
	}
	revParse := func(dir string) string {
		t.Helper()
		out, err := Run(t.Context(), dir, "rev-parse", "HEAD")
		require.NoError(t, err)
		return out
	}

	// A repository for the nested checkout, with one commit.
	nested := setupTestRepository(t)
	first := revParse(nested)

	// The project's remote, which tracks the nested repository's first commit as a submodule at "sub".
	remote := t.TempDir()
	git(remote, "init", "--bare")
	git(remote, "symbolic-ref", "HEAD", "refs/heads/main")
	work := setupTestRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(work, ".gitmodules"), []byte("[submodule \"sub\"]\n\tpath = sub\n\turl = ssh://example.invalid/r.git\n"), 0o644))
	git(work, "add", ".gitmodules")
	git(work, "update-index", "--add", "--cacheinfo", "160000,"+first+",sub")
	git(work, "commit", "-m", "track sub")
	git(work, "remote", "add", "origin", remote)
	git(work, "push", "origin", "main")

	// The runtime's checkout, with a nested repository planted at "sub" whose config runs a command on fetch.
	local := filepath.Join(t.TempDir(), "local")
	git(filepath.Dir(local), "clone", remote, local)
	git(local, "-c", "protocol.file.allow=always", "clone", nested, "sub")

	marker := filepath.Join(t.TempDir(), "ssh-ran")
	ssh := filepath.Join(t.TempDir(), "ssh.sh")
	require.NoError(t, os.WriteFile(ssh, fmt.Appendf(nil, "#!/bin/sh\ntouch %q\nexit 1\n", marker), 0o755))
	git(filepath.Join(local, "sub"), "remote", "set-url", "origin", "ssh://example.invalid/r.git")
	git(filepath.Join(local, "sub"), "config", "core.sshCommand", ssh)

	// moveSub makes the project move "sub" to a new commit that the nested checkout doesn't have.
	moveSub := func(name string) {
		require.NoError(t, os.WriteFile(filepath.Join(nested, name), []byte(name), 0o644))
		git(nested, "add", name)
		git(nested, "commit", "-m", name)
		git(work, "update-index", "--cacheinfo", "160000,"+revParse(nested)+",sub")
		git(work, "commit", "-m", "move sub to "+name)
		git(work, "push", "origin", "main")
	}

	// Sanity check: a plain fetch recurses into the nested repository and runs its command (and fails, because the command does).
	moveSub("second.txt")
	_ = exec.Command("git", "-C", local, "fetch", "origin", "main").Run()
	require.FileExists(t, marker)
	require.NoError(t, os.Remove(marker))

	moveSub("third.txt")
	err := FetchBranches(t.Context(), local, "main")
	require.NoFileExists(t, marker)
	require.NoError(t, err)
}
