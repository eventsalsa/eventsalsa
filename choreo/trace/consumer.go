package trace

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/consumer"
	"eventsalsa.dev/store"
)

func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

type consumerConfig struct {
	projName     string
	readModel    string
	operation    string
	policyName   string
	relayReactor bool
}

// ConsumerOption configures choreo/trace wrappers around consumer and inline projection handlers.
type ConsumerOption func(*consumerConfig) error

// WithProjectionName overrides the KindProjection step name recorded by wrapped projections
// (defaults to the inner handler's Name()).
func WithProjectionName(name string) ConsumerOption {
	return func(cfg *consumerConfig) error {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			return errors.New("choreo/trace: projection name cannot be empty")
		}
		cfg.projName = trimmed
		return nil
	}
}

// WithReadModel sets the target read-model table/view name recorded on KindProjection nodes.
func WithReadModel(name string) ConsumerOption {
	return func(cfg *consumerConfig) error {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			return errors.New("choreo/trace: readModel cannot be empty")
		}
		cfg.readModel = trimmed
		return nil
	}
}

// WithOperation sets the write operation (for example "upsert" or "delete") recorded on
// KindProjection nodes.
func WithOperation(op string) ConsumerOption {
	return func(cfg *consumerConfig) error {
		trimmed := strings.TrimSpace(op)
		if trimmed == "" {
			return errors.New("choreo/trace: operation cannot be empty")
		}
		cfg.operation = trimmed
		return nil
	}
}

// WithPolicyName overrides the KindPolicy step name recorded by WrapReactor and WrapTxReactor
// (defaults to r.Name()).
func WithPolicyName(name string) ConsumerOption {
	return func(cfg *consumerConfig) error {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			return errors.New("choreo/trace: policy name cannot be empty")
		}
		cfg.policyName = trimmed
		return nil
	}
}

// WithReactorAsRelay treats a wrapped consumer.Reactor or consumer.TxReactor as an outbox-free
// bridge relay rather than a KindPolicy step, passing event causation straight to downstream
// publishers.
func WithReactorAsRelay() ConsumerOption {
	return func(cfg *consumerConfig) error {
		cfg.relayReactor = true
		return nil
	}
}

func buildConsumerConfig(opts []ConsumerOption) (consumerConfig, error) {
	cfg := consumerConfig{operation: "upsert"}
	for i, opt := range opts {
		if opt == nil {
			return consumerConfig{}, fmt.Errorf("choreo/trace: consumer option at index %d cannot be nil", i)
		}
		if err := opt(&cfg); err != nil {
			return consumerConfig{}, err
		}
	}
	return cfg, nil
}

func resolveAsyncProjectionConfig(h any, nameFn func() string, opts []ConsumerOption) (consumerConfig, error) {
	cfg, err := buildConsumerConfig(opts)
	if err != nil {
		return consumerConfig{}, err
	}
	if isNilValue(h) {
		return consumerConfig{}, errors.New("choreo/trace: projection handler cannot be nil")
	}
	if cfg.projName == "" {
		trimmed := strings.TrimSpace(nameFn())
		if trimmed == "" {
			return consumerConfig{}, errors.New("choreo/trace: projection name cannot be empty")
		}
		cfg.projName = trimmed
	}
	if cfg.readModel == "" {
		return consumerConfig{}, errors.New("choreo/trace: projection readModel is required (pass WithReadModel)")
	}
	return cfg, nil
}

func resolveReactorConfig(r any, nameFn func() string, opts []ConsumerOption) (consumerConfig, error) {
	cfg, err := buildConsumerConfig(opts)
	if err != nil {
		return consumerConfig{}, err
	}
	if isNilValue(r) {
		return consumerConfig{}, errors.New("choreo/trace: reactor cannot be nil")
	}
	if !cfg.relayReactor && cfg.policyName == "" {
		trimmed := strings.TrimSpace(nameFn())
		if trimmed == "" {
			return consumerConfig{}, errors.New("choreo/trace: policy name cannot be empty")
		}
		cfg.policyName = trimmed
	}
	return cfg, nil
}

// WrapTxProjection wraps h preserving the consumer.TxProjection handler shape.
// Inputs and options (non-nil h, explicit projection name, explicit WithReadModel) are validated
// even when rec is nil.
func WrapTxProjection(
	rec *choreo.Recorder,
	bc string,
	h consumer.TxProjection,
	opts ...ConsumerOption,
) (consumer.TxProjection, error) {
	cfg, err := resolveAsyncProjectionConfig(h, func() string { return h.Name() }, opts)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return h, nil
	}
	return &txProjectionWrapper{
		rec:   rec,
		bc:    bc,
		cfg:   cfg,
		inner: h,
	}, nil
}

// WrapTxBatchProjection wraps h preserving the consumer.TxBatchProjection handler shape.
// For single-event batches, ctx is hydrated with event causation before calling h; empty and
// multi-event batches pass ctx unchanged. Panics and runtime.Goexit are recorded as rejected
// KindProjection spans for every event in the batch (re-panicking panics intact). Each span
// includes streamType, streamID, and eventType metadata, and batch errors apply to every event
// in the batch. Inputs and options are validated even when rec is nil.
func WrapTxBatchProjection(
	rec *choreo.Recorder,
	bc string,
	h consumer.TxBatchProjection,
	opts ...ConsumerOption,
) (consumer.TxBatchProjection, error) {
	cfg, err := resolveAsyncProjectionConfig(h, func() string { return h.Name() }, opts)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return h, nil
	}
	return &txBatchProjectionWrapper{
		rec:   rec,
		bc:    bc,
		cfg:   cfg,
		inner: h,
	}, nil
}

// WrapDetachedProjection wraps h preserving the consumer.DetachedProjection handler shape.
// Inputs and options (non-nil h, explicit projection name, explicit WithReadModel) are validated
// even when rec is nil.
func WrapDetachedProjection(
	rec *choreo.Recorder,
	bc string,
	h consumer.DetachedProjection,
	opts ...ConsumerOption,
) (consumer.DetachedProjection, error) {
	cfg, err := resolveAsyncProjectionConfig(h, func() string { return h.Name() }, opts)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return h, nil
	}
	return &detachedProjectionWrapper{
		rec:   rec,
		bc:    bc,
		cfg:   cfg,
		inner: h,
	}, nil
}

// WrapDetachedBatchProjection wraps h preserving the consumer.DetachedBatchProjection shape.
// For single-event batches, ctx is hydrated with event causation before calling h; empty and
// multi-event batches pass ctx unchanged. Panics and runtime.Goexit are recorded as rejected
// KindProjection spans for every event in the batch (re-panicking panics intact). Each span
// includes streamType, streamID, and eventType metadata, and batch errors apply to every event
// in the batch. Inputs and options are validated even when rec is nil.
func WrapDetachedBatchProjection(
	rec *choreo.Recorder,
	bc string,
	h consumer.DetachedBatchProjection,
	opts ...ConsumerOption,
) (consumer.DetachedBatchProjection, error) {
	cfg, err := resolveAsyncProjectionConfig(h, func() string { return h.Name() }, opts)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return h, nil
	}
	return &detachedBatchProjectionWrapper{
		rec:   rec,
		bc:    bc,
		cfg:   cfg,
		inner: h,
	}, nil
}

// WrapReactor wraps r preserving the consumer.Reactor handler shape and partial-commit contract.
// Non-relay reactors record choreo.KindPolicy steps (named via WithPolicyName or r.Name()); pass
// WithReactorAsRelay() when r acts solely as a transparent outbox-free integration bridge.
// policyKey is bound upon successful completion so async downstream lookups resolve post-commit,
// and duplicate successful redeliveries preserve the first succeeded binding.
// Inputs and options are validated even when rec is nil.
func WrapReactor(
	rec *choreo.Recorder,
	bc string,
	r consumer.Reactor,
	opts ...ConsumerOption,
) (consumer.Reactor, error) {
	cfg, err := resolveReactorConfig(r, func() string { return r.Name() }, opts)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return r, nil
	}
	return &reactorWrapper{
		rec:   rec,
		bc:    bc,
		cfg:   cfg,
		inner: r,
	}, nil
}

// WrapTxReactor wraps r preserving the consumer.TxReactor handler shape and atomic
// checkpoint-transaction contract. Non-relay reactors record choreo.KindPolicy steps
// (named via WithPolicyName or r.Name()); pass WithReactorAsRelay() when r acts solely
// as a transparent bridge.
// policyKey is bound upon successful completion (deferred until commit when tx is buffered) so
// async downstream lookups resolve post-commit, and duplicate successful redeliveries preserve
// the first succeeded binding. Inputs and options are validated even when rec is nil.
func WrapTxReactor(
	rec *choreo.Recorder,
	bc string,
	r consumer.TxReactor,
	opts ...ConsumerOption,
) (consumer.TxReactor, error) {
	cfg, err := resolveReactorConfig(r, func() string { return r.Name() }, opts)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return r, nil
	}
	return &txReactorWrapper{
		rec:   rec,
		bc:    bc,
		cfg:   cfg,
		inner: r,
	}, nil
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
	return runProjectionEvent(ctx, tx, w.rec, w.bc, &w.cfg, event, func(stepCtx context.Context) error {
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
	return runProjectionEvent(ctx, nil, w.rec, w.bc, &w.cfg, event, func(stepCtx context.Context) error {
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
	return runProjectionBatch(ctx, tx, w.rec, w.bc, &w.cfg, events, func(callCtx context.Context) error {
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
	return runProjectionBatch(ctx, nil, w.rec, w.bc, &w.cfg, events, func(callCtx context.Context) error {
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
	return runReactorEvent(ctx, nil, w.rec, w.bc, &w.cfg, event, func(stepCtx context.Context) error {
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
	return runReactorEvent(ctx, tx, w.rec, w.bc, &w.cfg, event, func(stepCtx context.Context) error {
		return w.inner.React(stepCtx, tx, event)
	})
}

//nolint:gocritic // hugeParam: internal helper taking event value
func runReactorEvent(
	ctx context.Context,
	tx pgx.Tx,
	rec *choreo.Recorder,
	bc string,
	cfg *consumerConfig,
	event store.PersistedEvent,
	fn func(context.Context) error,
) error {
	evCtx := forEventWithTx(ctx, tx, rec, event)
	if cfg.relayReactor {
		return fn(evCtx)
	}
	name := cfg.policyName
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
	cfg *consumerConfig,
	event store.PersistedEvent,
	fn func(context.Context) error,
) error {
	evCtx := forEventWithTx(ctx, tx, rec, event)
	step := &choreo.Step{
		ParentID:  event.EventID.String(),
		Kind:      choreo.KindProjection,
		Name:      cfg.projName,
		ReadModel: cfg.readModel,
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
	cfg *consumerConfig,
	events []store.PersistedEvent,
	fn func(context.Context) error,
) error {
	return execProjectionBatch(ctx, tx, rec, &batchProjectionMeta{
		bc:        bc,
		name:      cfg.projName,
		readModel: cfg.readModel,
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
