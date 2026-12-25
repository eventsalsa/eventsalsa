package trace

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"
	"uuid"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/consumer"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/store"
)

type bufferedTx interface {
	traceBuffer() *txTraceBuffer
}

type txRecordStepOp struct {
	bc    string
	state choreo.TraceState
	step  choreo.Step
}

type txBindStateOp struct {
	key          string
	state        choreo.TraceState
	bindIfAbsent bool
}

type txTraceOp struct {
	recordStep *txRecordStepOp
	bindState  *txBindStateOp
}

// txTraceBuffer collects transaction-scoped Recorder mutations and applies them
// only after the enclosing pgx.Tx commits with a nil error.
type txTraceBuffer struct {
	rec      *choreo.Recorder
	parent   *txTraceBuffer
	bindings map[string]choreo.TraceState
	ops      []txTraceOp
	mu       sync.Mutex
	settled  bool
}

func newTxTraceBuffer(rec *choreo.Recorder, parent *txTraceBuffer) *txTraceBuffer {
	return &txTraceBuffer{
		rec:      rec,
		parent:   parent,
		bindings: make(map[string]choreo.TraceState),
	}
}

func (b *txTraceBuffer) child() *txTraceBuffer {
	return newTxTraceBuffer(b.rec, b)
}

func (b *txTraceBuffer) recordStep(bc string, state choreo.TraceState, step *choreo.Step) {
	if b == nil || b.rec == nil || step == nil {
		return
	}
	stepCopy := *step
	if len(step.Metadata) > 0 {
		stepCopy.Metadata = maps.Clone(step.Metadata)
	}
	b.mu.Lock()
	if b.settled {
		b.mu.Unlock()
		b.rec.RecordError(fmt.Errorf("choreo/trace: recordStep(%s/%s) called on settled transaction buffer", bc, step.Name))
		return
	}
	b.ops = append(b.ops, txTraceOp{
		recordStep: &txRecordStepOp{
			bc:    bc,
			state: state,
			step:  stepCopy,
		},
	})
	b.mu.Unlock()
}

func (b *txTraceBuffer) bindTraceState(key string, state choreo.TraceState) {
	if b == nil || b.rec == nil {
		return
	}
	b.mu.Lock()
	if b.settled {
		b.mu.Unlock()
		b.rec.RecordError(fmt.Errorf("choreo/trace: bindTraceState(%q) called on settled transaction buffer", key))
		return
	}
	b.bindings[key] = state
	b.ops = append(b.ops, txTraceOp{
		bindState: &txBindStateOp{
			key:   key,
			state: state,
		},
	})
	b.mu.Unlock()
}

func (b *txTraceBuffer) bindTraceStateIfAbsent(key string, state choreo.TraceState) {
	if b == nil || b.rec == nil {
		return
	}
	b.mu.Lock()
	if b.settled {
		b.mu.Unlock()
		b.rec.RecordError(fmt.Errorf("choreo/trace: bindTraceStateIfAbsent(%q) called on settled transaction buffer", key))
		return
	}
	if _, exists := b.bindings[key]; exists {
		b.mu.Unlock()
		return
	}
	if b.parent != nil {
		if _, exists := b.parent.lookupTraceState(key); exists {
			b.mu.Unlock()
			return
		}
	}
	b.bindings[key] = state
	b.ops = append(b.ops, txTraceOp{
		bindState: &txBindStateOp{
			key:          key,
			state:        state,
			bindIfAbsent: true,
		},
	})
	b.mu.Unlock()
}

func (b *txTraceBuffer) lookupTraceState(key string) (choreo.TraceState, bool) {
	for cur := b; cur != nil; cur = cur.parent {
		cur.mu.Lock()
		st, ok := cur.bindings[key]
		cur.mu.Unlock()
		if ok {
			return st, true
		}
	}
	return choreo.TraceState{}, false
}

func (b *txTraceBuffer) flushToParent(parent *txTraceBuffer, ops []txTraceOp) {
	parent.mu.Lock()
	if parent.settled {
		parent.mu.Unlock()
		b.rec.RecordError(fmt.Errorf("choreo/trace: flushToParent called on settled parent transaction buffer with %d op(s)", len(ops)))
		return
	}
	for _, op := range ops {
		if op.bindState != nil {
			if op.bindState.bindIfAbsent && parent.hasBinding(op.bindState.key) {
				continue
			}
			parent.bindings[op.bindState.key] = op.bindState.state
		}
		parent.ops = append(parent.ops, op)
	}
	parent.mu.Unlock()
}

func (b *txTraceBuffer) hasBinding(key string) bool {
	if _, exists := b.bindings[key]; exists {
		return true
	}
	if b.parent != nil {
		_, exists := b.parent.lookupTraceState(key)
		return exists
	}
	return false
}

func (b *txTraceBuffer) flush() {
	if b == nil || b.rec == nil {
		return
	}
	b.mu.Lock()
	if b.settled {
		b.mu.Unlock()
		b.rec.RecordError(fmt.Errorf("choreo/trace: flush called on settled transaction buffer"))
		return
	}
	b.settled = true
	ops := b.ops
	b.ops = nil
	b.bindings = nil
	parent := b.parent
	b.mu.Unlock()

	if len(ops) == 0 {
		return
	}
	if parent != nil {
		b.flushToParent(parent, ops)
		return
	}

	for _, op := range ops {
		b.applyOp(op)
	}
}

func (b *txTraceBuffer) applyOp(op txTraceOp) {
	if op.recordStep != nil {
		stepCopy := op.recordStep.step
		if len(stepCopy.Metadata) > 0 {
			stepCopy.Metadata = maps.Clone(stepCopy.Metadata)
		}
		stepCtx := choreo.WithTraceState(context.Background(), op.recordStep.state)
		b.rec.BoundedContext(op.recordStep.bc).RecordStep(stepCtx, &stepCopy)
		return
	}
	if op.bindState == nil {
		return
	}
	if op.bindState.bindIfAbsent {
		if _, exists := b.rec.LookupTraceState(op.bindState.key); exists {
			return
		}
	}
	b.rec.BindTraceState(op.bindState.key, op.bindState.state)
}

func (b *txTraceBuffer) discard() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.settled = true
	b.ops = nil
	b.bindings = nil
	b.mu.Unlock()
}

func traceBufferFromTx(tx pgx.Tx) *txTraceBuffer {
	if tx == nil {
		return nil
	}
	bt, ok := tx.(bufferedTx)
	if !ok {
		return nil
	}
	return bt.traceBuffer()
}

//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func forEventWithTx(ctx context.Context, tx pgx.Tx, rec *choreo.Recorder, pe store.PersistedEvent) context.Context {
	if buf := traceBufferFromTx(tx); buf != nil && pe.EventID != uuid.Nil() {
		evID := pe.EventID.String()
		if saved, ok := buf.lookupTraceState(evtKey(evID)); ok {
			if ctx == nil {
				ctx = context.Background()
			}
			existing, _ := choreo.TraceStateFromContext(ctx)
			traceID, flowKey := resolveEventBaseState(existing, persistedEventTraceID(pe))
			return choreo.WithTraceState(ctx, resolveCachedEventTraceState(traceID, evID, flowKey, saved))
		}
	}
	return ForEvent(ctx, rec, pe)
}

func prepareBufferedStep(
	ctx context.Context,
	step *choreo.Step,
) (parentState, childState choreo.TraceState, stepCopy choreo.Step) {
	parent, hasParent := choreo.TraceStateFromContext(ctx)
	stepID := strings.TrimSpace(step.StepID)
	if stepID == "" {
		stepID = uuid.New().String()
	}
	traceID := parent.TraceID
	if !hasParent || traceID == "" {
		traceID = uuid.New().String()
	}
	parentID := strings.TrimSpace(step.ParentID)
	if parentID == "" && hasParent {
		parentID = parent.CurrentStepID
	}
	flowKey := strings.TrimSpace(step.FlowKey)
	if flowKey == "" && hasParent {
		flowKey = parent.FlowKey
	}

	parentState = choreo.TraceState{
		TraceID:       traceID,
		CurrentStepID: parentID,
		FlowKey:       flowKey,
	}
	childState = choreo.TraceState{
		TraceID:       traceID,
		CurrentStepID: stepID,
		FlowKey:       flowKey,
	}
	stepCopy = *step
	stepCopy.StepID = stepID
	stepCopy.ParentID = parentID
	stepCopy.FlowKey = flowKey
	if len(step.Metadata) > 0 {
		stepCopy.Metadata = maps.Clone(step.Metadata)
	}
	return parentState, childState, stepCopy
}

func runBufferedStep(
	ctx context.Context,
	buf *txTraceBuffer,
	bc string,
	step *choreo.Step,
	bindKey string,
	fn func(context.Context) error,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	parentState, childState, stepCopy := prepareBufferedStep(ctx, step)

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
		settleBufferedStepFailure(&stepCopy, errText)
		buf.recordStep(bc, parentState, &stepCopy)
		if r != nil {
			panic(r)
		}
	}()

	err := fn(choreo.WithTraceState(ctx, childState))
	completed = true
	if err != nil {
		settleBufferedStepFailure(&stepCopy, err.Error())
	} else if stepCopy.Outcome == "" {
		stepCopy.Outcome = choreo.OutcomeSucceeded
	}
	buf.recordStep(bc, parentState, &stepCopy)
	if err == nil && bindKey != "" {
		buf.bindTraceStateIfAbsent(bindKey, childState)
	}
	return err
}

func settleBufferedStepFailure(step *choreo.Step, errText string) {
	step.Outcome = choreo.OutcomeRejected
	if step.Error == "" {
		step.Error = errText
	}
}

type tracedTx struct {
	pgx.Tx
	buf *txTraceBuffer
}

func (t *tracedTx) traceBuffer() *txTraceBuffer {
	return t.buf
}

func (t *tracedTx) Begin(ctx context.Context) (pgx.Tx, error) {
	sub, err := t.Tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return &tracedTx{
		Tx:  sub,
		buf: t.buf.child(),
	}, nil
}

func (t *tracedTx) Commit(ctx context.Context) error {
	if err := t.Tx.Commit(ctx); err != nil {
		t.buf.discard()
		return err
	}
	t.buf.flush()
	return nil
}

func (t *tracedTx) Rollback(ctx context.Context) error {
	t.buf.discard()
	return t.Tx.Rollback(ctx)
}

type tracedTxBeginner struct {
	rec   *choreo.Recorder
	inner cqrspostgres.TxBeginner
}

// WrapTxBeginner wraps inner so transactions returned by BeginTx buffer traced steps and
// TraceState bindings from transactional wrappers (EventStoreWrapper.Append,
// WrapInlineProjection, WrapInlineBatchProjection, WrapTxReactor, WrapTxProjection, and
// WrapTxBatchProjection) until tx.Commit returns nil. Rollbacks and failed commits discard
// all buffered operations.
func WrapTxBeginner(rec *choreo.Recorder, inner cqrspostgres.TxBeginner) cqrspostgres.TxBeginner {
	if rec == nil || inner == nil {
		return inner
	}
	return &tracedTxBeginner{rec: rec, inner: inner}
}

//nolint:gocritic // hugeParam: matches cqrspostgres.TxBeginner interface contract
func (w *tracedTxBeginner) BeginTx(ctx context.Context, txOptions pgx.TxOptions) (pgx.Tx, error) {
	tx, err := w.inner.BeginTx(ctx, txOptions)
	if err != nil {
		return nil, err
	}
	return &tracedTx{
		Tx:  tx,
		buf: newTxTraceBuffer(w.rec, nil),
	}, nil
}

type tracedPgxPool struct {
	consumer.PgxPool
	rec *choreo.Recorder
}

// WrapPgxPool wraps inner so transactions returned by BeginTx buffer traced steps and
// TraceState bindings from transactional wrappers until tx.Commit returns nil. All other
// consumer.PgxPool methods delegate directly to inner.
func WrapPgxPool(rec *choreo.Recorder, inner consumer.PgxPool) consumer.PgxPool {
	if rec == nil || inner == nil {
		return inner
	}
	return &tracedPgxPool{PgxPool: inner, rec: rec}
}

//nolint:gocritic // hugeParam: matches consumer.PgxPool interface contract
func (w *tracedPgxPool) BeginTx(ctx context.Context, txOptions pgx.TxOptions) (pgx.Tx, error) {
	tx, err := w.PgxPool.BeginTx(ctx, txOptions)
	if err != nil {
		return nil, err
	}
	return &tracedTx{
		Tx:  tx,
		buf: newTxTraceBuffer(w.rec, nil),
	}, nil
}
