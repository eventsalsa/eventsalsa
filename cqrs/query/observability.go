package query

import (
	"context"
	"uuid"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/internal/cqrsutil"
)

type observabilityOptions struct {
	idGen func() string
}

// ObservabilityOption configures ObservabilityMiddleware.
type ObservabilityOption func(*observabilityOptions) error

// WithIDGenerator overrides the default uuid.New().String() generator used when initializing
// a missing TraceID. A nil function returns cqrs.ErrNilIDGenerator.
func WithIDGenerator(fn func() string) ObservabilityOption {
	return func(o *observabilityOptions) error {
		if fn == nil {
			return cqrs.ErrNilIDGenerator
		}
		o.idGen = fn
		return nil
	}
}

// ObservabilityMiddleware ensures an active TraceID exists on ctx during query execution,
// preserving any incoming TraceID, CommandID, and CausationID without allocating new
// CommandID values.
func ObservabilityMiddleware(opts ...ObservabilityOption) (Middleware, error) {
	cfg := observabilityOptions{
		idGen: func() string { return uuid.New().String() },
	}
	for _, opt := range opts {
		if opt == nil {
			return nil, cqrs.ErrNilOption
		}
		if err := opt(&cfg); err != nil {
			return nil, err
		}
	}

	nextID, err := cqrsutil.NewIDGenerator(cfg.idGen, cqrs.ErrNilIDGenerator, cqrs.ErrEmptyID)
	if err != nil {
		return nil, err
	}

	return func(next UntypedFunc) UntypedFunc {
		return func(ctx context.Context, q any) (any, error) {
			if existing, ok := cqrs.ObservabilityFromContext(ctx); ok && existing.TraceID != "" {
				return next(ctx, q)
			}
			traceID, idErr := nextID()
			if idErr != nil {
				return nil, idErr
			}
			childCtx := cqrs.WithTraceID(ctx, traceID)
			return next(childCtx, q)
		}
	}, nil
}
