package postgres

import (
	"context"
	"uuid"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/store"
)

// ContextWithEventCausation returns a child context carrying trace and causal identity
// from pe so downstream command dispatches (for example from eventsalsa.dev/consumer
// handlers) re-enter pe's causal chain cleanly.
//
// It requires a non-nil ctx (returning persistence.ErrNilContext otherwise) and a non-nil
// pe.EventID (returning ErrNilEventID otherwise). It sets TraceID from pe.TraceID when
// valid and non-empty (preserving ctx's existing TraceID otherwise), sets CausationID to
// pe.EventID.String(), and clears any prior CommandID on ctx so
// command.ObservabilityMiddleware promotes pe.EventID directly into the downstream
// command's CausationID.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func ContextWithEventCausation(ctx context.Context, pe store.PersistedEvent) (context.Context, error) {
	if ctx == nil {
		return nil, persistence.ErrNilContext
	}
	if pe.EventID == uuid.Nil() {
		return nil, ErrNilEventID
	}

	existing, _ := cqrs.ObservabilityFromContext(ctx)

	traceID := existing.TraceID
	if pe.TraceID.Valid && pe.TraceID.String != "" {
		traceID = pe.TraceID.String
	}

	return cqrs.WithObservability(ctx, cqrs.Observability{
		TraceID:     traceID,
		CausationID: pe.EventID.String(),
	}), nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
