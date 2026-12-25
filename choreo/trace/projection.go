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
	bc string,
	inner any,
	readModel string,
	fallbackName string,
	opts []ConsumerOption,
) (name, model, op string) {
	cfg := buildConsumerConfig(opts)
	name = cfg.projName
	if name == "" {
		name = resolveNamedOrDefault(inner, readModel, fallbackName)
	}
	model = strings.TrimSpace(readModel)
	if cfg.readModel != "" {
		model = cfg.readModel
	}
	if model == "" {
		model = name
	}
	trimmedBC := strings.TrimSpace(bc)
	if trimmedBC != "" && model != "" && !strings.Contains(model, ".") {
		model = trimmedBC + "." + model
	}
	op = cfg.operation
	if op == "" {
		op = "upsert"
	}
	return name, model, op
}

// WrapInlineProjection wraps a cqrs/persistence/postgres inline Projection so persisted events
// processed inside the write transaction emit linked KindProjection nodes in rec.
// When bc is non-empty and the resolved readModel contains no ".", it is prefixed with bc + "."
// to match the spec compiler's default <bc>.<projection_name> format.
// Pass WithProjectionName, WithReadModel, or WithOperation to override default naming/metadata.
func WrapInlineProjection(
	rec *choreo.Recorder,
	bc string,
	readModel string,
	inner cqrspostgres.Projection,
	opts ...ConsumerOption,
) cqrspostgres.Projection {
	if rec == nil || inner == nil {
		return inner
	}
	name, model, op := resolveInlineProjectionMeta(bc, inner, readModel, "InlineProjection", opts)
	return &inlineProjectionWrapper{
		rec:       rec,
		bc:        bc,
		name:      name,
		readModel: model,
		op:        op,
		inner:     inner,
	}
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
// When bc is non-empty and the resolved readModel contains no ".", it is prefixed with bc + "."
// to match the spec compiler's default <bc>.<projection_name> format.
// For single-event batches, ctx is hydrated with event causation before calling inner.Handle;
// empty and multi-event batches pass ctx unchanged. Panics and runtime.Goexit are recorded as
// rejected KindProjection spans for every event in the batch (re-panicking panics intact). Each
// span includes streamType, streamID, and eventType metadata, and batch errors apply to every
// event in the batch.
// Pass WithProjectionName, WithReadModel, or WithOperation to override default naming/metadata.
func WrapInlineBatchProjection(
	rec *choreo.Recorder,
	bc string,
	readModel string,
	inner cqrspostgres.BatchProjection,
	opts ...ConsumerOption,
) cqrspostgres.BatchProjection {
	if rec == nil || inner == nil {
		return inner
	}
	name, model, op := resolveInlineProjectionMeta(bc, inner, readModel, "InlineBatchProjection", opts)
	return &inlineBatchProjectionWrapper{
		rec:       rec,
		bc:        bc,
		name:      name,
		readModel: model,
		op:        op,
		inner:     inner,
	}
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

func resolveNamedOrDefault(v any, explicit, fallback string) string {
	if n, ok := v.(namedHandler); ok {
		if s := strings.TrimSpace(n.Name()); s != "" {
			return s
		}
	}
	if s := strings.TrimSpace(explicit); s != "" {
		return s
	}
	return fallback
}
