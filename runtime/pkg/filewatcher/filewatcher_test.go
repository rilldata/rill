package filewatcher

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestWatch(t *testing.T) {
	dir := t.TempDir()

	// create /tmp directory and ensure watcher does not watch it
	tmpDir := filepath.Join(dir, "tmp")
	err := os.Mkdir(tmpDir, 0777)
	require.NoError(t, err)
	createFile(t, filepath.Join(tmpDir, "file3"))

	w, err := NewWatcher(dir, nil, zap.NewNop())
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch := make(chan WatchEvent, 10)
	go func() {
		err := w.Subscribe(ctx, func(es []WatchEvent) {
			for _, e := range es {
				ch <- e
			}
		})
		require.ErrorIs(t, err, ctx.Err())
	}()

	time.Sleep(time.Second) // Ensure Watcher had time to be initialized

	fullname1 := filepath.Join(dir, "file1")
	createFile(t, fullname1)

	subDirName := filepath.Join(dir, "subdir")
	err = os.Mkdir(subDirName, 0777)
	require.NoError(t, err)

	fullname2 := filepath.Join(subDirName, "file2")
	createFile(t, fullname2)

	time.Sleep(2 * time.Second) // Ensure Watcher picks up events

	err = os.Remove(fullname1)
	require.NoError(t, err)
	err = os.Remove(fullname2)
	require.NoError(t, err)

	time.Sleep(2 * time.Second) // Ensure Watcher picks up events

	// Consume events
	var res []WatchEvent
	done := false
	for !done {
		select {
		case e := <-ch:
			res = append(res, e)
		default:
			done = true
		}
	}
	require.Len(t, res, 5)

	// Split events into two batches and sort (since order of events happening close to each other is not guaranteed)
	var batch1, batch2 []WatchEvent
	for _, e := range res[0:3] {
		batch1 = append(batch1, e)
	}
	for _, e := range res[3:] {
		batch2 = append(batch2, e)
	}
	less := func(a, b WatchEvent) int {
		return strings.Compare(a.RelPath, b.RelPath)
	}

	slices.SortFunc(batch1, less)
	slices.SortFunc(batch2, less)

	require.Equal(t, runtimev1.FileEvent_FILE_EVENT_WRITE, batch1[0].Type)
	require.Equal(t, "/file1", batch1[0].RelPath)

	require.Equal(t, runtimev1.FileEvent_FILE_EVENT_WRITE, batch1[1].Type)
	require.Equal(t, "/subdir", batch1[1].RelPath)
	require.Equal(t, true, batch1[1].Dir)

	require.Equal(t, runtimev1.FileEvent_FILE_EVENT_WRITE, batch1[2].Type)
	require.Equal(t, "/subdir/file2", batch1[2].RelPath)

	require.Equal(t, runtimev1.FileEvent_FILE_EVENT_DELETE, batch2[0].Type)
	require.Equal(t, "/file1", batch2[0].RelPath)

	require.Equal(t, runtimev1.FileEvent_FILE_EVENT_DELETE, batch2[1].Type)
	require.Equal(t, "/subdir/file2", batch2[1].RelPath)

	files := w.watcher.WatchList()
	require.NotContains(t, files, tmpDir)
}

func TestWatchIgnoresGitMetadata(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{".git", filepath.Join("models", ".git")} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, d), 0o777))
	}

	w, err := NewWatcher(dir, nil, zap.NewNop())
	require.NoError(t, err)
	defer w.Close()
	for _, p := range w.watcher.WatchList() {
		require.NotContains(t, p, ".git")
	}

	ch := make(chan WatchEvent, 100)
	go func() {
		_ = w.Subscribe(t.Context(), func(es []WatchEvent) {
			for _, e := range es {
				ch <- e
			}
		})
	}()
	time.Sleep(time.Second) // Ensure Watcher had time to be initialized

	createFile(t, filepath.Join(dir, ".git", "config"))
	createFile(t, filepath.Join(dir, "models", ".git", "config"))
	createFile(t, filepath.Join(dir, ".git-not-metadata"))
	createFile(t, filepath.Join(dir, "models", "foo.sql"))

	var paths []string
	timeout := time.After(5 * time.Second)
	for !slices.Contains(paths, "/models/foo.sql") || !slices.Contains(paths, "/.git-not-metadata") {
		select {
		case e := <-ch:
			paths = append(paths, e.RelPath)
		case <-timeout:
			require.FailNow(t, "timed out waiting for events", "got %v", paths)
		}
	}
	time.Sleep(time.Second) // Give any events for the Git metadata time to arrive
	for len(ch) > 0 {
		paths = append(paths, (<-ch).RelPath)
	}
	for _, p := range paths {
		require.NotContains(t, p, ".git/", "got event for %q", p)
	}
}

func createFile(t *testing.T, fullname string) {
	f, err := os.Create(fullname)
	require.NoError(t, err)
	err = f.Close()
	require.NoError(t, err)
}
