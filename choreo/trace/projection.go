package trace

import (
	"context"
	"errors"
	"maps"
	"strings"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/store"
)

// ProjectionStep describes an explicit read-model update recorded via RecordProjectionUpdate.
type ProjectionStep struct {
	Metadata  map[string]any
	Name      string
	ReadModel string
	Operation string
	Delivery  string
}

func buildProjectionStep(step ProjectionStep) *choreo.Step {
	var meta map[string]any
	if len(step.Metadata) > 0 {
		meta = maps.Clone(step.Metadata)
	}
	op := strings.TrimSpace(step.Operation)
	if op == "" {
		op = "upsert"
	}
	return &choreo.Step{
		Kind:      choreo.KindProjection,
		Name:      step.Name,
		ReadModel: step.ReadModel,
		Operation: op,
		Delivery:  strings.TrimSpace(step.Delivery),
		Metadata:  meta,
	}
}

// RecordProjectionUpdate records a KindProjection span beneath ctx's current causal step.
// For parity with the spec compiler's default read-model identifier, pass ReadModel in
// "<bc>.<projection_name>" format (or an explicit schema-qualified table name).
func RecordProjectionUpdate(
	ctx context.Context,
	rec *choreo.Recorder,
	bc string,
	step ProjectionStep,
) string {
	if rec == nil {
		return ""
	}
	return rec.BoundedContext(bc).RecordStep(ctx, buildProjectionStep(step))
}

type inlineProjectionWrapper struct {
	rec       *choreo.Recorder
	inner     cqrspostgres.Projection
	bc        string
	name      string
	readModel string
	op        string
}

type inlineBatchProjectionWrapper struct {
	rec       *choreo.Recorder
	inner     cqrspostgres.BatchProjection
	bc        string
	name      string
	readModel string
	op        string
}

func resolveInlineProjectionMeta(
	inner any,
	readModel string,
	opts []ConsumerOption,
) (name, model, op string, err error) {
	cfg, err := buildConsumerConfig(opts)
	if err != nil {
		return "", "", "", err
	}
	if isNilValue(inner) {
		return "", "", "", errors.New("choreo/trace: inline projection cannot be nil")
	}
	name = cfg.projName
	if name == "" {
		if n, ok := inner.(namedHandler); ok {
			name = strings.TrimSpace(n.Name())
		}
		if name == "" {
			return "", "", "", errors.New("choreo/trace: inline projection name is required (implement Name() or pass WithProjectionName)")
		}
	}
	model = cfg.readModel
	if model == "" {
		model = strings.TrimSpace(readModel)
		if model == "" {
			return "", "", "", errors.New("choreo/trace: inline projection readModel cannot be empty")
		}
	}
	return name, model, cfg.operation, nil
}

// WrapInlineProjection wraps a cqrs/persistence/postgres inline Projection so persisted events
// processed inside the write transaction emit linked KindProjection nodes in rec.
// The resolved readModel (from WithReadModel, or trimmed readModel) is recorded verbatim; pass
// "<bc>.<projection_name>" to match the spec compiler's default identifier format.
// Pass WithProjectionName when inner does not implement Name(), and WithReadModel or
// WithOperation to override default metadata. Inputs and options are validated even when rec is nil.
func WrapInlineProjection(
	rec *choreo.Recorder,
	bc string,
	readModel string,
	inner cqrspostgres.Projection,
	opts ...ConsumerOption,
) (cqrspostgres.Projection, error) {
	name, model, op, err := resolveInlineProjectionMeta(inner, readModel, opts)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return inner, nil
	}
	return &inlineProjectionWrapper{
		rec:       rec,
		bc:        bc,
		name:      name,
		readModel: model,
		op:        op,
		inner:     inner,
	}, nil
}

// Handle executes the wrapped inline projection with event causation hydrated onto ctx.
// When tx is obtained via WrapTxBeginner or WrapPgxPool, recording is deferred until tx.Commit
// returns nil.
//
//nolint:gocritic // hugeParam: matches postgres.Projection contract
func (w *inlineProjectionWrapper) Handle(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error {
	if w.inner == nil {
		return errors.New("choreo/trace: wrapped inline projection cannot be nil")
	}
	evCtx := forEventWithTx(ctx, tx, w.rec, event)
	step := &choreo.Step{
		ParentID:  event.EventID.String(),
		Kind:      choreo.KindProjection,
		Name:      w.name,
		ReadModel: w.readModel,
		Operation: w.op,
		Delivery:  choreo.DeliveryInline,
		Metadata: map[string]any{
			"streamType": event.StreamType,
			"streamID":   event.StreamID,
			"eventType":  event.EventType,
		},
	}
	if buf := traceBufferFromTx(tx); buf != nil {
		return runBufferedStep(evCtx, buf, w.bc, step, "", func(stepCtx context.Context) error {
			return w.inner.Handle(stepCtx, tx, event)
		})
	}
	return w.rec.BoundedContext(w.bc).RunInStep(evCtx, step, func(stepCtx context.Context) error {
		return w.inner.Handle(stepCtx, tx, event)
	})
}

// WrapInlineBatchProjection wraps a cqrs/persistence/postgres inline BatchProjection so persisted
// events emit linked KindProjection spans in rec.
// The resolved readModel (from WithReadModel, or trimmed readModel) is recorded verbatim; pass
// "<bc>.<projection_name>" to match the spec compiler's default identifier format.
// For single-event batches, ctx is hydrated with event causation before calling inner.Handle;
// empty and multi-event batches pass ctx unchanged. Panics and runtime.Goexit are recorded as
// rejected KindProjection spans for every event in the batch (re-panicking panics intact). Each
// span includes streamType, streamID, and eventType metadata, and batch errors apply to every
// event in the batch. Pass WithProjectionName when inner does not implement Name(), and
// WithReadModel or WithOperation to override default metadata. Inputs and options are validated
// even when rec is nil.
func WrapInlineBatchProjection(
	rec *choreo.Recorder,
	bc string,
	readModel string,
	inner cqrspostgres.BatchProjection,
	opts ...ConsumerOption,
) (cqrspostgres.BatchProjection, error) {
	name, model, op, err := resolveInlineProjectionMeta(inner, readModel, opts)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return inner, nil
	}
	return &inlineBatchProjectionWrapper{
		rec:       rec,
		bc:        bc,
		name:      name,
		readModel: model,
		op:        op,
		inner:     inner,
	}, nil
}

// Handle executes the wrapped inline batch projection and records a KindProjection span for each
// event in the batch.
func (w *inlineBatchProjectionWrapper) Handle(
	ctx context.Context,
	tx pgx.Tx,
	events []store.PersistedEvent,
) error {
	if w.inner == nil {
		return errors.New("choreo/trace: wrapped inline batch projection cannot be nil")
	}
	return execProjectionBatch(ctx, tx, w.rec, &batchProjectionMeta{
		bc:        w.bc,
		name:      w.name,
		readModel: w.readModel,
		operation: w.op,
		delivery:  choreo.DeliveryInline,
	}, events, func(callCtx context.Context) error {
		return w.inner.Handle(callCtx, tx, events)
	})
}

type namedHandler interface {
	Name() string
}
