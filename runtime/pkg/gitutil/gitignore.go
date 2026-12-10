package gitutil

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/rilldata/rill/runtime/drivers"
)

// EnsureGitignoreHas ensures the given path is listed in .gitignore.
// Returns true if .gitignore was modified.
func EnsureGitignoreHas(ctx context.Context, repo drivers.RepoStore, path string) (bool, error) {
	gitignore, _ := repo.Get(ctx, ".gitignore")

	gitignore, ok := addGitignoreEntry(gitignore, path)
	if !ok {
		return false, nil
	}

	err := repo.Put(ctx, ".gitignore", strings.NewReader(gitignore))
	if err != nil {
		return false, err
	}

	return true, nil
}

// EnsureGitignoreHasInRoot ensures the given path is listed in the .gitignore file at the top of root.
// It is for code that can't go through a drivers.RepoStore, such as the implementation of a repo store's own writes.
// Returns true if .gitignore was modified.
func EnsureGitignoreHasInRoot(root *os.Root, path string) (bool, error) {
	gitignore, err := root.ReadFile(".gitignore")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}

	updated, ok := addGitignoreEntry(string(gitignore), path)
	if !ok {
		return false, nil
	}

	err = root.WriteFile(".gitignore", []byte(updated), 0o644)
	if err != nil {
		return false, err
	}

	return true, nil
}

// addGitignoreEntry returns the .gitignore contents with the path appended on a new line.
// It returns false if a line already lists the path.
func addGitignoreEntry(gitignore, path string) (string, bool) {
	for _, line := range strings.Split(gitignore, "\n") {
		if strings.TrimSpace(line) == path {
			return gitignore, false
		}
	}

	if gitignore != "" && !strings.HasSuffix(gitignore, "\n") {
		gitignore += "\n"
	}
	return gitignore + path + "\n", true
}
