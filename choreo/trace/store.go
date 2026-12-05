package trace

import (
	"context"
	"errors"
	"maps"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/store"
)

type eventStoreConfig struct {
	reader store.StreamReader
}

// EventStoreOption configures WrapEventStore.
type EventStoreOption func(*eventStoreConfig)

// WithStreamReader sets an explicit store.StreamReader delegate when the wrapped EventStore
// does not itself implement store.StreamReader.
func WithStreamReader(reader store.StreamReader) EventStoreOption {
	return func(cfg *eventStoreConfig) {
		cfg.reader = reader
	}
}

// EventStoreWrapper decorates store.EventStore (and delegates store.StreamReader) to record
// persisted domain events onto a choreo.Recorder after Append commits cleanly.
type EventStoreWrapper struct {
	rec    *choreo.Recorder
	inner  store.EventStore
	reader store.StreamReader
	bc     string
}

// WrapEventStore wraps inner to record appended domain facts into rec under bounded context bc
// without mutating domain metadata JSON.
func WrapEventStore(
	rec *choreo.Recorder,
	bc string,
	inner store.EventStore,
	opts ...EventStoreOption,
) *EventStoreWrapper {
	var cfg eventStoreConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	reader := cfg.reader
	if reader == nil {
		if sr, ok := inner.(store.StreamReader); ok {
			reader = sr
		}
	}
	return &EventStoreWrapper{
		rec:    rec,
		bc:     bc,
		inner:  inner,
		reader: reader,
	}
}

// Append delegates to the inner EventStore and, on success, records each persisted event as a
// KindEvent node parented under the invoking command step.
func (w *EventStoreWrapper) Append(
	ctx context.Context,
	tx pgx.Tx,
	expectedVersion store.ExpectedVersion,
	events []store.Event,
) (store.AppendResult, error) {
	if w == nil || w.inner == nil {
		return store.AppendResult{}, errors.New("choreo/trace: wrapped EventStore cannot be nil")
	}

	state, _ := choreo.TraceStateFromContext(ctx)
	obs, _ := cqrs.ObservabilityFromContext(ctx)
	toAppend := fillMissingCausalFields(events, state, obs)

	res, err := w.inner.Append(ctx, tx, expectedVersion, toAppend)
	if err != nil || w.rec == nil {
		return res, err
	}

	bcHandle := w.rec.BoundedContext(w.bc)
	for i := range res.Events {
		pe := &res.Events[i]
		evID := pe.EventID.String()
		parentID, fallbackParentID := w.resolveEventParent(state, obs, pe)
		traceID := resolveEventTraceID(state, obs, pe)

		evCtx := choreo.WithTraceState(ctx, choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: parentID,
			FlowKey:       state.FlowKey,
		})
		bcHandle.RecordStep(evCtx, &choreo.Step{
			StepID:           evID,
			ParentID:         parentID,
			FallbackParentID: fallbackParentID,
			FlowKey:          state.FlowKey,
			Kind:             choreo.KindEvent,
			Name:             pe.EventType,
			Metadata: map[string]any{
				"streamType":    pe.StreamType,
				"streamID":      pe.StreamID,
				"streamVersion": pe.StreamVersion,
				"eventVersion":  pe.EventVersion,
			},
		})
		w.rec.BindTraceState(evtKey(evID), choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: evID,
			FlowKey:       state.FlowKey,
		})
	}
	return res, nil
}

// ReadStream delegates to the wrapped StreamReader (or explicit WithStreamReader).
func (w *EventStoreWrapper) ReadStream(
	ctx context.Context,
	tx pgx.Tx,
	streamType string,
	streamID string,
	fromVersion, toVersion *int64,
) (store.Stream, error) {
	if w == nil || w.reader == nil {
		return store.Stream{}, errors.New("choreo/trace: wrapped EventStore does not implement store.StreamReader")
	}
	return w.reader.ReadStream(ctx, tx, streamType, streamID, fromVersion, toVersion)
}

func (w *EventStoreWrapper) resolveEventParent(
	state choreo.TraceState,
	obs cqrs.Observability,
	pe *store.PersistedEvent,
) (parentID, fallbackParentID string) {
	if pe.CausationID.Valid {
		fallbackParentID = pe.CausationID.String
	}
	if state.CurrentStepID != "" {
		return state.CurrentStepID, fallbackParentID
	}
	if obs.CommandID != "" {
		if stepID, ok := w.rec.LookupCorrelation(cmdKey(obs.CommandID)); ok {
			return stepID, fallbackParentID
		}
	}
	if fallbackParentID != "" {
		if stepID, ok := w.rec.LookupCorrelation(cmdKey(fallbackParentID)); ok {
			return stepID, fallbackParentID
		}
	}
	return fallbackParentID, ""
}

func resolveEventTraceID(state choreo.TraceState, obs cqrs.Observability, pe *store.PersistedEvent) string {
	if state.TraceID != "" {
		return state.TraceID
	}
	if pe.TraceID.Valid && strings.TrimSpace(pe.TraceID.String) != "" {
		return pe.TraceID.String
	}
	return obs.TraceID
}

func fillMissingCausalFields(events []store.Event, state choreo.TraceState, obs cqrs.Observability) []store.Event {
	var copied []store.Event
	traceID := firstNonEmpty(state.TraceID, obs.TraceID)
	causationID := firstNonEmpty(obs.CommandID, state.CurrentStepID, obs.CausationID)
	if traceID == "" && causationID == "" {
		return events
	}
	for i := range events {
		needTrace := !events[i].TraceID.Valid && traceID != ""
		needCausation := !events[i].CausationID.Valid && causationID != ""
		if !needTrace && !needCausation {
			continue
		}
		if copied == nil {
			copied = make([]store.Event, len(events))
			copy(copied, events)
		}
		if needTrace {
			copied[i].TraceID = store.NullString{String: traceID, Valid: true}
		}
		if needCausation {
			copied[i].CausationID = store.NullString{String: causationID, Valid: true}
		}
	}
	if copied != nil {
		return copied
	}
	return events
}

// RecordEventEmission records a domain event step explicitly (useful for state-based persistence
// adapters that do not use store.EventStore) and returns the child context whose CurrentStepID
// points to the emitted event.
func RecordEventEmission(
	ctx context.Context,
	rec *choreo.Recorder,
	bc string,
	eventName string,
	metadata map[string]any,
) context.Context {
	if rec == nil {
		return ctx
	}
	var meta map[string]any
	if len(metadata) > 0 {
		meta = maps.Clone(metadata)
	}
	stepID := uuid.New().String()
	childCtx, _ := rec.BoundedContext(bc).RecordStepCtx(ctx, &choreo.Step{
		StepID:   stepID,
		Kind:     choreo.KindEvent,
		Name:     eventName,
		Metadata: meta,
	})
	if st, ok := choreo.TraceStateFromContext(childCtx); ok {
		rec.BindTraceState(evtKey(stepID), st)
	}
	return childCtx
}

// RunEventEmission records an event emission step around fn and propagates the event TraceState.
func RunEventEmission(
	ctx context.Context,
	rec *choreo.Recorder,
	bc string,
	eventName string,
	metadata map[string]any,
	fn func(context.Context) error,
) error {
	if rec == nil {
		return fn(ctx)
	}
	return rec.BoundedContext(bc).RunInStep(ctx, &choreo.Step{
		Kind:     choreo.KindEvent,
		Name:     eventName,
		Metadata: metadata,
	}, fn)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
