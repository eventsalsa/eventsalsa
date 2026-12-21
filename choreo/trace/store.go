package trace

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync"
	"time"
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

type eventEmissionConfig struct {
	stepID string
}

// EventEmissionOption configures RecordEventEmission and TxBuffer.RecordEventEmission.
type EventEmissionOption func(*eventEmissionConfig)

// WithEventStepID sets a caller-chosen step ID for an emitted domain event.
// Surrounding whitespace is trimmed, and blank values are ignored so UUID fallback remains default.
func WithEventStepID(stepID string) EventEmissionOption {
	return func(cfg *eventEmissionConfig) {
		if trimmed := strings.TrimSpace(stepID); trimmed != "" {
			cfg.stepID = trimmed
		}
	}
}

func resolveEventEmissionMeta(
	ctx context.Context,
	eventName string,
	metadata map[string]any,
	opts ...EventEmissionOption,
) (*choreo.Step, choreo.TraceState) {
	var cfg eventEmissionConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	state, _ := choreo.TraceStateFromContext(ctx)
	stepID := cfg.stepID
	if stepID == "" {
		stepID = uuid.New().String()
	}
	traceID := state.TraceID
	if traceID == "" {
		traceID = uuid.New().String()
	}
	var meta map[string]any
	if len(metadata) > 0 {
		meta = maps.Clone(metadata)
	}
	step := &choreo.Step{
		StepID:   stepID,
		ParentID: state.CurrentStepID,
		FlowKey:  state.FlowKey,
		Kind:     choreo.KindEvent,
		Name:     eventName,
		Metadata: meta,
	}
	childState := choreo.TraceState{
		TraceID:       traceID,
		CurrentStepID: stepID,
		FlowKey:       state.FlowKey,
	}
	return step, childState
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
	opts ...EventEmissionOption,
) context.Context {
	if rec == nil {
		return ctx
	}
	step, childState := resolveEventEmissionMeta(ctx, eventName, metadata, opts...)
	evCtx := choreo.WithTraceState(ctx, choreo.TraceState{
		TraceID:       childState.TraceID,
		CurrentStepID: step.ParentID,
		FlowKey:       step.FlowKey,
	})
	childCtx, _ := rec.BoundedContext(bc).RecordStepCtx(evCtx, step)
	if st, ok := choreo.TraceStateFromContext(childCtx); ok {
		rec.BindTraceState(evtKey(step.StepID), st)
	}
	return childCtx
}

type bufferedStep struct {
	step      *choreo.Step
	traceID   string
	bindEvent bool
}

// TxBuffer defers recording state-based event emission and projection update spans until a
// surrounding database transaction commits, while still returning event TraceState immediately
// so test wrappers can embed it in outbox metadata or chain dependent projection updates.
// TxBuffer is strictly test-side scaffolding for integration_test/ wrappers around existing
// bootstrap-injected persistence.Adapter or outbox ports; never pass TxBuffer into production
// packages or add test-only commit hooks or TxRunner interfaces to internal/ to attach it.
// TxBuffer is safe for concurrent use.
type TxBuffer struct {
	rec     *choreo.Recorder
	bc      string
	pending []bufferedStep
	mu      sync.Mutex
}

// NewTxBuffer constructs a transaction-scoped trace buffer targeting rec and bounded context bc.
// If rec is nil, all buffer methods are safe no-ops.
func NewTxBuffer(rec *choreo.Recorder, bc string) *TxBuffer {
	return &TxBuffer{
		rec: rec,
		bc:  bc,
	}
}

// RecordEventEmission buffers a KindEvent step without writing to rec or binding trace state
// until Commit is called, returning a child context carrying the event's TraceState.
func (b *TxBuffer) RecordEventEmission(
	ctx context.Context,
	eventName string,
	metadata map[string]any,
	opts ...EventEmissionOption,
) context.Context {
	if b == nil || b.rec == nil {
		return ctx
	}
	step, childState := resolveEventEmissionMeta(ctx, eventName, metadata, opts...)
	step.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	b.mu.Lock()
	b.pending = append(b.pending, bufferedStep{
		traceID:   childState.TraceID,
		step:      step,
		bindEvent: true,
	})
	b.mu.Unlock()
	return choreo.WithTraceState(ctx, childState)
}

// RecordProjectionUpdate buffers a KindProjection step beneath ctx's current causal step without
// writing to rec until Commit is called.
func (b *TxBuffer) RecordProjectionUpdate(ctx context.Context, step ProjectionStep) {
	if b == nil || b.rec == nil {
		return
	}
	state, _ := choreo.TraceStateFromContext(ctx)
	built := buildProjectionStep(step)
	built.ParentID = state.CurrentStepID
	built.FlowKey = state.FlowKey
	built.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	b.mu.Lock()
	b.pending = append(b.pending, bufferedStep{
		traceID: state.TraceID,
		step:    built,
	})
	b.mu.Unlock()
}

// Commit atomically drains all buffered steps and writes them to the underlying recorder in order,
// binding event trace state for each emitted event step. Calling Commit on a nil buffer, a buffer
// with a nil recorder, or an already-committed/empty buffer is a safe no-op.
func (b *TxBuffer) Commit() {
	if b == nil || b.rec == nil {
		return
	}
	b.mu.Lock()
	if len(b.pending) == 0 {
		b.mu.Unlock()
		return
	}
	pending := b.pending
	b.pending = nil
	b.mu.Unlock()

	bcHandle := b.rec.BoundedContext(b.bc)
	for _, entry := range pending {
		stepCopy := *entry.step
		if len(entry.step.Metadata) > 0 {
			stepCopy.Metadata = maps.Clone(entry.step.Metadata)
		}
		stepCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       entry.traceID,
			CurrentStepID: stepCopy.ParentID,
			FlowKey:       stepCopy.FlowKey,
		})
		bcHandle.RecordStep(stepCtx, &stepCopy)
		if entry.bindEvent {
			b.rec.BindTraceState(evtKey(stepCopy.StepID), choreo.TraceState{
				TraceID:       entry.traceID,
				CurrentStepID: stepCopy.StepID,
				FlowKey:       stepCopy.FlowKey,
			})
		}
	}
}

// Discard drops all buffered steps without writing to the underlying recorder.
// Calling Discard on a nil buffer or repeatedly is a safe no-op.
func (b *TxBuffer) Discard() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.pending = nil
	b.mu.Unlock()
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
