package admin

import (
	"cmp"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/ctxsync"
	"github.com/rilldata/rill/runtime/pkg/fileutil"
	"github.com/rilldata/rill/runtime/pkg/filewatcher"
	"github.com/rilldata/rill/runtime/pkg/gitutil"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
	"gopkg.in/yaml.v3"
)

const (
	repoPullTimeout       = 10 * time.Minute
	repoCheckpointTimeout = 30 * time.Second
)

// repo implements the drivers.RepoStore interface.
// It does a handshake using GetRepoMeta on the admin service to discover code files (Git, tarball archive, and/or virtual files).
// It then wraps gitRepo, archiveRepo, and/or virtualRepo to provide the actual file access.
//
// For dev deployments that support file editing, it also supports updating files and committing those back.
// This currently only works for gitRepo, look in its implementation for details.
//
// It's external functions are safe for concurrent use, but the underlying gitRepo/archiveRepo/virtualRepo types are not.
//
// Project files are untrusted, so file operations go through an os.Root.
// An os.Root still follows in-root symlinks, including into .git, so checkouts must not contain symlinks (see checkoutConfig).
type repo struct {
	// Handle for the parent driver, providing access to the admin service and storage client.
	h *Handle
	// mu is a read-write mutex for accessing and updating files in the repo. It ensures we don't pull files while they're being read.
	mu ctxsync.RWMutex
	// singleflight is used to deduplicate concurrent calls to pull.
	singleflight *singleflight.Group
	// gitignoreMu serializes updates of .gitignore by concurrent writes of env files, which only hold a read lock on mu.
	gitignoreMu sync.Mutex

	// handshakeExpiresOn is the next time we should refresh the admin handshake, namely to ensure the Git credentials remain valid.
	handshakeExpiresOn time.Time
	// configUpdatedOn tracks the last_updated_on time from the handshake. We use it to find out if the configuration (apart from credentials) has changed.
	configUpdatedOn time.Time
	// configCtx is a context that is valid until a handshake changes the repo configuration (i.e. configUpdatedOn increases).
	configCtx context.Context
	// configCtxCancel is a cancel function for the configCtx.
	configCtxCancel context.CancelFunc
	// ready is true if files are have been pulled successfully.
	// After the first successful pull, it remains true even if the latest pull fails (so pullErr is not nil).
	ready bool
	// pullErr is the last error encountered during pull. It is set to nil when a pull is successful.
	// Even if pullErr is not nil, ready can still be true if a previous pull was successful.
	pullErr error
	// ignorePaths is a list of paths to ignore when listing or accessing files. It's populated by parsing rill.yaml during pull.
	ignorePaths []string
	// git wraps files retrieved from a remote Git repository.
	git *gitRepo
	// archive wraps files retrieved from a remote archive (tarball).
	archive *archiveRepo
	// virtual wraps files that are stored directly in the admin service's virtual_files table in Postgres.
	// It's currently used for alert and reports files, which are not committed to Git or stored in the tarball archive.
	virtual *virtualRepo
}

var _ drivers.RepoStore = (*repo)(nil)

func newRepo(h *Handle) *repo {
	return &repo{
		h:            h,
		mu:           ctxsync.NewRWMutex(),
		singleflight: &singleflight.Group{},
	}
}

// Root implements drivers.RepoStore.
func (r *repo) Root(ctx context.Context) (string, error) {
	err := r.rlockEnsureReady(ctx, false)
	if err != nil {
		return "", err
	}
	defer r.mu.RUnlock()

	// NOTE: Virtual files are not available at the root we return here.
	// This is not a problem for the current use cases, but worth keeping in mind.
	if r.archive != nil {
		return r.archive.root(), nil
	}
	return r.git.root(), nil
}

// ListGlob implements drivers.RepoStore.
func (r *repo) ListGlob(ctx context.Context, glob string, skipDirs bool) ([]drivers.DirEntry, error) {
	err := r.rlockEnsureReady(ctx, false)
	if err != nil {
		return nil, err
	}
	defer r.mu.RUnlock()

	var entries []drivers.DirEntry
	for _, dir := range r.roots() { // Incorporate matches from every underlying file system.
		root, err := os.OpenRoot(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		err = doublestar.GlobWalk(root.FS(), path.Clean(path.Join(".", glob)), func(p string, d fs.DirEntry) error {
			if skipDirs && d.IsDir() {
				return nil
			}
			if len(entries) == drivers.RepoListLimit {
				return drivers.ErrRepoListLimitExceeded
			}
			p = path.Join("/", p) // p is already relative to the root, not absolute
			if drivers.IsIgnored(p, r.ignorePaths) {
				return nil
			}
			entries = append(entries, drivers.DirEntry{
				Path:  p,
				IsDir: d.IsDir(),
			})
			return nil
		})
		root.Close()
		if err != nil {
			return nil, err
		}
	}

	return entries, nil
}

// Get implements drivers.RepoStore.
func (r *repo) Get(ctx context.Context, path string) (string, error) {
	err := r.rlockEnsureReady(ctx, false)
	if err != nil {
		return "", err
	}
	defer r.mu.RUnlock()

	path, err = fileutil.NormalizeRepoPath(path)
	if err != nil {
		return "", err
	}
	if drivers.IsIgnored(path, r.ignorePaths) {
		return "", os.ErrNotExist
	}

	var readErr error
	for _, dir := range r.roots() { // Search in every underlying file system.
		var b []byte
		root, err := os.OpenRoot(dir)
		if err == nil {
			b, err = root.ReadFile(rootRelPath(path))
			root.Close()
		}
		if err != nil {
			// Keep searching if it's a not exist error. Otherwise break and return the error immediately.
			readErr = err
			if !os.IsNotExist(err) {
				break
			}
			continue
		}
		return string(b), nil
	}

	return "", readErr
}

// Hash implements drivers.RepoStore.
func (r *repo) Hash(ctx context.Context, paths []string) (string, error) {
	err := r.rlockEnsureReady(ctx, false)
	if err != nil {
		return "", err
	}
	defer r.mu.RUnlock()

	// NOTE: Virtual files are not supported here.
	// This is not a problem for the current use cases, but worth keeping in mind.
	var dir string
	if r.archive != nil {
		dir = r.archive.root()
	} else {
		dir = r.git.root()
	}
	hasher := md5.New()
	root, err := os.OpenRoot(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return hex.EncodeToString(hasher.Sum(nil)), nil // No files to hash
		}
		return "", err
	}
	defer root.Close()

	for _, path := range paths {
		path, err := fileutil.NormalizeRepoPath(path)
		if err != nil {
			return "", err
		}
		if drivers.IsIgnored(path, r.ignorePaths) {
			continue // Skip if file does not exist
		}
		file, err := root.Open(rootRelPath(path))
		if err != nil {
			if os.IsNotExist(err) {
				continue // Skip if file does not exist
			}
			return "", err
		}
		_, err = io.Copy(hasher, file)
		if err != nil {
			file.Close()
			return "", err
		}
		file.Close()
	}

	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// Stat implements drivers.RepoStore.
func (r *repo) Stat(ctx context.Context, path string) (*drivers.FileInfo, error) {
	err := r.rlockEnsureReady(ctx, false)
	if err != nil {
		return nil, err
	}
	defer r.mu.RUnlock()

	path, err = fileutil.NormalizeRepoPath(path)
	if err != nil {
		return nil, err
	}
	if drivers.IsIgnored(path, r.ignorePaths) {
		return nil, os.ErrNotExist
	}

	var statErr error
	for _, dir := range r.roots() { // Search in every underlying file system.
		var info os.FileInfo
		root, err := os.OpenRoot(dir)
		if err == nil {
			info, err = root.Stat(rootRelPath(path))
			root.Close()
		}
		if err != nil {
			// Keep searching if it's a not exist error. Otherwise break and return the error immediately.
			statErr = err
			if !os.IsNotExist(err) {
				break
			}
			continue
		}
		return &drivers.FileInfo{
			LastUpdated: info.ModTime(),
			IsDir:       info.IsDir(),
		}, nil
	}

	return nil, statErr
}

// Put implements drivers.RepoStore.
func (r *repo) Put(ctx context.Context, path string, reader io.Reader) error {
	err := r.rlockEnsureReady(ctx, false)
	if err != nil {
		return err
	}
	defer r.mu.RUnlock()

	if r.git != nil && !r.git.editable() {
		return fmt.Errorf("repo is not editable")
	}

	path, err = r.normalizeWritePath(path)
	if err != nil {
		return err
	}

	root, err := r.openProjectRoot()
	if err != nil {
		return err
	}
	defer root.Close()

	err = r.gitignoreDotEnv(root, path)
	if err != nil {
		return err
	}

	err = root.MkdirAll(filepath.Dir(rootRelPath(path)), os.ModePerm)
	if err != nil {
		return err
	}

	f, err := root.Create(rootRelPath(path))
	if err != nil {
		return err
	}
	defer f.Close()

	_, err = io.Copy(f, reader)
	if err != nil {
		return err
	}

	return nil
}

// MkdirAll implements drivers.RepoStore.
func (r *repo) MkdirAll(ctx context.Context, path string) error {
	err := r.rlockEnsureReady(ctx, false)
	if err != nil {
		return err
	}
	defer r.mu.RUnlock()

	if r.git != nil && !r.git.editable() {
		return fmt.Errorf("repo is not editable")
	}

	path, err = r.normalizeWritePath(path)
	if err != nil {
		return err
	}

	root, err := r.openProjectRoot()
	if err != nil {
		return err
	}
	defer root.Close()

	return root.MkdirAll(rootRelPath(path), os.ModePerm)
}

// Rename implements drivers.RepoStore.
func (r *repo) Rename(ctx context.Context, fromPath, toPath string) error {
	err := r.rlockEnsureReady(ctx, false)
	if err != nil {
		return err
	}
	defer r.mu.RUnlock()

	if r.git != nil && !r.git.editable() {
		return fmt.Errorf("repo is not editable")
	}

	fromPath, err = r.normalizeWritePath(fromPath)
	if err != nil {
		return err
	}
	toPath, err = r.normalizeWritePath(toPath)
	if err != nil {
		return err
	}

	root, err := os.OpenRoot(r.git.root())
	if err != nil {
		return err
	}
	defer root.Close()

	if _, err := root.Stat(rootRelPath(toPath)); !strings.EqualFold(fromPath, toPath) && err == nil {
		return os.ErrExist
	}

	err = r.gitignoreDotEnv(root, toPath)
	if err != nil {
		return err
	}

	err = root.Rename(rootRelPath(fromPath), rootRelPath(toPath))
	if err != nil {
		return err
	}
	err = root.Chtimes(rootRelPath(toPath), time.Now(), time.Now())
	if err != nil {
		return err
	}

	return nil
}

// Delete implements drivers.RepoStore.
func (r *repo) Delete(ctx context.Context, path string, force bool) error {
	err := r.rlockEnsureReady(ctx, false)
	if err != nil {
		return err
	}
	defer r.mu.RUnlock()

	if r.git != nil && !r.git.editable() {
		return fmt.Errorf("repo is not editable")
	}

	path, err = r.normalizeWritePath(path)
	if err != nil {
		return err
	}

	root, err := os.OpenRoot(r.git.root())
	if err != nil {
		if force && os.IsNotExist(err) {
			return nil // Nothing to delete if this branch doesn't have the project directory
		}
		return err
	}
	defer root.Close()

	if force {
		return root.RemoveAll(rootRelPath(path))
	}
	return root.Remove(rootRelPath(path))
}

// Watch implements drivers.RepoStore.
func (r *repo) Watch(ctx context.Context, cb drivers.WatchCallback) error {
	err := r.rlockEnsureReady(ctx, false)
	if err != nil {
		return err
	}

	// Check and copy config, then release the read lock early.
	// We cannot access mutable fields on repo without holding a read lock, but we also can't hold the read lock forever while the watcher is running.
	// In case the root or ignorePaths change, the watcher will respond to configCtx cancellation ensuring adequate consistency.
	if r.git != nil && !r.git.editable() {
		r.mu.RUnlock()
		return fmt.Errorf("repo is not watchable")
	}
	root := r.git.root()
	ignorePaths := r.ignorePaths
	configCtx := r.configCtx
	r.mu.RUnlock()

	// Derive a context that is also cancelled if the repo config changes (i.e. if r.configCtx is cancelled).
	// This is acceptable because upstream clients are expected to retry watches if they fail.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(configCtx, cancel)
	defer stop()

	// We create a new watcher for each call to Watch.
	// This makes cancellation and handling config changes easier than if we used a single shared watcher with many subscribers.
	// This should be fine performance-wise since we don't expect many concurrent watchers (only the project parser plus up to a handful of concurrent editors).
	w, err := filewatcher.NewWatcher(root, ignorePaths, r.h.logger)
	if err != nil {
		return fmt.Errorf("failed to create file watcher: %w", err)
	}

	return w.Subscribe(ctx, func(events []filewatcher.WatchEvent) {
		if len(events) == 0 {
			return
		}
		watchEvents := make([]drivers.WatchEvent, 0, len(events))
		for _, e := range events {
			watchEvents = append(watchEvents, drivers.WatchEvent{
				Type: e.Type,
				Path: e.RelPath,
				Dir:  e.Dir,
			})
		}
		cb(watchEvents)
	})
}

// ListBranches implements drivers.RepoStore.
func (r *repo) ListBranches(ctx context.Context) ([]string, string, error) {
	return nil, "", drivers.ErrNotImplemented
}

// SwitchBranch implements drivers.RepoStore.
func (r *repo) SwitchBranch(ctx context.Context, branchName string, createIfNotExists, ignoreLocalChanges bool) error {
	return drivers.ErrNotImplemented
}

// ListCommits implements drivers.RepoStore.
func (r *repo) ListCommits(ctx context.Context, fromCommit string, limit int) ([]drivers.Commit, string, error) {
	return nil, "", drivers.ErrNotImplemented
}

// Status implements drivers.RepoStore.
func (r *repo) Status(ctx context.Context, remoteBranch string) (*drivers.RepoStatus, error) {
	err := r.rlockEnsureReady(ctx, true)
	if err != nil {
		return nil, err
	}
	defer r.mu.RUnlock()

	if r.git == nil {
		return &drivers.RepoStatus{}, nil
	}

	currentBranch, err := currentBranch(r.git.repoDir)
	if err != nil {
		return nil, err
	}
	branches := []string{currentBranch}

	// If a remote branch was explicitly requested and it differs from the current branch, fetch it too
	// so that ahead/behind counts in gitutil.Status have an up-to-date remote tracking ref to compare against.
	if remoteBranch != "" && remoteBranch != branches[0] {
		branches = append(branches, remoteBranch)
	}

	err = gitutil.FetchBranches(ctx, r.git.repoDir, branches...)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch branches %q: %w", branches, err)
	}

	// run git status
	st, err := gitutil.Status(ctx, r.git.repoDir, r.git.subpath, "origin", remoteBranch)
	if err != nil {
		return nil, fmt.Errorf("failed to get Git status: %w", err)
	}

	return &drivers.RepoStatus{
		IsGitRepo:     true,
		Branch:        st.Branch,
		RemoteURL:     st.RemoteURL,
		Subpath:       r.git.subpath,
		ManagedRepo:   r.git.managedRepo,
		LocalChanges:  st.LocalChanges,
		LocalCommits:  st.LocalCommits,
		RemoteCommits: st.RemoteCommits,
	}, nil
}

// Diff implements drivers.RepoStore.
func (r *repo) Diff(ctx context.Context, remoteBranch string, includeDiff, fetch bool) (*drivers.RepoDiff, error) {
	err := r.rlockEnsureReady(ctx, true)
	if err != nil {
		return nil, err
	}
	defer r.mu.RUnlock()

	if r.git == nil {
		return &drivers.RepoDiff{}, nil
	}

	if fetch {
		currentBranch, err := currentBranch(r.git.repoDir)
		if err != nil {
			return nil, err
		}
		branches := []string{currentBranch}
		// fetch the requested remote branch too so the comparison ref is up to date.
		if remoteBranch != "" && remoteBranch != branches[0] {
			branches = append(branches, remoteBranch)
		}
		if err := gitutil.FetchBranches(ctx, r.git.repoDir, branches...); err != nil {
			return nil, fmt.Errorf("failed to fetch branches %q: %w", branches, err)
		}
	}

	files, err := gitutil.ChangedFiles(ctx, r.git.repoDir, r.git.subpath, "origin", remoteBranch)
	if err != nil {
		return nil, fmt.Errorf("failed to list changed files: %w", err)
	}

	var diff string
	if includeDiff {
		diff, err = gitutil.Diff(ctx, r.git.repoDir, r.git.subpath, "origin", remoteBranch)
		if err != nil {
			return nil, fmt.Errorf("failed to compute git diff: %w", err)
		}
	}

	return &drivers.RepoDiff{
		IsGitRepo:    true,
		ChangedFiles: repoFileChanges(files),
		Diff:         diff,
	}, nil
}

func (r *repo) Revert(ctx context.Context, remoteBranch string, paths []string) ([]string, error) {
	// Reverting mutates the worktree, so take the write lock (excludes concurrent reads/writes).
	err := r.lockForWrite(ctx)
	if err != nil {
		return nil, err
	}
	defer r.mu.Unlock()

	if r.git == nil {
		return nil, nil
	}
	if !r.git.editable() {
		return nil, fmt.Errorf("repo is not editable")
	}

	// Revert against the already-fetched ref: the caller has just listed the changes (which fetches),
	// so what the user reverts matches what they saw.
	return gitutil.Revert(ctx, r.git.repoDir, r.git.subpath, "origin", remoteBranch, paths)
}

func repoFileChanges(files []gitutil.ChangedFile) []drivers.RepoFileChange {
	if len(files) == 0 {
		return nil
	}
	out := make([]drivers.RepoFileChange, len(files))
	for i, f := range files {
		out[i] = drivers.RepoFileChange{
			Path:    f.Path,
			OldPath: f.OldPath,
			Status:  repoFileStatus(f.Status),
		}
	}
	return out
}

func repoFileStatus(s gitutil.ChangedFileStatus) drivers.RepoFileStatus {
	switch s {
	case gitutil.ChangedFileStatusAdded:
		return drivers.RepoFileStatusAdded
	case gitutil.ChangedFileStatusModified:
		return drivers.RepoFileStatusModified
	case gitutil.ChangedFileStatusDeleted:
		return drivers.RepoFileStatusDeleted
	case gitutil.ChangedFileStatusRenamed:
		return drivers.RepoFileStatusRenamed
	default:
		return drivers.RepoFileStatusUnspecified
	}
}

func (r *repo) Commit(ctx context.Context, message string) (string, error) {
	err := r.lockForWrite(ctx) // no remote operations but still need the write lock
	if err != nil {
		return "", err
	}
	defer r.mu.Unlock()

	if r.git == nil {
		return "", fmt.Errorf("commits are not supported for this repo type")
	}

	if !r.git.editable() {
		return "", fmt.Errorf("repo is not editable")
	}
	return r.git.commitAll(ctx, message)
}

// Pull implements drivers.RepoStore.
func (r *repo) Pull(ctx context.Context, opts *drivers.PullOptions) error {
	return r.pull(ctx, opts)
}

// CommitAndPush implements drivers.RepoStore.
func (r *repo) CommitAndPush(ctx context.Context, message string, force bool) error {
	// NOTE: Not using rlockEnsureReady here because we need to exclude reads while writes are happening.
	err := r.lockForWrite(ctx)
	if err != nil {
		return err
	}
	defer r.mu.Unlock()

	if r.git == nil {
		return fmt.Errorf("commits are not supported for this repo type")
	}

	return r.git.commitToDefaultBranch(ctx, message, force)
}

// RestoreCommit implements drivers.RepoStore.
func (r *repo) RestoreCommit(ctx context.Context, commitSHA string) (string, error) {
	return "", drivers.ErrNotImplemented
}

// MergeToBranch implements drivers.RepoStore.
func (r *repo) MergeToBranch(ctx context.Context, branch string, force bool) error {
	// NOTE: Not using rlockEnsureReady here because we need to exclude reads while writes are happening.
	err := r.lockForWrite(ctx)
	if err != nil {
		return err
	}
	defer r.mu.Unlock()

	if r.git == nil {
		return fmt.Errorf("merges are not supported for this repo type")
	}
	return r.git.mergeToBranch(ctx, branch, force)
}

// CommitHash implements drivers.RepoStore.
func (r *repo) CommitHash(ctx context.Context) (string, error) {
	err := r.rlockEnsureReady(ctx, false)
	if err != nil {
		return "", err
	}
	defer r.mu.RUnlock()

	if r.archive != nil {
		return r.archive.archiveID, nil
	}
	return r.git.commitHash(ctx)
}

// CommitTimestamp implements drivers.RepoStore.
func (r *repo) CommitTimestamp(ctx context.Context) (time.Time, error) {
	err := r.rlockEnsureReady(ctx, false)
	if err != nil {
		return time.Time{}, err
	}
	defer r.mu.RUnlock()

	if r.archive != nil {
		return r.archive.archiveCreatedOn, nil
	}
	return r.git.commitTimestamp(ctx)
}

// close deletes the temporary directories used by the repo.
func (r *repo) close() error {
	if r.configCtx != nil {
		r.configCtxCancel()
	}

	ctx, cancel := context.WithTimeout(context.Background(), repoCheckpointTimeout)
	defer cancel()

	err := r.mu.RLock(ctx)
	if err != nil {
		return fmt.Errorf("close failed: could not acquire read lock: %w", err)
	}
	defer r.mu.RUnlock()

	if r.archive != nil {
		_ = os.RemoveAll(r.archive.tmpDir)
	}

	if r.virtual != nil {
		_ = os.RemoveAll(r.virtual.tmpDir)
	}

	if r.git != nil && r.git.editable() {
		err := r.git.commitToDefaultBranch(ctx, "Checkpoint commit", false)
		if err != nil {
			return fmt.Errorf("close failed: could not commit to edit branch: %w", err)
		}
	}

	return nil
}

// roots returns the actual local file system roots for the underlying repos, including the virtual files.
func (r *repo) roots() []string {
	var roots []string
	if r.virtual != nil {
		roots = append(roots, r.virtual.root())
	}
	if r.archive != nil {
		roots = append(roots, r.archive.root())
	}
	if r.git != nil {
		roots = append(roots, r.git.root())
	}
	return roots
}

// gitignoreDotEnv adds an env file to the project's .gitignore before the file is written.
// Env files hold secrets such as connector credentials,
// and the edit branch is checkpointed with every file that is not ignored (see gitRepo.commitToDefaultBranch).
// The config reloader also ignores the env files it writes, but only after their variables have reached the admin service,
// so without this an env file written by a user (for example by a connector form) could be committed before that, or if it never happens.
// Commits enforce the same for env files that git already tracks or that lost their entry (see gitRepo.commitAll).
// It does nothing for other files. p must be a path normalized with normalizeWritePath, and root the project root.
func (r *repo) gitignoreDotEnv(root *os.Root, p string) error {
	if !isDotEnvFile(p) {
		return nil
	}

	rel := strings.TrimPrefix(p, "/")
	r.gitignoreMu.Lock()
	defer r.gitignoreMu.Unlock()
	_, err := gitutil.EnsureGitignoreHasInRoot(root, rel)
	if err != nil {
		return fmt.Errorf("failed to add %q to .gitignore: %w", rel, err)
	}
	return nil
}

// isDotEnvFile returns true if the path is an env file by the parser's naming rule:
// a file name that starts with "." and ends with ".env", such as .env or .dev.env.
func isDotEnvFile(p string) bool {
	name := path.Base(p)
	return strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".env")
}

// lockForWrite acquires the write lock, ensures the repo is ready, and refreshes the admin handshake.
// Callers should call r.mu.Unlock() when they are done with the write operations.
func (r *repo) lockForWrite(ctx context.Context) error {
	err := r.mu.Lock(ctx)
	if err != nil {
		return err
	}

	if !r.ready {
		r.mu.Unlock()
		if r.pullErr != nil {
			return fmt.Errorf("repo is not ready: %w", r.pullErr)
		}
		return fmt.Errorf("repo is not ready: pull files first")
	}

	// Refresh the handshake to ensure credentials are still valid.
	// Safe to call checkHandshake directly because we hold the write lock.
	err = r.checkHandshake(ctx, false)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	return nil
}

// rlockEnsureReady acquires a read lock after ensuring that the repo is ready (has been pulled successfully).
// If the repo is not pulled, it triggers and waits for a pull. If the pull fails, it returns the error without acquiring the read lock.
// If the repo is already pulled, it returns immediately and does not trigger a fresh pull (that requires an explicit call to Pull).
// If repo is ready and checkHandshake is true, it will also check and refresh the handshake but no pull will be triggered.
func (r *repo) rlockEnsureReady(ctx context.Context, checkHandshake bool) error {
	// Get read lock
	err := r.mu.RLock(ctx)
	if err != nil {
		return err
	}

	// Return with lock held if already pulled.
	if r.ready {
		if !checkHandshake {
			return nil
		}
		// If checkHandshake is true, we want to ensure the handshake is still valid before returning.
		r.mu.RUnlock() // Release read lock because checkHandshakeLocked grabs a write lock.
		err = r.checkHandshakeLocked(ctx, false)
		if err != nil {
			return err
		}
		return r.mu.RLock(ctx) // Re-acquire read lock after the handshake refresh completes.
	}

	// Release read lock and clone (which uses a singleflight)
	r.mu.RUnlock()
	// UserTriggered set to true to make sure the first pull gets the latest code files.
	err = r.pull(ctx, &drivers.PullOptions{UserTriggered: true})
	if err != nil {
		var mergeErr *drivers.MergeFailedError
		if errors.As(err, &mergeErr) { // Don't return error so user gets chance to resolve conflicts
			r.h.logger.Error("clean pull failed, merge conflicts detected", zap.Error(err))
		} else {
			return err
		}
	}

	// We know it's ready now. Take read lock and return.
	return r.mu.RLock(ctx)
}

// pull clones/pulls the repo with the latest code files.
// It is safe for concurrent use and deduplicates concurrent calls (using a singleflight).
func (r *repo) pull(ctx context.Context, opts *drivers.PullOptions) error {
	ctx, span := tracer.Start(ctx, "r.pull")
	defer span.End()

	key := fmt.Sprintf("pull(_, %v, %v, %v)", opts.DiscardChanges, opts.ForceHandshake, opts.UserTriggered)

	ch := r.singleflight.DoChan(key, func() (any, error) {
		// Using context.Background to prevent context cancellation of the first caller to cause other callers to fail.
		ctx, cancel := context.WithTimeout(context.Background(), repoPullTimeout)
		defer cancel()

		// Get a write lock. We want to prevent concurrent reads while we're mutating files.
		err := r.mu.Lock(ctx)
		if err != nil {
			return nil, err
		}
		defer r.mu.Unlock()

		// Do the actual pull.
		err = r.pullInner(ctx, opts)
		r.ready = r.ready || (err == nil) // If a pull previously succeeded, we still consider the repo ready even though the latest pull failed.
		r.pullErr = err
		return nil, r.pullErr
	})

	select {
	case res := <-ch:
		return res.Err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// checkReady returns the current status of the repo.
// If a pull is currently in progress, it waits for it to complete.
// If it returns an error, it may either be the most recent pull error or ctx.Err() from the provided context.
//
// It is safe for concurrent use.
func (r *repo) checkReady(ctx context.Context) (bool, error) {
	err := r.mu.RLock(ctx)
	if err != nil {
		return false, err
	}
	defer r.mu.RUnlock()

	return r.ready, r.pullErr
}

// pullInner implements the actual clone/pull logic.
// Unlike r.pull(), it is NOT safe for concurrent use and expects r.mu to be held with a write lock.
func (r *repo) pullInner(ctx context.Context, opts *drivers.PullOptions) error {
	// Ensure the underlying repos are initialized and have valid credentials.
	err := r.checkHandshake(ctx, opts.ForceHandshake)
	if err != nil {
		return fmt.Errorf("repo handshake failed: %w", err)
	}

	// Migrate checkouts cloned before checkoutConfig; also on no-op pulls, since they mark the repo ready.
	if r.git != nil {
		if isRepoRoot(r.git.repoDir) {
			err = ensureCheckoutConfig(ctx, r.git.repoDir)
			if err != nil {
				return fmt.Errorf("failed to configure checkout: %w", err)
			}
		} else if !opts.UserTriggered {
			// Git can't inspect the checkout, so it can't be migrated; stay unready so the next user-triggered pull re-clones it.
			entries, err := os.ReadDir(r.git.repoDir)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			if len(entries) > 0 {
				return errors.New("existing checkout is not a valid Git repository")
			}
		}
	}

	// Push the pull into the underlying repos. These are created/updated by checkSyncHandshake.
	if r.git != nil && opts.UserTriggered {
		err = r.git.pull(ctx, opts.UserTriggered, opts.DiscardChanges)
		if err != nil {
			return fmt.Errorf("git pull failed: %w", err)
		}
	}
	if r.archive != nil {
		err = r.archive.sync(ctx)
		if err != nil {
			return fmt.Errorf("archive sync failed: %w", err)
		}
	}
	if r.virtual != nil {
		err = r.virtual.sync(ctx)
		if err != nil {
			return fmt.Errorf("virtual sync failed: %w", err)
		}
	}

	// Parse `ignore_paths` from `rill.yaml` without fully parsing the project.
	// This enables us to honor `ignore_paths` closer to the file system level, greatly improving performance.
	// NOTE: Not checking r.virtual for rill.yaml because it'll never be stored there.
	var dir string
	if r.archive != nil {
		dir = r.archive.root()
	} else {
		dir = r.git.root()
	}
	var rawYAML []byte
	root, err := os.OpenRoot(dir)
	if err == nil {
		rawYAML, err = root.ReadFile("rill.yaml")
		root.Close()
	}
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to read rill.yaml: %w", err)
	}
	if rawYAML != nil {
		tmp := &struct {
			IgnorePaths []string `yaml:"ignore_paths"`
		}{}
		err = yaml.Unmarshal(rawYAML, tmp)
		if err == nil {
			if !slices.Equal(r.ignorePaths, tmp.IgnorePaths) {
				r.configChanged()
			}
			r.ignorePaths = tmp.IgnorePaths
		}
	}

	return nil
}

// checkHandshakeLocked calls checkHandshake while holding the write lock
func (r *repo) checkHandshakeLocked(ctx context.Context, force bool) error {
	if err := r.mu.Lock(ctx); err != nil {
		return err
	}
	defer r.mu.Unlock()
	return r.checkHandshake(ctx, force)
}

// checkHandshake checks and possibly renews the repo details handshake with the admin server.
// Unsafe for concurrent use.
func (r *repo) checkHandshake(ctx context.Context, force bool) error {
	// If the handshake is still valid, return early.
	if !r.handshakeExpiresOn.Before(time.Now()) && !force {
		return nil
	}

	// Handshake with the admin service.
	meta, err := r.h.admin.GetRepoMeta(ctx, &adminv1.GetRepoMetaRequest{
		ProjectId: r.h.config.ProjectID,
	})
	if err != nil {
		return fmt.Errorf("failed to get repo meta: %w", err)
	}

	// Setup or refresh credentials for r.git.
	if meta.GitUrl != "" {
		// Normalize too for projects stored before admin did; git needs the canonical form as a pathspec.
		subpath, err := fileutil.NormalizeRepoSubpath(meta.GitSubpath)
		if err != nil {
			return err
		}

		if r.git == nil {
			repoDir, err := r.h.storage.DataDir("git")
			if err != nil {
				return fmt.Errorf("failed to get git data dir: %w", err)
			}
			// Resolve to an absolute path so that `git -C <repoDir>` does not depend on the process working directory.
			repoDir, err = filepath.Abs(repoDir)
			if err != nil {
				return fmt.Errorf("failed to resolve git data dir: %w", err)
			}
			r.git = &gitRepo{
				h:       r.h,
				repoDir: repoDir,
			}
		}

		r.git.remoteURL = meta.GitUrl
		r.git.defaultBranch = meta.GitBranch
		r.git.editableDepl = meta.Editable
		r.git.primaryBranch = meta.PrimaryBranch
		r.git.subpath = subpath
		r.git.managedRepo = meta.ManagedGitRepo

		// The credential token is embedded in the remote URL and rotates on every refresh.
		// If the repo is already cloned, write the refreshed URL to the on-disk `origin` remote so that
		// subsequent git operations (e.g. the fetch in Status) authenticate with the current token rather
		// than the stale one captured at clone time. A fresh clone uses r.git.remoteURL directly.
		if isRepoRoot(r.git.repoDir) {
			if err := setRemoteURL(r.git.repoDir, meta.GitUrl); err != nil {
				return fmt.Errorf("failed to update git remote url: %w", err)
			}
		}
	} else {
		r.git = nil
	}

	// Setup or refresh credentials for r.archive.
	if meta.ArchiveDownloadUrl != "" {
		if r.archive == nil {
			tmpDir, err := r.h.storage.RandomTempDir("archive")
			if err != nil {
				return err
			}

			r.archive = &archiveRepo{
				h:      r.h,
				tmpDir: tmpDir,
			}
		}

		r.archive.archiveDownloadURL = meta.ArchiveDownloadUrl
		r.archive.archiveID = meta.ArchiveId
		r.archive.archiveCreatedOn = meta.ArchiveCreatedOn.AsTime()
	} else {
		r.archive = nil
	}

	// Setup r.virtual on the first call.
	if r.virtual == nil {
		tmpDir, err := r.h.storage.RandomTempDir("virtual")
		if err != nil {
			return err
		}

		r.virtual = &virtualRepo{
			h:      r.h,
			tmpDir: tmpDir,
		}
	}

	if !r.configUpdatedOn.Equal(meta.LastUpdatedOn.AsTime()) {
		r.configChanged()
		r.configUpdatedOn = meta.LastUpdatedOn.AsTime()
	}
	r.handshakeExpiresOn = meta.ExpiresOn.AsTime()
	return nil
}

// configChanged should be called on changes to the repo configuration, such as branch or subpath (but not when the Git credentials, as happens routinely).
// It cancels the current configCtx and creates a new one, which will be used for
// It is not safe for concurrent use and should be called with a write lock is held.
func (r *repo) configChanged() {
	if r.configCtx != nil {
		r.configCtxCancel()
	}
	r.configCtx, r.configCtxCancel = context.WithCancel(context.Background())
}

// normalizeWritePath normalizes a repo path for a write operation and checks that it is not ignored.
func (r *repo) normalizeWritePath(p string) (string, error) {
	np, err := fileutil.NormalizeRepoPath(p)
	if err != nil {
		return "", err
	}
	if drivers.IsIgnored(np, r.ignorePaths) {
		return "", fmt.Errorf("can't write to ignored path %q", p)
	}
	return np, nil
}

// openProjectRoot opens the project directory in the checkout, creating it if the branch doesn't have it yet.
func (r *repo) openProjectRoot() (*os.Root, error) {
	checkout, err := os.OpenRoot(r.git.repoDir)
	if err != nil {
		return nil, err
	}
	defer checkout.Close()
	dir := cmp.Or(filepath.FromSlash(r.git.subpath), ".")
	err = checkout.MkdirAll(dir, os.ModePerm)
	if err != nil {
		return nil, err
	}
	return checkout.OpenRoot(dir)
}

// rootRelPath converts a normalized repo path to a path relative to an os.Root.
func rootRelPath(p string) string {
	if p == "/" {
		return "."
	}
	return filepath.FromSlash(p[1:])
}
