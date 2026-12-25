package trace

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/consumer"
	"eventsalsa.dev/store"
)

type consumerConfig struct {
	projName     string
	readModel    string
	operation    string
	policyName   string
	relayReactor bool
}

// ConsumerOption configures choreo/trace wrappers around consumer handlers.
type ConsumerOption func(*consumerConfig)

// WithProjectionName overrides the KindProjection step name recorded by wrapped projections
// (defaults to the inner handler's Name()).
func WithProjectionName(name string) ConsumerOption {
	return func(cfg *consumerConfig) {
		cfg.projName = strings.TrimSpace(name)
	}
}

// WithReadModel sets the target read-model table/view name recorded on KindProjection nodes.
func WithReadModel(name string) ConsumerOption {
	return func(cfg *consumerConfig) {
		cfg.readModel = strings.TrimSpace(name)
	}
}

// WithOperation sets the write operation (for example "upsert" or "delete") recorded on
// KindProjection nodes.
func WithOperation(op string) ConsumerOption {
	return func(cfg *consumerConfig) {
		cfg.operation = strings.TrimSpace(op)
	}
}

// WithPolicyName overrides the KindPolicy step name recorded by WrapReactor (defaults to r.Name()).
func WithPolicyName(name string) ConsumerOption {
	return func(cfg *consumerConfig) {
		cfg.policyName = strings.TrimSpace(name)
	}
}

// WithReactorAsRelay treats a wrapped consumer.Reactor as an outbox-free bridge relay rather
// than a KindPolicy step, passing event causation straight to downstream publishers.
func WithReactorAsRelay() ConsumerOption {
	return func(cfg *consumerConfig) {
		cfg.relayReactor = true
	}
}

func buildConsumerConfig(opts []ConsumerOption) consumerConfig {
	cfg := consumerConfig{operation: "upsert"}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

// WrapTxProjection wraps h preserving the consumer.TxProjection handler shape.
func WrapTxProjection(
	rec *choreo.Recorder,
	bc string,
	h consumer.TxProjection,
	opts ...ConsumerOption,
) consumer.TxProjection {
	if rec == nil || h == nil {
		return h
	}
	return &txProjectionWrapper{
		rec:   rec,
		bc:    bc,
		cfg:   buildConsumerConfig(opts),
		inner: h,
	}
}

// WrapTxBatchProjection wraps h preserving the consumer.TxBatchProjection handler shape.
// For single-event batches, ctx is hydrated with event causation before calling h; empty and
// multi-event batches pass ctx unchanged. Panics and runtime.Goexit are recorded as rejected
// KindProjection spans for every event in the batch (re-panicking panics intact). Each span
// includes streamType, streamID, and eventType metadata, and batch errors apply to every event
// in the batch.
func WrapTxBatchProjection(
	rec *choreo.Recorder,
	bc string,
	h consumer.TxBatchProjection,
	opts ...ConsumerOption,
) consumer.TxBatchProjection {
	if rec == nil || h == nil {
		return h
	}
	return &txBatchProjectionWrapper{
		rec:   rec,
		bc:    bc,
		cfg:   buildConsumerConfig(opts),
		inner: h,
	}
}

// WrapDetachedProjection wraps h preserving the consumer.DetachedProjection handler shape.
func WrapDetachedProjection(
	rec *choreo.Recorder,
	bc string,
	h consumer.DetachedProjection,
	opts ...ConsumerOption,
) consumer.DetachedProjection {
	if rec == nil || h == nil {
		return h
	}
	return &detachedProjectionWrapper{
		rec:   rec,
		bc:    bc,
		cfg:   buildConsumerConfig(opts),
		inner: h,
	}
}

// WrapDetachedBatchProjection wraps h preserving the consumer.DetachedBatchProjection shape.
// For single-event batches, ctx is hydrated with event causation before calling h; empty and
// multi-event batches pass ctx unchanged. Panics and runtime.Goexit are recorded as rejected
// KindProjection spans for every event in the batch (re-panicking panics intact). Each span
// includes streamType, streamID, and eventType metadata, and batch errors apply to every event
// in the batch.
func WrapDetachedBatchProjection(
	rec *choreo.Recorder,
	bc string,
	h consumer.DetachedBatchProjection,
	opts ...ConsumerOption,
) consumer.DetachedBatchProjection {
	if rec == nil || h == nil {
		return h
	}
	return &detachedBatchProjectionWrapper{
		rec:   rec,
		bc:    bc,
		cfg:   buildConsumerConfig(opts),
		inner: h,
	}
}

// WrapReactor wraps r preserving the consumer.Reactor handler shape and partial-commit contract.
// Non-relay reactors record choreo.KindPolicy steps (named via WithPolicyName or r.Name()); pass
// WithReactorAsRelay() when r acts solely as a transparent outbox-free integration bridge.
// policyKey is bound upon successful completion so async downstream lookups resolve post-commit,
// and duplicate successful redeliveries preserve the first succeeded binding.
func WrapReactor(
	rec *choreo.Recorder,
	bc string,
	r consumer.Reactor,
	opts ...ConsumerOption,
) consumer.Reactor {
	if rec == nil || r == nil {
		return r
	}
	return &reactorWrapper{
		rec:   rec,
		bc:    bc,
		cfg:   buildConsumerConfig(opts),
		inner: r,
	}
}

// WrapTxReactor wraps r preserving the consumer.TxReactor handler shape and atomic
// checkpoint-transaction contract. Non-relay reactors record choreo.KindPolicy steps
// (named via WithPolicyName or r.Name()); pass WithReactorAsRelay() when r acts solely
// as a transparent bridge.
// policyKey is bound upon successful completion (deferred until commit when tx is buffered) so
// async downstream lookups resolve post-commit, and duplicate successful redeliveries preserve
// the first succeeded binding.
func WrapTxReactor(
	rec *choreo.Recorder,
	bc string,
	r consumer.TxReactor,
	opts ...ConsumerOption,
) consumer.TxReactor {
	if rec == nil || r == nil {
		return r
	}
	return &txReactorWrapper{
		rec:   rec,
		bc:    bc,
		cfg:   buildConsumerConfig(opts),
		inner: r,
	}
}

type txProjectionWrapper struct {
	rec   *choreo.Recorder
	inner consumer.TxProjection
	bc    string
	cfg   consumerConfig
}

func (w *txProjectionWrapper) Name() string { return w.inner.Name() }

//nolint:gocritic // hugeParam: matches consumer.TxProjection contract
func (w *txProjectionWrapper) Handle(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error {
	if w.inner == nil {
		return errors.New("choreo/trace: wrapped TxProjection cannot be nil")
	}
	return runProjectionEvent(ctx, tx, w.rec, w.bc, w.inner.Name(), &w.cfg, event, func(stepCtx context.Context) error {
		return w.inner.Handle(stepCtx, tx, event)
	})
}

type detachedProjectionWrapper struct {
	rec   *choreo.Recorder
	inner consumer.DetachedProjection
	bc    string
	cfg   consumerConfig
}

func (w *detachedProjectionWrapper) Name() string { return w.inner.Name() }

//nolint:gocritic // hugeParam: matches consumer.DetachedProjection contract
func (w *detachedProjectionWrapper) Handle(ctx context.Context, event store.PersistedEvent) error {
	if w.inner == nil {
		return errors.New("choreo/trace: wrapped DetachedProjection cannot be nil")
	}
	return runProjectionEvent(ctx, nil, w.rec, w.bc, w.inner.Name(), &w.cfg, event, func(stepCtx context.Context) error {
		return w.inner.Handle(stepCtx, event)
	})
}

type txBatchProjectionWrapper struct {
	rec   *choreo.Recorder
	inner consumer.TxBatchProjection
	bc    string
	cfg   consumerConfig
}

func (w *txBatchProjectionWrapper) Name() string { return w.inner.Name() }

func (w *txBatchProjectionWrapper) Handle(ctx context.Context, tx pgx.Tx, events []store.PersistedEvent) error {
	if w.inner == nil {
		return errors.New("choreo/trace: wrapped TxBatchProjection cannot be nil")
	}
	return runProjectionBatch(ctx, tx, w.rec, w.bc, w.inner.Name(), &w.cfg, events, func(callCtx context.Context) error {
		return w.inner.Handle(callCtx, tx, events)
	})
}

type detachedBatchProjectionWrapper struct {
	rec   *choreo.Recorder
	inner consumer.DetachedBatchProjection
	bc    string
	cfg   consumerConfig
}

func (w *detachedBatchProjectionWrapper) Name() string { return w.inner.Name() }

func (w *detachedBatchProjectionWrapper) Handle(ctx context.Context, events []store.PersistedEvent) error {
	if w.inner == nil {
		return errors.New("choreo/trace: wrapped DetachedBatchProjection cannot be nil")
	}
	return runProjectionBatch(ctx, nil, w.rec, w.bc, w.inner.Name(), &w.cfg, events, func(callCtx context.Context) error {
		return w.inner.Handle(callCtx, events)
	})
}

type reactorWrapper struct {
	rec   *choreo.Recorder
	inner consumer.Reactor
	bc    string
	cfg   consumerConfig
}

func (w *reactorWrapper) Name() string { return w.inner.Name() }

//nolint:gocritic // hugeParam: matches consumer.Reactor contract
func (w *reactorWrapper) React(ctx context.Context, event store.PersistedEvent) error {
	if w.inner == nil {
		return errors.New("choreo/trace: wrapped Reactor cannot be nil")
	}
	return runReactorEvent(ctx, nil, w.rec, w.bc, w.inner.Name(), &w.cfg, event, func(stepCtx context.Context) error {
		return w.inner.React(stepCtx, event)
	})
}

type txReactorWrapper struct {
	rec   *choreo.Recorder
	inner consumer.TxReactor
	bc    string
	cfg   consumerConfig
}

func (w *txReactorWrapper) Name() string { return w.inner.Name() }

//nolint:gocritic // hugeParam: matches consumer.TxReactor contract
func (w *txReactorWrapper) React(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error {
	if w.inner == nil {
		return errors.New("choreo/trace: wrapped TxReactor cannot be nil")
	}
	return runReactorEvent(ctx, tx, w.rec, w.bc, w.inner.Name(), &w.cfg, event, func(stepCtx context.Context) error {
		return w.inner.React(stepCtx, tx, event)
	})
}

//nolint:gocritic // hugeParam: internal helper taking event value
func runReactorEvent(
	ctx context.Context,
	tx pgx.Tx,
	rec *choreo.Recorder,
	bc string,
	name string,
	cfg *consumerConfig,
	event store.PersistedEvent,
	fn func(context.Context) error,
) error {
	evCtx := forEventWithTx(ctx, tx, rec, event)
	if cfg.relayReactor {
		return fn(evCtx)
	}
	if cfg.policyName != "" {
		name = cfg.policyName
	}
	step := &choreo.Step{
		ParentID: event.EventID.String(),
		Kind:     choreo.KindPolicy,
		Name:     name,
		Metadata: map[string]any{
			"streamType": event.StreamType,
			"streamID":   event.StreamID,
			"eventType":  event.EventType,
		},
	}
	key := policyKey(bc, name, event.EventID.String())
	if buf := traceBufferFromTx(tx); buf != nil {
		return runBufferedStep(evCtx, buf, bc, step, key, fn)
	}
	var stepState choreo.TraceState
	var hasStepState bool
	err := rec.BoundedContext(bc).RunInStep(evCtx, step, func(stepCtx context.Context) error {
		stepState, hasStepState = choreo.TraceStateFromContext(stepCtx)
		return fn(stepCtx)
	})
	// Bind policyKey only after RunInStep succeeds and only when absent so failed attempts
	// and duplicate successful redeliveries preserve the first succeeded binding.
	if err == nil && hasStepState && stepState.CurrentStepID != "" {
		if _, exists := rec.LookupTraceState(key); !exists {
			rec.BindTraceState(key, stepState)
		}
	}
	return err
}

//nolint:gocritic // hugeParam: internal helper taking event value
func runProjectionEvent(
	ctx context.Context,
	tx pgx.Tx,
	rec *choreo.Recorder,
	bc string,
	name string,
	cfg *consumerConfig,
	event store.PersistedEvent,
	fn func(context.Context) error,
) error {
	evCtx := forEventWithTx(ctx, tx, rec, event)
	if cfg.projName != "" {
		name = cfg.projName
	}
	rm := cfg.readModel
	if rm == "" {
		rm = name
	}
	step := &choreo.Step{
		ParentID:  event.EventID.String(),
		Kind:      choreo.KindProjection,
		Name:      name,
		ReadModel: rm,
		Operation: cfg.operation,
		Delivery:  choreo.DeliveryAsync,
		Metadata: map[string]any{
			"streamType": event.StreamType,
			"streamID":   event.StreamID,
			"eventType":  event.EventType,
		},
	}
	if buf := traceBufferFromTx(tx); buf != nil {
		return runBufferedStep(evCtx, buf, bc, step, "", fn)
	}
	return rec.BoundedContext(bc).RunInStep(evCtx, step, fn)
}

type batchProjectionMeta struct {
	bc        string
	name      string
	readModel string
	operation string
	delivery  string
}

func runProjectionBatch(
	ctx context.Context,
	tx pgx.Tx,
	rec *choreo.Recorder,
	bc string,
	name string,
	cfg *consumerConfig,
	events []store.PersistedEvent,
	fn func(context.Context) error,
) error {
	if cfg.projName != "" {
		name = cfg.projName
	}
	rm := cfg.readModel
	if rm == "" {
		rm = name
	}
	return execProjectionBatch(ctx, tx, rec, &batchProjectionMeta{
		bc:        bc,
		name:      name,
		readModel: rm,
		operation: cfg.operation,
		delivery:  choreo.DeliveryAsync,
	}, events, fn)
}

func execProjectionBatch(
	ctx context.Context,
	tx pgx.Tx,
	rec *choreo.Recorder,
	meta *batchProjectionMeta,
	events []store.PersistedEvent,
	fn func(context.Context) error,
) error {
	callCtx := ctx
	if len(events) == 1 {
		callCtx = forEventWithTx(callCtx, tx, rec, events[0])
	}

	record := func(outcome choreo.Outcome, errText string) {
		buf := traceBufferFromTx(tx)
		for i := range events {
			ev := events[i]
			evCtx := forEventWithTx(ctx, tx, rec, ev)
			step := &choreo.Step{
				ParentID:  ev.EventID.String(),
				Kind:      choreo.KindProjection,
				Name:      meta.name,
				ReadModel: meta.readModel,
				Operation: meta.operation,
				Delivery:  meta.delivery,
				Outcome:   outcome,
				Error:     errText,
				Metadata: map[string]any{
					"streamType": ev.StreamType,
					"streamID":   ev.StreamID,
					"eventType":  ev.EventType,
				},
			}
			if buf != nil {
				st, _ := choreo.TraceStateFromContext(evCtx)
				buf.recordStep(meta.bc, st, step)
				continue
			}
			rec.BoundedContext(meta.bc).RecordStep(evCtx, step)
		}
	}

	completed := false
	defer func() {
		if completed {
			return
		}
		r := recover()
		errText := "runtime.Goexit"
		if r != nil {
			errText = fmt.Sprint(r)
		}
		record(choreo.OutcomeRejected, errText)
		if r != nil {
			panic(r)
		}
	}()

	err := fn(callCtx)
	completed = true
	if err != nil {
		record(choreo.OutcomeRejected, err.Error())
	} else {
		record(choreo.OutcomeSucceeded, "")
	}
	return err
}
