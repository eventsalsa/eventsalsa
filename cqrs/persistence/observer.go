package persistence

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// AdapterObserver receives read-only lifecycle notifications around an Adapter execution
// without exposing direct Adapter execution outside NewCommandHandler.
//
// All callbacks are optional, though at least one callback must be non-nil.
type AdapterObserver[S any, E any] struct {
	// BeforeExec runs before the underlying adapter executes with the caller context and
	// target ID. It may return a derived context that is forwarded to the underlying
	// adapter, AfterDecide, and AfterExec. Returning nil fails the invocation with
	// ErrNilContext.
	BeforeExec func(ctx context.Context, id string) context.Context

	// AfterDecide runs after each successful decide invocation with a shallow-cloned slice
	// of the emitted events (including empty slices for zero-event no-op decisions,
	// allowing observers to reset state across internal retries). Element reassignment or
	// append cannot affect persisted events, though reference fields inside E remain
	// shared. Returning a non-nil error aborts persistence and is forwarded to AfterExec
	// and the caller.
	AfterDecide func(ctx context.Context, id string, events []E) error

	// AfterExec runs when the underlying adapter finishes. On normal completion it receives
	// the execution error (or nil); on panic it receives a formatted error describing the
	// panic before the original value is re-panicked; on abnormal goroutine termination
	// (such as runtime.Goexit) it receives an error describing the abnormal exit.
	AfterExec func(ctx context.Context, id string, err error)
}

// ObserveAdapter wraps adapter with read-only lifecycle callbacks while keeping the
// returned Adapter[S, E] opaque so command execution stays routed through
// NewCommandHandler and command.Bus.
//
// When observers are stacked (outer wrapping inner), callbacks execute in order:
// outer.BeforeExec, inner.BeforeExec, outer.AfterDecide, inner.AfterDecide,
// inner.AfterExec, outer.AfterExec.
//
// ObserveAdapter returns adapter.err if adapter was constructed with an error,
// ErrNilAdapter if adapter is the zero value, or ErrNilObserver if all callbacks on obs
// are nil.
func ObserveAdapter[S any, E any](adapter Adapter[S, E], obs AdapterObserver[S, E]) (Adapter[S, E], error) {
	if adapter.err != nil {
		return Adapter[S, E]{}, adapter.err
	}
	if adapter.exec == nil {
		return Adapter[S, E]{}, ErrNilAdapter
	}
	if obs.BeforeExec == nil && obs.AfterDecide == nil && obs.AfterExec == nil {
		return Adapter[S, E]{}, ErrNilObserver
	}

	return Adapter[S, E]{
		exec: func(ctx context.Context, id string, decideFn func(state S) ([]E, error)) error {
			if ctx == nil {
				return ErrNilContext
			}

			execCtx := ctx
			if obs.BeforeExec != nil {
				execCtx = obs.BeforeExec(ctx, id)
				if execCtx == nil {
					return ErrNilContext
				}
			}

			wrappedDecide := decideFn
			if obs.AfterDecide != nil {
				wrappedDecide = func(state S) ([]E, error) {
					events, err := decideFn(state)
					if err != nil {
						return nil, err
					}
					if err := obs.AfterDecide(execCtx, id, slices.Clone(events)); err != nil {
						return nil, err
					}
					return events, nil
				}
			}

			var (
				execErr   error
				completed bool
			)
			if obs.AfterExec != nil {
				defer func() {
					if r := recover(); r != nil {
						obs.AfterExec(execCtx, id, fmt.Errorf("persistence: adapter panicked: %v", r))
						panic(r)
					}
					if !completed {
						obs.AfterExec(execCtx, id, errors.New("persistence: adapter terminated abnormally"))
						return
					}
					obs.AfterExec(execCtx, id, execErr)
				}()
			}

			execErr = adapter.exec(execCtx, id, wrappedDecide)
			completed = true
			return execErr
		},
	}, nil
}
