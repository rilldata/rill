package logbuffer

import (
	"context"
	"sync"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/pkg/bufferutil"
	"golang.org/x/exp/slices"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Buffer struct {
	// clients are wake channels of size 1; watchers read new entries from messages.
	clients  map[chan struct{}]struct{}
	mu       sync.RWMutex
	messages *bufferutil.BoundedCircularBuffer[*runtimev1.Log]
	// seq counts entries ever added; watchers use it as a cursor into messages.
	seq uint64
}

type LogCallback func(item *runtimev1.Log)

func NewBuffer(maxMessageCount int, maxBufferSize int64) *Buffer {
	return &Buffer{
		clients:  make(map[chan struct{}]struct{}),
		mu:       sync.RWMutex{},
		messages: bufferutil.NewBoundedCircularBuffer[*runtimev1.Log](maxMessageCount, maxBufferSize),
	}
}

func (b *Buffer) AddEntry(lvl runtimev1.LogLevel, t time.Time, msg, payload string) error {
	message := &runtimev1.Log{
		Level:       lvl,
		Time:        timestamppb.New(t),
		Message:     msg,
		JsonPayload: payload,
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.messages.Push(bufferutil.Item[*runtimev1.Log]{
		Value: message,
		Size:  len(payload) + len(msg) + 8 + 12, // enum size (assuming upper bound for 64 bits system) + proto Timestamp size
	})

	b.seq++

	// Non-blocking: a pending wake already covers this entry.
	for client := range b.clients {
		select {
		case client <- struct{}{}:
		default:
		}
	}
	return nil
}

func (b *Buffer) WatchLogs(ctx context.Context, fn LogCallback, minLvl runtimev1.LogLevel) error {
	wake := make(chan struct{}, 1)
	b.mu.Lock()
	b.clients[wake] = struct{}{}
	seen := b.seq
	b.mu.Unlock()
	defer b.removeClient(wake)

	for {
		select {
		case <-wake:
		case <-ctx.Done():
			return ctx.Err()
		}

		// Entries evicted from messages before we read them are skipped.
		var batch []*runtimev1.Log
		b.mu.RLock()
		b.messages.Iterate(func(item bufferutil.Item[*runtimev1.Log]) {
			if item.Value.Level >= minLvl {
				batch = append(batch, item.Value)
			}
		}, min(int(b.seq-seen), b.messages.Count()))
		seen = b.seq
		b.mu.RUnlock()

		// Call fn outside the lock so a slow watcher never blocks AddEntry.
		for _, l := range batch {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fn(l)
		}
	}
}

func (b *Buffer) GetLogs(asc bool, limit int, minLvl runtimev1.LogLevel) []*runtimev1.Log {
	b.mu.RLock()
	defer b.mu.RUnlock()

	if limit < 0 {
		limit = b.messages.Count()
	}
	limit = min(limit, b.messages.Count())
	if limit == 0 {
		// The iteration below fills logs from index limit-1, so it must not run for an empty result.
		return []*runtimev1.Log{}
	}

	logs := make([]*runtimev1.Log, limit)

	// always reverse iterate since we don't know how many logs will be skipped
	// so keep on going util we have enough logs. If we start from the beginning
	// we might iterate through entire buffer in worst case.
	b.messages.ReverseIterateUntil(func(item bufferutil.Item[*runtimev1.Log]) bool {
		if item.Value.Level < minLvl {
			// skip items having lower level than minLvl
			return true
		}
		// since default is asc=true fill the logs from the end so that we don't have to reverse it later
		logs[limit-1] = item.Value
		limit--
		return limit > 0
	})

	// truncate the logs from starting if it's not full in case some logs were skipped
	if limit > 0 {
		logs = logs[limit:]
	}

	if !asc {
		// this is a rare case, only when the user has specified asc=false
		// reverse the logs
		slices.Reverse(logs)
	}

	return logs
}

func (b *Buffer) removeClient(client chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.clients, client)
}
