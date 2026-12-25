package trace_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/cqrs/messaging"
	"eventsalsa.dev/store"
)

type fakeTx struct {
	pgx.Tx
	commitErr   error
	rollbackErr error
	beginErr    error
	committed   bool
	rolledBack  bool
	subTxs      []*fakeTx
}

func (f *fakeTx) Begin(context.Context) (pgx.Tx, error) {
	if f.beginErr != nil {
		return nil, f.beginErr
	}
	sub := &fakeTx{}
	f.subTxs = append(f.subTxs, sub)
	return sub, nil
}

func (f *fakeTx) Commit(context.Context) error {
	if f.commitErr != nil {
		return f.commitErr
	}
	f.committed = true
	return nil
}

func (f *fakeTx) Rollback(context.Context) error {
	f.rolledBack = true
	return f.rollbackErr
}

type fakeTxBeginner struct {
	nextTx   *fakeTx
	beginErr error
	calls    int
}

func (b *fakeTxBeginner) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) {
	b.calls++
	if b.beginErr != nil {
		return nil, b.beginErr
	}
	if b.nextTx != nil {
		tx := b.nextTx
		b.nextTx = nil
		return tx, nil
	}
	return &fakeTx{}, nil
}

type fakePgxPool struct {
	fakeTxBeginner
	execCalls int
}

func (p *fakePgxPool) Acquire(context.Context) (*pgxpool.Conn, error) { return nil, nil }

func (p *fakePgxPool) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	p.execCalls++
	return pgconn.CommandTag{}, nil
}

func (p *fakePgxPool) Query(context.Context, string, ...any) (pgx.Rows, error) { return nil, nil }
func (p *fakePgxPool) QueryRow(context.Context, string, ...any) pgx.Row        { return nil }

func TestWrapPgxPool_CommitRollbackAndDelegation(t *testing.T) {
	t.Parallel()

	rec := choreo.NewRecorder()
	rawPool := &fakePgxPool{}
	if got := trace.WrapPgxPool(nil, rawPool); got != rawPool {
		t.Fatal("expected inner returned when rec is nil")
	}
	pool := trace.WrapPgxPool(rec, rawPool)

	if _, err := pool.Exec(context.Background(), "SELECT 1"); err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if rawPool.execCalls != 1 {
		t.Fatalf("execCalls = %d, want 1", rawPool.execCalls)
	}

	wrappedStore := trace.WrapEventStore(rec, "ordering", &fakeEventStore{})
	tx, err := pool.BeginTx(context.Background(), pgx.TxOptions{})
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
		TraceID:       uuid.New().String(),
		CurrentStepID: "cmd-pool-1",
	})
	if _, err := wrappedStore.Append(ctx, tx, store.NoStream(), []store.Event{{
		EventID:      uuid.New(),
		StreamType:   "Order",
		StreamID:     "ord-pool-1",
		EventType:    "OrderPlaced",
		EventVersion: 1,
	}}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if got := len(rec.RawNodes()); got != 0 {
		t.Fatalf("expected 0 nodes before Commit, got %d", got)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if got := len(rec.RawNodes()); got != 1 {
		t.Fatalf("expected 1 node after Commit, got %d", got)
	}
}

func TestWrapTxBeginner_CommitFlushesAllTransactionalWrappers(t *testing.T) {
	t.Parallel()

	rec := choreo.NewRecorder()
	rawStore := &fakeEventStore{}
	wrappedStore := trace.WrapEventStore(rec, "ordering", rawStore)
	inlineProj := trace.WrapInlineProjection(rec, "ordering", "orders_inline", &fakeInlineProj{}, trace.WithProjectionName("inline_single"))
	inlineBatch := trace.WrapInlineBatchProjection(rec, "ordering", "orders_inline_batch", &fakeInlineBatchProj{}, trace.WithProjectionName("inline_batch"))
	txProj := trace.WrapTxProjection(rec, "ordering", &stubTxProj{}, trace.WithProjectionName("async_single"))
	txBatch := trace.WrapTxBatchProjection(rec, "ordering", &stubTxB{}, trace.WithProjectionName("async_batch"))

	var reactorSawTrace choreo.TraceState
	txReactor := trace.WrapTxReactor(rec, "payments", &stubTxReactor{
		name: "order_reactor",
		fn: func(ctx context.Context, _ pgx.Tx, _ store.PersistedEvent) error {
			reactorSawTrace, _ = choreo.TraceStateFromContext(ctx)
			return nil
		},
	}, trace.WithPolicyName("OrderPlacedPolicy"))

	rawBeginner := &fakeTxBeginner{}
	beginner := trace.WrapTxBeginner(rec, rawBeginner)

	tx, err := beginner.BeginTx(context.Background(), pgx.TxOptions{})
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}

	traceID := uuid.New().String()
	cmdStepID := "cmd-step-tx-1"
	rootCtx := choreo.WithTraceState(context.Background(), choreo.TraceState{
		TraceID: traceID,
		FlowKey: "tx-commit-flow",
	})
	rec.BoundedContext("ordering").RecordStep(rootCtx, &choreo.Step{
		StepID:  cmdStepID,
		Kind:    choreo.KindCommand,
		Name:    "PlaceOrder",
		FlowKey: "tx-commit-flow",
	})
	ctx := choreo.WithTraceState(rootCtx, choreo.TraceState{
		TraceID:       traceID,
		CurrentStepID: cmdStepID,
		FlowKey:       "tx-commit-flow",
	})
	beforeCount := len(rec.RawNodes())

	evID := uuid.New()
	res, err := wrappedStore.Append(ctx, tx, store.NoStream(), []store.Event{{
		EventID:      evID,
		StreamType:   "Order",
		StreamID:     "ord-tx-1",
		EventType:    "OrderPlaced",
		EventVersion: 1,
		TraceID:      store.NullString{String: traceID, Valid: true},
		CausationID:  store.NullString{String: cmdStepID, Valid: true},
	}})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	pe := res.Events[0]

	// Call downstream wrappers with bare Background context to verify in-tx TraceState lookup.
	if err := inlineProj.Handle(context.Background(), tx, pe); err != nil {
		t.Fatalf("inlineProj.Handle: %v", err)
	}
	if err := inlineBatch.Handle(context.Background(), tx, []store.PersistedEvent{pe}); err != nil {
		t.Fatalf("inlineBatch.Handle: %v", err)
	}
	if err := txProj.Handle(context.Background(), tx, pe); err != nil {
		t.Fatalf("txProj.Handle: %v", err)
	}
	if err := txBatch.Handle(context.Background(), tx, []store.PersistedEvent{pe}); err != nil {
		t.Fatalf("txBatch.Handle: %v", err)
	}
	if err := txReactor.React(context.Background(), tx, pe); err != nil {
		t.Fatalf("txReactor.React: %v", err)
	}

	// Nothing may be flushed to rec before Commit returns nil.
	if got := len(rec.RawNodes()); got != beforeCount {
		t.Fatalf("raw nodes before Commit = %d, want %d (uncommitted steps leaked)", got, beforeCount)
	}
	if _, ok := rec.LookupTraceState("evt:" + evID.String()); ok {
		t.Fatal("evtKey binding leaked into recorder before Commit")
	}
	if reactorSawTrace.TraceID != traceID || reactorSawTrace.FlowKey != "tx-commit-flow" {
		t.Fatalf("txReactor did not see in-tx event trace state: %+v", reactorSawTrace)
	}

	if err := tx.Commit(context.Background()); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	// Confirm evtKey and policyKey bindings are now visible on rec.
	evSt, ok := rec.LookupTraceState("evt:" + evID.String())
	if !ok || evSt.TraceID != traceID || evSt.CurrentStepID != evID.String() || evSt.FlowKey != "tx-commit-flow" {
		t.Fatalf("evtKey after Commit = (ok=%v, state=%+v)", ok, evSt)
	}
	polCtx := trace.ForMessageMetadata(context.Background(), rec, map[string]string{
		messaging.MetaEventID: evID.String(),
	}, trace.WithPolicy("payments", "OrderPlacedPolicy"))
	polSt, ok := choreo.TraceStateFromContext(polCtx)
	if !ok || polSt.CurrentStepID != reactorSawTrace.CurrentStepID || polSt.TraceID != traceID {
		t.Fatalf("policyKey after Commit = (ok=%v, state=%+v), want step %q", ok, polSt, reactorSawTrace.CurrentStepID)
	}

	snap, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	byName := make(map[string]choreo.Node, len(snap.Nodes))
	for _, n := range snap.Nodes {
		byName[n.Name] = n
	}
	for _, name := range []string{"OrderPlaced", "inline_single", "inline_batch", "async_single", "async_batch", "OrderPlacedPolicy"} {
		n, exists := byName[name]
		if !exists {
			t.Fatalf("missing flushed node %q in %+v", name, snap.Nodes)
		}
		if n.Outcome != choreo.OutcomeSucceeded {
			t.Fatalf("node %q outcome = %q, want succeeded", name, n.Outcome)
		}
	}
	if byName["OrderPlaced"].ParentID != byName["PlaceOrder"].ID {
		t.Fatalf("OrderPlaced ParentID = %q, want %q", byName["OrderPlaced"].ParentID, byName["PlaceOrder"].ID)
	}
	for _, name := range []string{"inline_single", "inline_batch", "async_single", "async_batch", "OrderPlacedPolicy"} {
		if byName[name].ParentID != byName["OrderPlaced"].ID {
			t.Fatalf("%s ParentID = %q, want %q", name, byName[name].ParentID, byName["OrderPlaced"].ID)
		}
	}
}

func TestWrapTxBeginner_RollbackDiscardsPhantomSteps(t *testing.T) {
	t.Parallel()

	rec := choreo.NewRecorder()
	rawStore := &fakeEventStore{}
	wrappedStore := trace.WrapEventStore(rec, "ordering", rawStore)
	boom := errors.New("inline projection constraint violation")
	failingInline := trace.WrapInlineProjection(rec, "ordering", "orders_inline", &errInlineProj{err: boom})

	rawTx := &fakeTx{}
	beginner := trace.WrapTxBeginner(rec, &fakeTxBeginner{nextTx: rawTx})
	tx, err := beginner.BeginTx(context.Background(), pgx.TxOptions{})
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}

	evID := uuid.New()
	traceID := uuid.New().String()
	ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
		TraceID:       traceID,
		CurrentStepID: "cmd-rb-1",
		FlowKey:       "tx-rollback-flow",
	})
	res, err := wrappedStore.Append(ctx, tx, store.NoStream(), []store.Event{{
		EventID:      evID,
		StreamType:   "Order",
		StreamID:     "ord-rb-1",
		EventType:    "OrderPlaced",
		EventVersion: 1,
		TraceID:      store.NullString{String: traceID, Valid: true},
	}})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := failingInline.Handle(ctx, tx, res.Events[0]); !errors.Is(err, boom) {
		t.Fatalf("failingInline.Handle err = %v, want %v", err, boom)
	}
	if err := tx.Rollback(context.Background()); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if !rawTx.rolledBack {
		t.Fatal("expected inner tx Rollback to be called")
	}
	if got := len(rec.RawNodes()); got != 0 {
		t.Fatalf("expected 0 raw nodes after rollback, got %d: %+v", got, rec.RawNodes())
	}
	if _, ok := rec.LookupTraceState("evt:" + evID.String()); ok {
		t.Fatal("evtKey must not be bound after rollback")
	}
}

func TestWrapTxBeginner_FailedCommitDiscardsPhantomStepsAndPolicyKey(t *testing.T) {
	t.Parallel()

	rec := choreo.NewRecorder()
	rawStore := &fakeEventStore{}
	wrappedStore := trace.WrapEventStore(rec, "ordering", rawStore)
	txReactor := trace.WrapTxReactor(rec, "payments", &stubTxReactor{
		name: "order_reactor",
		fn:   func(context.Context, pgx.Tx, store.PersistedEvent) error { return nil },
	}, trace.WithPolicyName("OrderPlacedPolicy"))

	commitErr := errors.New("ERROR: could not serialize access due to concurrent update (SQLSTATE 40001)")
	rawTx := &fakeTx{commitErr: commitErr}
	beginner := trace.WrapTxBeginner(rec, &fakeTxBeginner{nextTx: rawTx})
	tx, err := beginner.BeginTx(context.Background(), pgx.TxOptions{})
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}

	evID := uuid.New()
	traceID := uuid.New().String()
	ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
		TraceID:       traceID,
		CurrentStepID: "cmd-fail-commit",
		FlowKey:       "tx-commit-fail",
	})
	res, err := wrappedStore.Append(ctx, tx, store.NoStream(), []store.Event{{
		EventID:      evID,
		StreamType:   "Order",
		StreamID:     "ord-fc-1",
		EventType:    "OrderPlaced",
		EventVersion: 1,
		TraceID:      store.NullString{String: traceID, Valid: true},
	}})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := txReactor.React(ctx, tx, res.Events[0]); err != nil {
		t.Fatalf("txReactor.React: %v", err)
	}
	if err := tx.Commit(context.Background()); !errors.Is(err, commitErr) {
		t.Fatalf("Commit err = %v, want %v", err, commitErr)
	}
	if got := len(rec.RawNodes()); got != 0 {
		t.Fatalf("expected 0 raw nodes after failed Commit, got %d: %+v", got, rec.RawNodes())
	}
	if _, ok := rec.LookupTraceState("evt:" + evID.String()); ok {
		t.Fatal("evtKey must not be bound after failed Commit")
	}
	polCtx := trace.ForMessageMetadata(context.Background(), rec, map[string]string{
		messaging.MetaEventID: evID.String(),
	}, trace.WithPolicy("payments", "OrderPlacedPolicy"))
	if polSt, ok := choreo.TraceStateFromContext(polCtx); ok && polSt.CurrentStepID != evID.String() {
		t.Fatalf("policyKey must not be bound after failed Commit, got state=%+v (want fallback to event %q)", polSt, evID.String())
	}
}

func TestWrapTxBeginner_SavepointNestedBeginSemantics(t *testing.T) {
	t.Parallel()

	t.Run("committed savepoint discarded when outer rolls back", func(t *testing.T) {
		t.Parallel()

		rec := choreo.NewRecorder()
		wrappedStore := trace.WrapEventStore(rec, "ordering", &fakeEventStore{})
		beginner := trace.WrapTxBeginner(rec, &fakeTxBeginner{})

		outer, err := beginner.BeginTx(context.Background(), pgx.TxOptions{})
		if err != nil {
			t.Fatalf("BeginTx: %v", err)
		}
		sub, err := outer.Begin(context.Background())
		if err != nil {
			t.Fatalf("outer.Begin: %v", err)
		}

		ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       uuid.New().String(),
			CurrentStepID: "cmd-sp-1",
		})
		if _, err := wrappedStore.Append(ctx, sub, store.NoStream(), []store.Event{{
			EventID:      uuid.New(),
			StreamType:   "Order",
			StreamID:     "ord-sp-1",
			EventType:    "SavepointEvent",
			EventVersion: 1,
		}}); err != nil {
			t.Fatalf("Append sub: %v", err)
		}
		if err := sub.Commit(context.Background()); err != nil {
			t.Fatalf("sub.Commit: %v", err)
		}
		if got := len(rec.RawNodes()); got != 0 {
			t.Fatalf("savepoint commit must not flush before outer commit, got %d", got)
		}
		if err := outer.Rollback(context.Background()); err != nil {
			t.Fatalf("outer.Rollback: %v", err)
		}
		if got := len(rec.RawNodes()); got != 0 {
			t.Fatalf("expected 0 nodes after outer rollback, got %d", got)
		}
	})

	t.Run("rolled back savepoint keeps outer ops on commit", func(t *testing.T) {
		t.Parallel()

		rec := choreo.NewRecorder()
		wrappedStore := trace.WrapEventStore(rec, "ordering", &fakeEventStore{})
		beginner := trace.WrapTxBeginner(rec, &fakeTxBeginner{})

		outer, err := beginner.BeginTx(context.Background(), pgx.TxOptions{})
		if err != nil {
			t.Fatalf("BeginTx: %v", err)
		}
		ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
			TraceID:       uuid.New().String(),
			CurrentStepID: "cmd-sp-2",
		})
		if _, err := wrappedStore.Append(ctx, outer, store.NoStream(), []store.Event{{
			EventID:      uuid.New(),
			StreamType:   "Order",
			StreamID:     "ord-sp-2",
			EventType:    "OuterEvent",
			EventVersion: 1,
		}}); err != nil {
			t.Fatalf("Append outer: %v", err)
		}

		sub, err := outer.Begin(context.Background())
		if err != nil {
			t.Fatalf("outer.Begin: %v", err)
		}
		if _, err := wrappedStore.Append(ctx, sub, store.NoStream(), []store.Event{{
			EventID:      uuid.New(),
			StreamType:   "Order",
			StreamID:     "ord-sp-2",
			EventType:    "DiscardedSavepointEvent",
			EventVersion: 1,
		}}); err != nil {
			t.Fatalf("Append sub: %v", err)
		}
		if err := sub.Rollback(context.Background()); err != nil {
			t.Fatalf("sub.Rollback: %v", err)
		}
		if err := outer.Commit(context.Background()); err != nil {
			t.Fatalf("outer.Commit: %v", err)
		}

		raw := rec.RawNodes()
		if len(raw) != 1 || raw[0].Name != "OuterEvent" {
			t.Fatalf("got raw nodes %+v, want only [OuterEvent]", raw)
		}
	})
}

func TestWrapTxBeginner_ConcurrentWritesAndNilSafety(t *testing.T) {
	t.Parallel()

	rec := choreo.NewRecorder()
	rawBeginner := &fakeTxBeginner{}
	if got := trace.WrapTxBeginner(nil, rawBeginner); got != rawBeginner {
		t.Fatal("expected inner returned when rec is nil")
	}
	if got := trace.WrapTxBeginner(rec, nil); got != nil {
		t.Fatal("expected nil returned when inner is nil")
	}
	if got := trace.WrapPgxPool(rec, nil); got != nil {
		t.Fatal("expected nil returned when pool is nil")
	}

	wrappedStore := trace.WrapEventStore(rec, "ordering", &fakeEventStore{})
	beginner := trace.WrapTxBeginner(rec, rawBeginner)
	tx, err := beginner.BeginTx(context.Background(), pgx.TxOptions{})
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}

	const writers = 8
	var wg sync.WaitGroup
	wg.Add(writers)
	for range writers {
		go func() {
			defer wg.Done()
			ctx := choreo.WithTraceState(context.Background(), choreo.TraceState{
				TraceID:       uuid.New().String(),
				CurrentStepID: "cmd-conc",
			})
			if _, appendErr := wrappedStore.Append(ctx, tx, store.NoStream(), []store.Event{{
				EventID:      uuid.New(),
				StreamType:   "Order",
				StreamID:     "ord-conc",
				EventType:    "OrderPlaced",
				EventVersion: 1,
			}}); appendErr != nil {
				t.Errorf("Append: %v", appendErr)
			}
		}()
	}
	wg.Wait()
	if got := len(rec.RawNodes()); got != 0 {
		t.Fatalf("expected 0 nodes before Commit, got %d", got)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if got := len(rec.RawNodes()); got != writers {
		t.Fatalf("expected %d nodes after Commit, got %d", writers, got)
	}
}

type errInlineProj struct {
	err error
}

func (*errInlineProj) Name() string { return "failing_inline" }

//nolint:gocritic // interface method signature requires value store.PersistedEvent
func (e *errInlineProj) Handle(context.Context, pgx.Tx, store.PersistedEvent) error {
	return e.err
}
