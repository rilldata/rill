// Package errgroup is a drop-in replacement for golang.org/x/sync/errgroup
// that recovers a panic in a goroutine started with Go or TryGo and returns it from Wait as a *PanicError.
//
// Use it for goroutines that serve a request or a reconcile.
// Middleware only recovers panics in the goroutine that runs the handler,
// and an unrecovered panic in any other goroutine crashes the runtime process and every project it serves.
package errgroup

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"

	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
)

// Group is like errgroup.Group, but it recovers panics in the goroutines it starts.
// A zero Group is valid, has no limit on the number of active goroutines, and does not cancel on error.
type Group struct {
	init sync.Once
	grp  *errgroup.Group
}

// WithContext returns a new Group and an associated Context derived from ctx, like errgroup.WithContext.
func WithContext(ctx context.Context) (*Group, context.Context) {
	grp, ctx := errgroup.WithContext(ctx)
	return &Group{grp: grp}, ctx
}

// Go calls f in a new goroutine, like errgroup.Group.Go.
// If f panics, the panic counts as the error f returned.
func (g *Group) Go(f func() error) {
	g.group().Go(recoverPanic(f))
}

// TryGo calls f in a new goroutine if the group is below its limit, like errgroup.Group.TryGo.
// If f panics, the panic counts as the error f returned.
func (g *Group) TryGo(f func() error) bool {
	return g.group().TryGo(recoverPanic(f))
}

// SetLimit limits the number of active goroutines in the group, like errgroup.Group.SetLimit.
func (g *Group) SetLimit(n int) {
	g.group().SetLimit(n)
}

// Wait blocks until all goroutines started with Go have returned, then returns the first error (or recovered panic) among them.
func (g *Group) Wait() error {
	return g.group().Wait()
}

func (g *Group) group() *errgroup.Group {
	g.init.Do(func() {
		if g.grp == nil {
			g.grp = &errgroup.Group{}
		}
	})
	return g.grp
}

// PanicError is the error for a panic recovered from a goroutine in a Group.
// Its message holds only the panic value, since errors can reach clients;
// the stack is kept for callers that log it.
type PanicError struct {
	Value any
	Stack []byte
}

// Error implements error.
func (e *PanicError) Error() string {
	return fmt.Sprintf("panic: %v", e.Value)
}

// LogPanic logs err with its stack if it is a *PanicError, and does nothing otherwise.
// Call it with the error from Wait, since the error's message leaves out the stack.
func LogPanic(logger *zap.Logger, msg string, err error, fields ...zap.Field) {
	var pe *PanicError
	if logger == nil || !errors.As(err, &pe) {
		return
	}
	fields = append(fields, zap.Any("panic", pe.Value), zap.ByteString("stack", pe.Stack))
	logger.Error(msg, fields...)
}

// recoverPanic wraps f so a panic in it is returned as a *PanicError.
func recoverPanic(f func() error) func() error {
	return func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = &PanicError{Value: r, Stack: debug.Stack()}
			}
		}()
		return f()
	}
}
