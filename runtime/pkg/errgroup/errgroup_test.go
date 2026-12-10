package errgroup_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/rilldata/rill/runtime/pkg/errgroup"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestGoRecoversPanic(t *testing.T) {
	grp, ctx := errgroup.WithContext(t.Context())
	grp.Go(func() error {
		var s []int
		_ = s[len(s)-1] // index out of range
		return nil
	})
	grp.Go(func() error {
		<-ctx.Done()
		return ctx.Err()
	})

	err := grp.Wait()
	var pe *errgroup.PanicError
	require.ErrorAs(t, err, &pe)
	require.Contains(t, err.Error(), "index out of range")
	require.NotContains(t, err.Error(), "goroutine", "the stack must not leak into the error message")
	require.NotEmpty(t, pe.Stack)
	// The panic cancels the group's context like an error does.
	require.ErrorIs(t, context.Cause(ctx), err)
}

func TestZeroGroup(t *testing.T) {
	var grp errgroup.Group
	require.True(t, grp.TryGo(func() error { panic("boom") }))
	err := grp.Wait()
	var pe *errgroup.PanicError
	require.ErrorAs(t, err, &pe)
	require.Equal(t, "boom", pe.Value)

	var grp2 errgroup.Group
	grp2.SetLimit(1)
	want := errors.New("failed")
	grp2.Go(func() error { return want })
	grp2.Go(func() error { return nil })
	require.ErrorIs(t, grp2.Wait(), want)
}

func TestLogPanic(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	logger := zap.New(core)

	errgroup.LogPanic(logger, "not a panic", errors.New("failed"))
	require.Zero(t, logs.Len())

	var grp errgroup.Group
	grp.Go(func() error { panic("boom") })
	errgroup.LogPanic(logger, "worker panicked", fmt.Errorf("wrapped: %w", grp.Wait()), zap.String("name", "foo"))
	entries := logs.All()
	require.Len(t, entries, 1)
	require.Equal(t, "worker panicked", entries[0].Message)
	fields := entries[0].ContextMap()
	require.Equal(t, "foo", fields["name"])
	require.Equal(t, "boom", fields["panic"])
	require.Contains(t, fields["stack"], "errgroup_test.go")
}
