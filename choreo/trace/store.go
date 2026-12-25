package trace

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"uuid"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo"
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
// persisted domain events onto a choreo.Recorder. When tx is obtained via WrapTxBeginner or
// WrapPgxPool, recorded steps and TraceState bindings are buffered until tx.Commit returns nil;
// when tx is unwrapped or nil, they are recorded directly after inner.Append returns nil.
type EventStoreWrapper struct {
	rec    *choreo.Recorder
	inner  store.EventStore
	reader store.StreamReader
	bc     string
}

type eventStoreOnlyWrapper struct {
	w *EventStoreWrapper
}

func (e *eventStoreOnlyWrapper) Append(
	ctx context.Context,
	tx pgx.Tx,
	expectedVersion store.ExpectedVersion,
	events []store.Event,
) (store.AppendResult, error) {
	return e.w.Append(ctx, tx, expectedVersion, events)
}

// WrapEventStore wraps inner to record appended domain facts into rec under bounded context bc
// without mutating domain metadata JSON. When rec or inner is nil, inner is returned unchanged.
//
// When a store.StreamReader is available (via WithStreamReader or implemented by inner), the
// returned value implements both store.EventStore and store.StreamReader. Otherwise it
// implements only store.EventStore. Optional interfaces such as store.EventReader and
// store.HeadReader are not forwarded by the wrapper; pass the raw *storepostgres.Store directly
// to consumer.New when those interfaces are required.
func WrapEventStore(
	rec *choreo.Recorder,
	bc string,
	inner store.EventStore,
	opts ...EventStoreOption,
) store.EventStore {
	if rec == nil || inner == nil {
		return inner
	}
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
	w := &EventStoreWrapper{
		rec:    rec,
		bc:     bc,
		inner:  inner,
		reader: reader,
	}
	if reader == nil {
		return &eventStoreOnlyWrapper{w: w}
	}
	return w
}

// Append forwards events verbatim to the inner EventStore and, on success, records each
// persisted event as a KindEvent node parented under the invoking command step.
func (w *EventStoreWrapper) Append(
	ctx context.Context,
	tx pgx.Tx,
	expectedVersion store.ExpectedVersion,
	events []store.Event,
) (store.AppendResult, error) {
	if w == nil || w.inner == nil {
		return store.AppendResult{}, errors.New("choreo/trace: wrapped EventStore cannot be nil")
	}

	res, err := w.inner.Append(ctx, tx, expectedVersion, events)
	if err != nil || w.rec == nil {
		return res, err
	}

	state, _ := choreo.TraceStateFromContext(ctx)

	buf := traceBufferFromTx(tx)
	bcHandle := w.rec.BoundedContext(w.bc)
	for i := range res.Events {
		pe := &res.Events[i]
		evID := pe.EventID.String()
		parentID := w.resolveEventParent(pe)
		traceID := resolveEventTraceID(pe)

		evState := choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: parentID,
			FlowKey:       state.FlowKey,
		}
		step := &choreo.Step{
			StepID:   evID,
			ParentID: parentID,
			FlowKey:  state.FlowKey,
			Kind:     choreo.KindEvent,
			Name:     pe.EventType,
			Metadata: map[string]any{
				"streamType":    pe.StreamType,
				"streamID":      pe.StreamID,
				"streamVersion": pe.StreamVersion,
				"eventVersion":  pe.EventVersion,
			},
		}
		boundState := choreo.TraceState{
			TraceID:       traceID,
			CurrentStepID: evID,
			FlowKey:       state.FlowKey,
		}
		if buf != nil {
			buf.recordStep(w.bc, evState, step)
			buf.bindTraceState(evtKey(evID), boundState)
			continue
		}
		evCtx := choreo.WithTraceState(ctx, evState)
		bcHandle.RecordStep(evCtx, step)
		w.rec.BindTraceState(evtKey(evID), boundState)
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

func (w *EventStoreWrapper) resolveEventParent(pe *store.PersistedEvent) string {
	if !pe.CausationID.Valid {
		return ""
	}
	causationID := strings.TrimSpace(pe.CausationID.String)
	if causationID == "" {
		return ""
	}
	if stepID, ok := w.rec.LookupCorrelation(cmdKey(causationID)); ok {
		return stepID
	}
	return causationID
}

func resolveEventTraceID(pe *store.PersistedEvent) string {
	if !pe.TraceID.Valid {
		return ""
	}
	return strings.TrimSpace(pe.TraceID.String)
}

type eventEmissionConfig struct {
	stepID string
}

// EventEmissionOption configures RecordEventEmission, TxBuffer.RecordEventEmission, and RunEventEmission.
type EventEmissionOption func(*eventEmissionConfig) error

// WithEventStepID sets a caller-chosen step ID for an emitted domain event.
// Surrounding whitespace is trimmed; blank values return an error.
func WithEventStepID(stepID string) EventEmissionOption {
	return func(cfg *eventEmissionConfig) error {
		trimmed := strings.TrimSpace(stepID)
		if trimmed == "" {
			return errors.New("choreo/trace: event step ID cannot be empty")
		}
		cfg.stepID = trimmed
		return nil
	}
}

func buildEventEmissionConfig(opts []EventEmissionOption) (eventEmissionConfig, error) {
	var cfg eventEmissionConfig
	for i, opt := range opts {
		if opt == nil {
			return eventEmissionConfig{}, fmt.Errorf("choreo/trace: event emission option at index %d cannot be nil", i)
		}
		if err := opt(&cfg); err != nil {
			return eventEmissionConfig{}, err
		}
	}
	return cfg, nil
}

func resolveEventEmissionMeta(
	ctx context.Context,
	eventName string,
	metadata map[string]any,
	opts ...EventEmissionOption,
) (*choreo.Step, choreo.TraceState, error) {
	cfg, err := buildEventEmissionConfig(opts)
	if err != nil {
		return nil, choreo.TraceState{}, err
	}
	step, childState := buildEventEmissionMeta(ctx, eventName, metadata, cfg)
	return step, childState, nil
}

func buildEventEmissionMeta(
	ctx context.Context,
	eventName string,
	metadata map[string]any,
	cfg eventEmissionConfig,
) (*choreo.Step, choreo.TraceState) {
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
// points to the emitted event. Options are validated even when rec is nil.
func RecordEventEmission(
	ctx context.Context,
	rec *choreo.Recorder,
	bc string,
	eventName string,
	metadata map[string]any,
	opts ...EventEmissionOption,
) (context.Context, error) {
	cfg, err := buildEventEmissionConfig(opts)
	if err != nil {
		return ctx, err
	}
	if rec == nil {
		return ctx, nil
	}
	step, childState := buildEventEmissionMeta(ctx, eventName, metadata, cfg)
	evCtx := choreo.WithTraceState(ctx, choreo.TraceState{
		TraceID:       childState.TraceID,
		CurrentStepID: step.ParentID,
		FlowKey:       step.FlowKey,
	})
	childCtx, _ := rec.BoundedContext(bc).RecordStepCtx(evCtx, step)
	if st, ok := choreo.TraceStateFromContext(childCtx); ok {
		rec.BindTraceState(evtKey(step.StepID), st)
	}
	return childCtx, nil
}

type bufferedStep struct {
	step      *choreo.Step
	traceID   string
	bindEvent bool
}

// TxBuffer defers recording state-based event emission and projection update spans until a
// surrounding database transaction commits, while still returning event TraceState immediately
// so test wrappers can embed it in outbox metadata or chain dependent projection updates.
// Step and trace IDs are minted eagerly before commit so callers can propagate them immediately,
// and are never written to rec when Discard is called or Commit is omitted. Span timestamps are
// stamped from the recorder clock when Commit writes each buffered entry to rec.
// For pgx.Tx-based pipelines (EventStoreWrapper.Append, inline/tx projections, and tx reactors),
// use WrapTxBeginner or WrapPgxPool instead.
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
// Options are validated even when b or b.rec is nil.
func (b *TxBuffer) RecordEventEmission(
	ctx context.Context,
	eventName string,
	metadata map[string]any,
	opts ...EventEmissionOption,
) (context.Context, error) {
	cfg, err := buildEventEmissionConfig(opts)
	if err != nil {
		return ctx, err
	}
	if b == nil || b.rec == nil {
		return ctx, nil
	}
	step, childState := buildEventEmissionMeta(ctx, eventName, metadata, cfg)
	b.mu.Lock()
	b.pending = append(b.pending, bufferedStep{
		traceID:   childState.TraceID,
		step:      step,
		bindEvent: true,
	})
	b.mu.Unlock()
	return choreo.WithTraceState(ctx, childState), nil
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

// RunEventEmission records an event emission step around fn, propagates the event TraceState
// into fn, and binds evtKey(step.StepID) on rec when fn returns nil. On error or panic, no
// evtKey binding is written. Options are validated even when rec is nil.
func RunEventEmission(
	ctx context.Context,
	rec *choreo.Recorder,
	bc string,
	eventName string,
	metadata map[string]any,
	fn func(context.Context) error,
	opts ...EventEmissionOption,
) error {
	step, childState, err := resolveEventEmissionMeta(ctx, eventName, metadata, opts...)
	if err != nil {
		return err
	}
	if rec == nil {
		return fn(ctx)
	}
	evCtx := choreo.WithTraceState(ctx, choreo.TraceState{
		TraceID:       childState.TraceID,
		CurrentStepID: step.ParentID,
		FlowKey:       step.FlowKey,
	})
	var boundState choreo.TraceState
	var hasBound bool
	err = rec.BoundedContext(bc).RunInStep(evCtx, step, func(stepCtx context.Context) error {
		boundState, hasBound = choreo.TraceStateFromContext(stepCtx)
		return fn(stepCtx)
	})
	if err == nil && hasBound {
		rec.BindTraceState(evtKey(step.StepID), boundState)
	}
	return err
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
