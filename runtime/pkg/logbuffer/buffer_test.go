package logbuffer

import (
	"context"
	"sync"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
)

func TestBufferGetLogs(t *testing.T) {
	b := NewBuffer(10, 4096)
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	require.NoError(t, b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_DEBUG, t0, "debug", "{}"))
	require.NoError(t, b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_INFO, t0.Add(time.Second), "info-1", "{}"))
	require.NoError(t, b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_WARN, t0.Add(2*time.Second), "warn-1", "{}"))
	require.NoError(t, b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_ERROR, t0.Add(3*time.Second), "error-1", "{}"))

	asc := b.GetLogs(true, -1, runtimev1.LogLevel_LOG_LEVEL_INFO)
	require.Len(t, asc, 3)
	require.Equal(t, []string{"info-1", "warn-1", "error-1"}, []string{asc[0].Message, asc[1].Message, asc[2].Message})

	desc := b.GetLogs(false, 2, runtimev1.LogLevel_LOG_LEVEL_INFO)
	require.Len(t, desc, 2)
	require.Equal(t, []string{"error-1", "warn-1"}, []string{desc[0].Message, desc[1].Message})
}

// TestBufferWatchLogs verifies that a slow watcher receives every entry at or above its level,
// even when lower-level entries arrive in a burst while it is busy.
func TestBufferWatchLogs(t *testing.T) {
	b := NewBuffer(1000, 1024*1024)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var got []string
	inCallback := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)

	go func() {
		var once sync.Once
		done <- b.WatchLogs(ctx, func(item *runtimev1.Log) {
			once.Do(func() {
				close(inCallback)
				<-release
			})
			mu.Lock()
			got = append(got, item.Message)
			mu.Unlock()
		}, runtimev1.LogLevel_LOG_LEVEL_WARN)
	}()

	require.Eventually(t, func() bool {
		b.mu.RLock()
		defer b.mu.RUnlock()
		return len(b.clients) == 1
	}, 2*time.Second, 5*time.Millisecond)

	require.NoError(t, b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_WARN, time.Now(), "first", "{}"))
	select {
	case <-inCallback:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("watcher was not woken")
	}

	addDone := make(chan struct{})
	go func() {
		for i := 0; i < 500; i++ {
			_ = b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_DEBUG, time.Now(), "ignored", "{}")
		}
		_ = b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_WARN, time.Now(), "warn-msg", "{}")
		_ = b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_ERROR, time.Now(), "err-msg", "{}")
		close(addDone)
	}()

	select {
	case <-addDone:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("AddEntry blocked on a slow watcher")
	}
	close(release)

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == 3
	}, 2*time.Second, 5*time.Millisecond)

	mu.Lock()
	require.Equal(t, []string{"first", "warn-msg", "err-msg"}, got)
	mu.Unlock()

	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("WatchLogs did not exit after context cancellation")
	}
}

// TestBufferWatchLogsOverflow verifies that a watcher which falls behind enough
// for matching entries to be evicted gets ErrWatchLogsOverflow instead of silently skipping them.
func TestBufferWatchLogsOverflow(t *testing.T) {
	b := NewBuffer(4, 1024*1024)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	inCallback := make(chan struct{})
	release := make(chan struct{})
	watchDone := make(chan error, 1)

	go func() {
		var once sync.Once
		watchDone <- b.WatchLogs(ctx, func(item *runtimev1.Log) {
			once.Do(func() {
				close(inCallback)
				<-release
			})
		}, runtimev1.LogLevel_LOG_LEVEL_INFO)
	}()

	require.Eventually(t, func() bool {
		b.mu.RLock()
		defer b.mu.RUnlock()
		return len(b.clients) == 1
	}, 2*time.Second, 5*time.Millisecond)

	// Block the watcher inside the first callback so its seen cursor stays at 1.
	require.NoError(t, b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_INFO, time.Now(), "first", "{}"))
	select {
	case <-inCallback:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("watcher was not woken")
	}

	// Overflow the 4-entry buffer with matching entries while the watcher is stuck.
	for i := 0; i < 10; i++ {
		require.NoError(t, b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_INFO, time.Now(), "burst", "{}"))
	}

	close(release)

	select {
	case err := <-watchDone:
		require.ErrorIs(t, err, ErrWatchLogsOverflow)
	case <-time.After(2 * time.Second):
		t.Fatal("WatchLogs did not return overflow error")
	}
}

// TestBufferWatchLogsIgnoresBelowLevelOverflow verifies that evicted entries below
// the watcher's level do not trigger ErrWatchLogsOverflow.
func TestBufferWatchLogsIgnoresBelowLevelOverflow(t *testing.T) {
	b := NewBuffer(4, 1024*1024)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	inCallback := make(chan struct{})
	release := make(chan struct{})
	watchDone := make(chan error, 1)
	var got []string
	var mu sync.Mutex

	go func() {
		var once sync.Once
		watchDone <- b.WatchLogs(ctx, func(item *runtimev1.Log) {
			once.Do(func() {
				close(inCallback)
				<-release
			})
			mu.Lock()
			got = append(got, item.Message)
			mu.Unlock()
		}, runtimev1.LogLevel_LOG_LEVEL_ERROR)
	}()

	require.Eventually(t, func() bool {
		b.mu.RLock()
		defer b.mu.RUnlock()
		return len(b.clients) == 1
	}, 2*time.Second, 5*time.Millisecond)

	// First callback is an ERROR so the watcher blocks with seen=1.
	require.NoError(t, b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_ERROR, time.Now(), "first", "{}"))
	select {
	case <-inCallback:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("watcher was not woken")
	}

	// Overflow the buffer entirely with DEBUG entries, none of which match ERROR.
	for i := 0; i < 10; i++ {
		require.NoError(t, b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_DEBUG, time.Now(), "debug", "{}"))
	}

	// A matching ERROR still gets delivered after the burst.
	require.NoError(t, b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_ERROR, time.Now(), "err-msg", "{}"))
	close(release)

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == 2
	}, 2*time.Second, 5*time.Millisecond)

	cancel()
	select {
	case err := <-watchDone:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("WatchLogs did not exit after context cancellation")
	}
}

// TestBufferWatchLogsCancelDoesNotDeadlockAddEntry verifies that cancelling a watcher while AddEntry is broadcasting
// does not deadlock b.mu or block later AddEntry and GetLogs calls.
func TestBufferWatchLogsCancelDoesNotDeadlockAddEntry(t *testing.T) {
	b := NewBuffer(100, 64*1024)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	inCallback := make(chan struct{})
	releaseCallback := make(chan struct{})
	watchDone := make(chan error, 1)

	go func() {
		var once sync.Once
		watchDone <- b.WatchLogs(ctx, func(item *runtimev1.Log) {
			once.Do(func() {
				close(inCallback)
				<-releaseCallback
			})
		}, runtimev1.LogLevel_LOG_LEVEL_INFO)
	}()

	require.Eventually(t, func() bool {
		b.mu.RLock()
		n := len(b.clients)
		b.mu.RUnlock()
		return n == 1
	}, 2*time.Second, 5*time.Millisecond)

	// Trigger the first callback so WatchLogs is blocked inside fn.
	require.NoError(t, b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_INFO, time.Now(), "first", "{}"))
	select {
	case <-inCallback:
	case <-time.After(2 * time.Second):
		close(releaseCallback)
		t.Fatal("watcher was not woken")
	}

	// Cancel WatchLogs while it is still inside fn, then send more entries.
	// A blocking send under b.mu would deadlock with removeClient waiting for b.mu.
	cancel()

	addDone := make(chan struct{})
	go func() {
		for i := 0; i < 256; i++ {
			_ = b.AddEntry(runtimev1.LogLevel_LOG_LEVEL_INFO, time.Now(), "burst", "{}")
		}
		close(addDone)
	}()

	select {
	case <-addDone:
	case <-time.After(2 * time.Second):
		close(releaseCallback)
		t.Fatal("AddEntry deadlocked while WatchLogs subscriber was blocked/cancelled")
	}

	close(releaseCallback)

	select {
	case err := <-watchDone:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("WatchLogs did not exit after context cancellation")
	}

	// Buffer remains usable after subscriber removal.
	require.NotEmpty(t, b.GetLogs(true, 10, runtimev1.LogLevel_LOG_LEVEL_INFO))
}
