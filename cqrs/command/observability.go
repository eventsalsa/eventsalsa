package command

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

// WithIDGenerator overrides the default uuid.New().String() generator used when minting
// CommandID and missing TraceID values. A nil function returns cqrs.ErrNilIDGenerator.
func WithIDGenerator(fn func() string) ObservabilityOption {
	return func(o *observabilityOptions) error {
		if fn == nil {
			return cqrs.ErrNilIDGenerator
		}
		o.idGen = fn
		return nil
	}
}

// ObservabilityMiddleware stamps a fresh CommandID onto ctx for each command execution,
// preserves or initializes TraceID, and promotes any parent ctx CommandID into CausationID.
//
// Mount ObservabilityMiddleware OUTSIDE RetryMiddleware so retries share the same CommandID.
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
		return func(ctx context.Context, cmd any) error {
			existing, _ := cqrs.ObservabilityFromContext(ctx)

			causationID := existing.CausationID
			if existing.CommandID != "" {
				causationID = existing.CommandID
			}
			traceID := existing.TraceID
			if traceID == "" {
				var idErr error
				traceID, idErr = nextID()
				if idErr != nil {
					return idErr
				}
			}

			commandID, idErr := nextID()
			if idErr != nil {
				return idErr
			}

			childCtx := cqrs.WithObservability(ctx, cqrs.Observability{
				CommandID:   commandID,
				TraceID:     traceID,
				CausationID: causationID,
			})
			return next(childCtx, cmd)
		}
	}, nil
}
