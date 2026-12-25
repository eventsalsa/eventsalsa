package consumer

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/store"
)

func newDetachedTestDaemon(t *testing.T, state *stubDBState, storeStub *stubConsumerStore) *Daemon {
	t.Helper()

	cfg := DefaultConfig()
	cfg.BatchSize = 10
	return &Daemon{
		id:     uuid.MustParse(state.ownerID),
		db:     openStubDB(t, state),
		store:  storeStub,
		config: cfg,
	}
}

func TestProcessDetachedBatchCommitsCheckpoint(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	projection := &stubDetachedProjection{name: "detached-orders"}
	entry := registrationForTest(t, projection)
	daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

	target := store.Cursor{TransactionID: 10, GlobalPosition: 2}
	plan := batchPlan{
		checkpoint: store.Cursor{},
		target:     target,
		rows: []store.PersistedEvent{
			unitTestEvent(1, "order"),
			unitTestEvent(2, "order"),
		},
	}

	result, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan)
	if err != nil {
		t.Fatalf("processDetachedBatch() error = %v", err)
	}
	if !result.progressed || result.checkpoint != target {
		t.Fatalf("result = %#v, want progressed checkpoint %+v", result, target)
	}
	if len(projection.handled) != 2 {
		t.Fatalf("handled = %d, want 2", len(projection.handled))
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.commitCalls != 1 {
		t.Fatalf("commitCalls = %d, want 1", state.commitCalls)
	}
}

func TestProcessDetachedBatchApplyErrorSkipsCheckpoint(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	projection := &stubDetachedProjection{name: "detached-orders", err: errors.New("destination down")}
	entry := registrationForTest(t, projection)
	daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

	plan := batchPlan{
		checkpoint: store.Cursor{},
		target:     store.Cursor{TransactionID: 10, GlobalPosition: 1},
		rows:       []store.PersistedEvent{unitTestEvent(1, "order")},
	}

	if _, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan); err == nil {
		t.Fatal("processDetachedBatch() error = nil, want destination error")
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.beginCalls != 0 {
		t.Fatalf("beginCalls = %d, want 0 (no checkpoint transaction when the apply fails)", state.beginCalls)
	}
	if state.commitCalls != 0 {
		t.Fatalf("commitCalls = %d, want 0", state.commitCalls)
	}
}

func TestProcessDetachedBatchCheckpointMoved(t *testing.T) {
	instanceID := uuid.New()
	movedCursor := store.Cursor{TransactionID: 20, GlobalPosition: 5}
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true, checkpoint: movedCursor}
	projection := &stubDetachedProjection{name: "detached-orders"}
	entry := registrationForTest(t, projection)
	daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

	plan := batchPlan{
		checkpoint: store.Cursor{},
		target:     store.Cursor{TransactionID: 10, GlobalPosition: 1},
		rows:       []store.PersistedEvent{unitTestEvent(1, "order")},
	}

	result, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan)
	if err != nil {
		t.Fatalf("processDetachedBatch() error = %v", err)
	}
	if result.progressed {
		t.Fatal("progressed = true, want false when the checkpoint moved")
	}
	if !result.checkpointMoved || result.checkpoint != movedCursor {
		t.Fatalf("result = %#v, want checkpointMoved at %+v", result, movedCursor)
	}
	if len(projection.handled) != 1 {
		t.Fatalf("handled = %d, want 1 (apply happens before the checkpoint check)", len(projection.handled))
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.commitCalls != 0 {
		t.Fatalf("commitCalls = %d, want 0", state.commitCalls)
	}
}

// TestDetachedApplyContextIsCappedByBatchDeadline pins the min() rule: a
// generous apply timeout still cannot outlive the batch deadline.
func TestDetachedApplyContextIsCappedByBatchDeadline(t *testing.T) {
	cfg := DefaultConfig()
	cfg.DetachedApplyTimeout = time.Hour
	daemon := &Daemon{config: cfg}

	base, cancelBase := context.WithTimeout(context.Background(), time.Second)
	defer cancelBase()

	ctx, cancel := daemon.detachedApplyContext(base)
	defer cancel()

	baseDeadline, ok := base.Deadline()
	if !ok {
		t.Fatal("base context has no deadline")
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("apply context has no deadline")
	}
	if deadline.After(baseDeadline) {
		t.Fatalf("apply deadline = %v, want at or before the batch deadline %v", deadline, baseDeadline)
	}
}

func TestPhaseContextsReturnBaseWithoutTimeout(t *testing.T) {
	cfg := DefaultConfig()
	cfg.DetachedApplyTimeout = 0
	cfg.CheckpointTimeout = 0
	daemon := &Daemon{config: cfg}
	base := context.Background()

	applyCtx, cancelApply := daemon.detachedApplyContext(base)
	defer cancelApply()
	if applyCtx != base {
		t.Fatal("detachedApplyContext() = new context, want the base context when no timeout is configured")
	}

	checkpointCtx, cancelCheckpoint := daemon.checkpointContext(base)
	defer cancelCheckpoint()
	if checkpointCtx != base {
		t.Fatal("checkpointContext() = new context, want the base context when no timeout is configured")
	}
}

// TestProcessDetachedBatchCheckpointContextOutlivesBatchContext models a
// detached handler that consumes the whole batch budget: the batch context is
// already canceled when the apply returns, yet the checkpoint still commits
// because it runs on its own budget rooted in the processing context.
func TestProcessDetachedBatchCheckpointContextOutlivesBatchContext(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	projection := &stubDetachedProjection{name: "detached-orders"}
	entry := registrationForTest(t, projection)
	daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

	batchCtx, cancelBatch := context.WithCancel(context.Background())
	cancelBatch()

	target := store.Cursor{TransactionID: 10, GlobalPosition: 1}
	plan := batchPlan{
		checkpoint: store.Cursor{},
		target:     target,
		rows:       []store.PersistedEvent{unitTestEvent(1, "order")},
	}

	result, err := daemon.processDetachedBatch(context.Background(), batchCtx, entry, &plan)
	if err != nil {
		t.Fatalf("processDetachedBatch() error = %v, want a committed checkpoint on an independent context", err)
	}
	if !result.progressed || result.checkpoint != target {
		t.Fatalf("result = %#v, want progressed checkpoint %+v", result, target)
	}
	if !errors.Is(projection.ctxErr, context.Canceled) {
		t.Fatalf("apply context error = %v, want context.Canceled (apply is bounded by the batch context)", projection.ctxErr)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if len(state.beginCtxErrs) != 1 {
		t.Fatalf("checkpoint BeginTx calls = %d, want 1", len(state.beginCtxErrs))
	}
	if err := state.beginCtxErrs[0]; err != nil {
		t.Fatalf("checkpoint context error = %v, want nil (checkpoint must not inherit the batch deadline)", err)
	}
}

// TestProcessDetachedBatchCheckpointContextFollowsParent proves the checkpoint
// phase is rooted in the processing context by canceling that context.
func TestProcessDetachedBatchCheckpointContextFollowsParent(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	projection := &stubDetachedProjection{name: "detached-orders"}
	entry := registrationForTest(t, projection)
	daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

	parentCtx, cancelParent := context.WithCancel(context.Background())
	cancelParent()

	plan := batchPlan{
		checkpoint: store.Cursor{},
		target:     store.Cursor{TransactionID: 10, GlobalPosition: 1},
		rows:       []store.PersistedEvent{unitTestEvent(1, "order")},
	}

	if _, err := daemon.processDetachedBatch(parentCtx, context.Background(), entry, &plan); err != nil {
		t.Fatalf("processDetachedBatch() error = %v", err)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if len(state.beginCtxErrs) != 1 {
		t.Fatalf("checkpoint BeginTx calls = %d, want 1", len(state.beginCtxErrs))
	}
	if !errors.Is(state.beginCtxErrs[0], context.Canceled) {
		t.Fatalf("checkpoint context error = %v, want context.Canceled", state.beginCtxErrs[0])
	}
}

// TestProcessDetachedBatchOwnershipLostAfterApply guards the post-apply
// checkpoint path: ownership lost during the checkpoint must still surface as
// errOwnershipLost so the loop stops the projection.
func TestProcessDetachedBatchOwnershipLostAfterApply(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: false}
	projection := &stubDetachedProjection{name: "detached-orders"}
	entry := registrationForTest(t, projection)
	daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

	plan := batchPlan{
		checkpoint: store.Cursor{},
		target:     store.Cursor{TransactionID: 10, GlobalPosition: 1},
		rows:       []store.PersistedEvent{unitTestEvent(1, "order")},
	}

	_, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan)
	if !errors.Is(err, errOwnershipLost) {
		t.Fatalf("error = %v, want errOwnershipLost", err)
	}
	if len(projection.handled) != 1 {
		t.Fatalf("handled = %d, want 1 (the apply completes before ownership is checked)", len(projection.handled))
	}
}

func TestProcessDetachedBatchSerializationRetryAppliesOnce(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{
		ownerID:      instanceID.String(),
		ownerValid:   true,
		commitErrors: []error{&pgconn.PgError{Code: "40001"}, nil},
	}
	projection := &stubDetachedProjection{name: "detached-orders"}
	entry := registrationForTest(t, projection)
	daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

	plan := batchPlan{
		checkpoint: store.Cursor{},
		target:     store.Cursor{TransactionID: 10, GlobalPosition: 2},
		rows:       []store.PersistedEvent{unitTestEvent(2, "order")},
	}

	result, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan)
	if err != nil {
		t.Fatalf("processDetachedBatch() error = %v", err)
	}
	if !result.progressed {
		t.Fatalf("progressed = false, want true after retry; result=%#v", result)
	}
	if len(projection.handled) != 1 {
		t.Fatalf("handled = %d, want 1 (apply must not repeat on checkpoint serialization retry)", len(projection.handled))
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.commitCalls != 2 {
		t.Fatalf("commitCalls = %d, want 2 (one failed and one successful checkpoint commit)", state.commitCalls)
	}
}

func TestProcessDetachedBatchPartialCommit_ReactorSavesPrefixAndIsolatesFailingEvent(t *testing.T) {
	instanceID := uuid.New()
	startCP := store.Cursor{TransactionID: 9, GlobalPosition: 99}
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true, checkpoint: startCP}
	failErr := errors.New("webhook timed out")
	reactor := &stubReactor{
		name:    "reactor-orders",
		errByID: map[int64]error{3: failErr},
	}
	entry := registrationForTest(t, reactor)
	daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

	rows := []store.PersistedEvent{
		{GlobalPosition: 1, TransactionID: 10, StreamType: "order"},
		{GlobalPosition: 2, TransactionID: 10, StreamType: "order"},
		{GlobalPosition: 3, TransactionID: 11, StreamType: "order"},
		{GlobalPosition: 4, TransactionID: 11, StreamType: "order"},
	}
	plan := batchPlan{
		checkpoint: startCP,
		target:     store.Cursor{TransactionID: 11, GlobalPosition: 4},
		rows:       rows,
	}

	_, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan)
	if !errors.Is(err, failErr) {
		t.Fatalf("error = %v, want %v", err, failErr)
	}

	var failedBatch *batchError
	if !errors.As(err, &failedBatch) {
		t.Fatalf("expected *batchError, got %T", err)
	}
	if !failedBatch.hasCommitted {
		t.Fatal("hasCommitted = false, want true")
	}
	wantCommitted := store.Cursor{TransactionID: 10, GlobalPosition: 2}
	if failedBatch.committed != wantCommitted {
		t.Fatalf("committed = %+v, want %+v", failedBatch.committed, wantCommitted)
	}
	if failedBatch.handledBefore != 2 {
		t.Fatalf("handledBefore = %d, want 2", failedBatch.handledBefore)
	}
	if len(failedBatch.rows) != 1 || failedBatch.rows[0].GlobalPosition != 3 {
		t.Fatalf("failedBatch.rows = %+v, want single isolated event pos 3", failedBatch.rows)
	}
	if wantTarget := (store.Cursor{TransactionID: 11, GlobalPosition: 3}); failedBatch.target != wantTarget {
		t.Fatalf("failedBatch.target = %+v, want %+v", failedBatch.target, wantTarget)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.commitCalls != 1 {
		t.Fatalf("commitCalls = %d, want 1 prefix commit", state.commitCalls)
	}
	if state.execCalls != 1 || state.execArgs[0][1] != "10" || state.execArgs[0][2] != int64(2) {
		t.Fatalf("execArgs = %#v, want prefix checkpoint [reactor-orders 10 2]", state.execArgs)
	}
}

func TestProcessDetachedBatchPartialCommit_IndexZeroSkipsPrefixCommit(t *testing.T) {
	instanceID := uuid.New()
	state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
	failErr := errors.New("boom")
	reactor := &stubReactor{
		name:    "reactor-orders",
		errByID: map[int64]error{1: failErr},
	}
	entry := registrationForTest(t, reactor)
	daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

	plan := batchPlan{
		checkpoint: store.Cursor{},
		target:     store.Cursor{TransactionID: 11, GlobalPosition: 2},
		rows: []store.PersistedEvent{
			{GlobalPosition: 1, TransactionID: 10, StreamType: "order"},
			{GlobalPosition: 2, TransactionID: 11, StreamType: "order"},
		},
	}

	_, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan)
	if !errors.Is(err, failErr) {
		t.Fatalf("error = %v, want %v", err, failErr)
	}

	var failedBatch *batchError
	if !errors.As(err, &failedBatch) {
		t.Fatalf("expected *batchError, got %T", err)
	}
	if failedBatch.hasCommitted {
		t.Fatal("hasCommitted = true, want false when index 0 fails")
	}
	if len(failedBatch.rows) != 1 || failedBatch.rows[0].GlobalPosition != 1 {
		t.Fatalf("failedBatch.rows = %+v, want single event pos 1", failedBatch.rows)
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.beginCalls != 0 {
		t.Fatalf("beginCalls = %d, want 0 when no prefix succeeded", state.beginCalls)
	}
}

func TestProcessDetachedBatchPartialCommit_FilteredInterleavedRowsMapOrigIndex(t *testing.T) {
	t.Run("commits through interleaved filtered row before failing event", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
		failErr := errors.New("failed order")
		reactor := &stubReactor{
			name:    "filtered-reactor",
			errByID: map[int64]error{12: failErr},
		}
		entry := registrationForTest(t, reactor, OnStreamTypes("Order"))
		daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

		plan := batchPlan{
			checkpoint: store.Cursor{},
			target:     store.Cursor{TransactionID: 23, GlobalPosition: 13},
			rows: []store.PersistedEvent{
				{GlobalPosition: 10, TransactionID: 20, StreamType: "Order"},
				{GlobalPosition: 11, TransactionID: 21, StreamType: "User"},
				{GlobalPosition: 12, TransactionID: 22, StreamType: "Order"},
				{GlobalPosition: 13, TransactionID: 23, StreamType: "Order"},
			},
		}

		_, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan)
		if !errors.Is(err, failErr) {
			t.Fatalf("error = %v, want %v", err, failErr)
		}

		var failedBatch *batchError
		if !errors.As(err, &failedBatch) {
			t.Fatalf("expected *batchError, got %T", err)
		}
		if failedBatch.committed != (store.Cursor{TransactionID: 21, GlobalPosition: 11}) {
			t.Fatalf("committed = %+v, want interleaved User row {21, 11}", failedBatch.committed)
		}
		if failedBatch.handledBefore != 1 {
			t.Fatalf("handledBefore = %d, want 1", failedBatch.handledBefore)
		}
		if len(failedBatch.rows) != 1 || failedBatch.rows[0].GlobalPosition != 12 {
			t.Fatalf("failedBatch.rows = %+v, want isolated Order pos 12", failedBatch.rows)
		}
	})

	t.Run("skips prefix tx if first matching event fails after filtered leading rows", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
		failErr := errors.New("failed first order")
		reactor := &stubReactor{
			name:    "filtered-reactor",
			errByID: map[int64]error{11: failErr},
		}
		entry := registrationForTest(t, reactor, OnStreamTypes("Order"))
		daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

		plan := batchPlan{
			checkpoint: store.Cursor{},
			target:     store.Cursor{TransactionID: 22, GlobalPosition: 12},
			rows: []store.PersistedEvent{
				{GlobalPosition: 10, TransactionID: 20, StreamType: "User"},
				{GlobalPosition: 11, TransactionID: 21, StreamType: "Order"},
				{GlobalPosition: 12, TransactionID: 22, StreamType: "Order"},
			},
		}

		_, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan)
		if !errors.Is(err, failErr) {
			t.Fatalf("error = %v, want %v", err, failErr)
		}

		var failedBatch *batchError
		if !errors.As(err, &failedBatch) {
			t.Fatalf("expected *batchError, got %T", err)
		}
		if failedBatch.hasCommitted {
			t.Fatal("hasCommitted = true, want false when no matching event succeeded")
		}
		if len(failedBatch.rows) != 1 || failedBatch.rows[0].GlobalPosition != 11 {
			t.Fatalf("failedBatch.rows = %+v, want isolated Order pos 11", failedBatch.rows)
		}
		if state.beginCalls != 0 {
			t.Fatalf("beginCalls = %d, want 0", state.beginCalls)
		}
	})
}

func TestProcessDetachedBatchPartialCommit_PrefixRaceOutcomes(t *testing.T) {
	t.Run("ownership lost during prefix commit", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: false}
		reactor := &stubReactor{
			name:    "reactor-race",
			errByID: map[int64]error{2: errors.New("fail")},
		}
		entry := registrationForTest(t, reactor)
		daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

		plan := batchPlan{
			checkpoint: store.Cursor{},
			target:     store.Cursor{TransactionID: 10, GlobalPosition: 2},
			rows: []store.PersistedEvent{
				{GlobalPosition: 1, TransactionID: 10, StreamType: "order"},
				{GlobalPosition: 2, TransactionID: 10, StreamType: "order"},
			},
		}

		_, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan)
		if !errors.Is(err, errOwnershipLost) {
			t.Fatalf("error = %v, want errOwnershipLost", err)
		}
	})

	t.Run("checkpoint moved during prefix commit", func(t *testing.T) {
		instanceID := uuid.New()
		moved := store.Cursor{TransactionID: 20, GlobalPosition: 99}
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true, checkpoint: moved}
		reactor := &stubReactor{
			name:    "reactor-race",
			errByID: map[int64]error{2: errors.New("fail")},
		}
		entry := registrationForTest(t, reactor)
		daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

		plan := batchPlan{
			checkpoint: store.Cursor{},
			target:     store.Cursor{TransactionID: 10, GlobalPosition: 2},
			rows: []store.PersistedEvent{
				{GlobalPosition: 1, TransactionID: 10, StreamType: "order"},
				{GlobalPosition: 2, TransactionID: 10, StreamType: "order"},
			},
		}

		res, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan)
		if err != nil {
			t.Fatalf("error = %v, want nil checkpointMoved", err)
		}
		if !res.checkpointMoved || res.checkpoint != moved {
			t.Fatalf("res = %#v, want checkpointMoved at %+v", res, moved)
		}
	})
}

func TestProcessDetachedBatchPartialCommit_OptInVsDefaultProjection(t *testing.T) {
	failErr := errors.New("apply failed")
	proj := &errAtPosDetachedProjection{name: "det-proj", failPos: 2, err: failErr}

	t.Run("default DetachedProjection preserves whole batch error", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
		entry := registrationForTest(t, proj)
		daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

		plan := batchPlan{
			checkpoint: store.Cursor{},
			target:     store.Cursor{TransactionID: 10, GlobalPosition: 2},
			rows: []store.PersistedEvent{
				{GlobalPosition: 1, TransactionID: 10, StreamType: "order"},
				{GlobalPosition: 2, TransactionID: 10, StreamType: "order"},
			},
		}

		_, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan)
		var failedBatch *batchError
		if !errors.As(err, &failedBatch) {
			t.Fatalf("expected *batchError, got %T", err)
		}
		if len(failedBatch.rows) != 2 || failedBatch.hasCommitted {
			t.Fatalf("default DetachedProjection got rows=%d hasCommitted=%v, want full batch 2 and false", len(failedBatch.rows), failedBatch.hasCommitted)
		}
		if state.beginCalls != 0 {
			t.Fatalf("beginCalls = %d, want 0", state.beginCalls)
		}
	})

	t.Run("WithPartialBatchCommit commits prefix cleanly", func(t *testing.T) {
		instanceID := uuid.New()
		state := &stubDBState{ownerID: instanceID.String(), ownerValid: true}
		entry := registrationForTest(t, proj, WithPartialBatchCommit())
		daemon := newDetachedTestDaemon(t, state, &stubConsumerStore{})

		plan := batchPlan{
			checkpoint: store.Cursor{},
			target:     store.Cursor{TransactionID: 10, GlobalPosition: 2},
			rows: []store.PersistedEvent{
				{GlobalPosition: 1, TransactionID: 10, StreamType: "order"},
				{GlobalPosition: 2, TransactionID: 10, StreamType: "order"},
			},
		}

		_, err := daemon.processDetachedBatch(context.Background(), context.Background(), entry, &plan)
		var failedBatch *batchError
		if !errors.As(err, &failedBatch) {
			t.Fatalf("expected *batchError, got %T", err)
		}
		if !failedBatch.hasCommitted || failedBatch.committed.GlobalPosition != 1 || len(failedBatch.rows) != 1 {
			t.Fatalf("opt-in partial commit got %+v, want committed pos 1 and 1 isolated row", failedBatch)
		}
	})
}

type errAtPosDetachedProjection struct {
	name    string
	failPos int64
	err     error
}

func (p *errAtPosDetachedProjection) Name() string { return p.name }

//nolint:gocritic // hugeParam: implements DetachedProjection contract
func (p *errAtPosDetachedProjection) Handle(_ context.Context, event store.PersistedEvent) error {
	if event.GlobalPosition == p.failPos {
		return p.err
	}
	return nil
}
