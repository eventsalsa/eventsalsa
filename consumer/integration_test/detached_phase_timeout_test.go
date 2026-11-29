//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"

	consumerpkg "eventsalsa.dev/consumer"
)

// This file covers the phase budgets of a detached projection: the batch
// probe and the external apply are bounded by BatchTimeout and
// DetachedApplyTimeout, while the post-apply checkpoint phase is bounded by
// CheckpointTimeout rooted in the long-lived processing context.
//
// Matrix coverage:
//
//	Q1/Q2  budgeted apply on both detached shapes
//	Q3/Q7  apply overruns BatchTimeout; the checkpoint context stays live and commits
//	Q4/Q5  DetachedApplyTimeout cancels the apply early; the projection recovers
//	Q8     a blocked checkpoint write is canceled by CheckpointTimeout
//	Q9     a checkpoint blocked on a row lock is bounded and recovers
//	Q17    an empty window applies nothing and opens no checkpoint transaction
//
// Q6 (BatchTimeout caps the apply), Q12 (serialization retry), Q13 (ownership
// lost after the apply), Q15 (partial apply), and Q16 (transactional path
// unchanged) are covered by the existing detached and timeout tests.

// setupPhaseTest prepares the isolated schema and returns the control pool. The
// teardown is registered before the daemon starts, so cleanups run in reverse
// and a failing test stops the daemon before the pools close. Closing a pool
// first would block on the daemon's live connections.
func setupPhaseTest(t *testing.T) *pgxpool.Pool {
	t.Helper()

	controlDB := openTestDB(t)
	setupSchema(t, controlDB)
	t.Cleanup(func() {
		cleanupTables(t, controlDB)
		controlDB.Close()
	})

	return controlDB
}

// openPhaseTestPool opens the pool the daemon uses and registers its teardown
// after the schema teardown.
func openPhaseTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	pool := openTestDBWithMaxConns(t, 8)
	t.Cleanup(func() {
		pool.Close()
	})

	return pool
}

// TestDetachedPhase_BudgetedApplyCommitsOnBothShapes is the Q1/Q2 baseline: the
// new phase budgets must not disturb the happy path for either detached shape.
func TestDetachedPhase_BudgetedApplyCommitsOnBothShapes(t *testing.T) {
	controlDB := setupPhaseTest(t)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	perEvent := &scriptedDetachedProjection{
		name:       "detached-phase-per-event",
		entered:    make(chan struct{}, 64),
		applyDelay: 50 * time.Millisecond,
	}
	perBatch := &scriptedDetachedBatchProjection{
		name:       "detached-phase-batch",
		applyDelay: 50 * time.Millisecond,
	}

	registry := consumerpkg.NewRegistry()
	if err := registry.AddDetachedProjection(perEvent); err != nil {
		t.Fatalf("register detached per-event projection: %v", err)
	}
	if err := registry.AddDetachedBatchProjection(perBatch); err != nil {
		t.Fatalf("register detached batch projection: %v", err)
	}

	options := append(defaultProjectorOptions(),
		consumerpkg.WithBatchTimeout(5*time.Second),
		consumerpkg.WithDetachedApplyTimeout(2*time.Second),
		consumerpkg.WithCheckpointTimeout(time.Second),
	)
	harness := startTestProjectorFromRegistry(t, "projector-1", registry, 8, options...)

	appended := appendTestEvents(t, controlDB, eventStore, 3, "Product")
	latest := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{perEvent.Name(), perBatch.Name()} {
			if checkpoint := getCheckpoint(t, controlDB, name); checkpoint != latest {
				return fmt.Errorf("checkpoint for %s=%+v want %+v", name, checkpoint, latest)
			}
		}
		return nil
	})

	if applied := perEvent.uniqueApplied(); applied != 3 {
		t.Fatalf("per-event unique applied=%d, want 3", applied)
	}
	if applied := perBatch.timesApplied(latest.GlobalPosition); applied < 1 {
		t.Fatalf("batch applied the last position %d times, want at least 1", applied)
	}

	harness.stop(t)
}

// TestDetachedPhase_ApplyOverrunsBatchTimeoutCheckpointStillCommits is Q3/Q7.
// The handler deliberately ignores the apply context and sleeps past
// BatchTimeout on every attempt. The checkpoint write afterwards must still
// commit, which proves its budget is measured from the end of the apply rather
// than inherited from the batch deadline.
func TestDetachedPhase_ApplyOverrunsBatchTimeoutCheckpointStillCommits(t *testing.T) {
	controlDB := setupPhaseTest(t)
	realDB := openPhaseTestPool(t)
	faults := &faultState{}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	projection := &scriptedDetachedProjection{
		name: "detached-overrun",
		// Every attempt is slow, so the batch only ever progresses if the
		// checkpoint phase gets a budget of its own.
		entered:    make(chan struct{}, 64),
		applyDelay: 600 * time.Millisecond,
		ignoreCtx:  true,
	}

	registry := consumerpkg.NewRegistry()
	if err := registry.AddDetachedProjection(projection); err != nil {
		t.Fatalf("register detached projection: %v", err)
	}

	options := append(defaultProjectorOptions(),
		consumerpkg.WithMaxConsecutiveFailures(0),
		consumerpkg.WithBatchTimeout(300*time.Millisecond),
		// One second, less than the total apply time, so the checkpoint budget
		// only holds if it starts after the apply.
		consumerpkg.WithCheckpointTimeout(time.Second),
	)
	harness := newFaultDaemonHarness(t, realDB, faults, registry, options...)

	appended := appendTestEvents(t, controlDB, eventStore, 3, "Product")
	latest := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != latest {
			return fmt.Errorf("checkpoint=%+v want %+v while the apply overruns BatchTimeout", checkpoint, latest)
		}
		return nil
	})

	ctxErrs, _, execs, _ := faults.checkpointObservations()
	if execs == 0 {
		t.Fatal("no checkpoint write was observed")
	}
	for index, err := range ctxErrs {
		if err != nil {
			t.Fatalf("checkpoint write %d started with context error %v, want nil after an overrunning apply", index, err)
		}
	}

	harness.stop(t)
}

// TestDetachedPhase_ApplyTimeoutCancelsEarlyAndRecovers is Q4/Q5.
// DetachedApplyTimeout is far shorter than BatchTimeout, so the canceled apply
// and the degraded event must arrive well before the batch cap, and the
// projection must recover once the destination stops being slow.
func TestDetachedPhase_ApplyTimeoutCancelsEarlyAndRecovers(t *testing.T) {
	controlDB := setupPhaseTest(t)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	observer := &testIntegrationObserver{}

	projection := &scriptedDetachedProjection{
		name:          "detached-apply-budget",
		entered:       make(chan struct{}, 64),
		applyDelay:    900 * time.Millisecond,
		delayAttempts: 3,
	}

	registry := consumerpkg.NewRegistry()
	if err := registry.AddDetachedProjection(projection); err != nil {
		t.Fatalf("register detached projection: %v", err)
	}

	const batchTimeout = 10 * time.Second

	options := append(defaultProjectorOptions(),
		consumerpkg.WithMaxConsecutiveFailures(0),
		consumerpkg.WithBatchTimeout(batchTimeout),
		consumerpkg.WithDetachedApplyTimeout(200*time.Millisecond),
		consumerpkg.WithCheckpointTimeout(2*time.Second),
		consumerpkg.WithObserver(observer),
	)
	harness := startTestProjectorFromRegistry(t, "projector-1", registry, 8, options...)

	appended := appendTestEvents(t, controlDB, eventStore, 3, "Product")
	latest := cursorOf(appended)

	start := time.Now()
	waitForErr(t, defaultWaitTimeout, func() error {
		degraded := observer.Degraded()
		if len(degraded) == 0 {
			return errors.New("no degraded event yet")
		}
		if !errors.Is(degraded[0].LastError, context.DeadlineExceeded) {
			return fmt.Errorf("degraded error = %v, want context.DeadlineExceeded", degraded[0].LastError)
		}
		return nil
	})

	if elapsed := time.Since(start); elapsed >= batchTimeout/2 {
		t.Fatalf("the first canceled apply took %v, want well below BatchTimeout (%v)", elapsed, batchTimeout)
	}

	waitForErr(t, defaultWaitTimeout, func() error {
		if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != latest {
			return fmt.Errorf("checkpoint=%+v want %+v after the destination recovered", checkpoint, latest)
		}
		return nil
	})

	if degraded := observer.Degraded(); len(degraded) < 2 {
		t.Fatalf("degraded events=%d, want at least 2 canceled attempts and a retry", len(degraded))
	}

	harness.stop(t)
}

// TestDetachedPhase_CheckpointWriteExceedsCheckpointTimeout is Q8. The
// checkpoint statement blocks far longer than CheckpointTimeout, so each write
// must be canceled and retried rather than running into BatchTimeout.
func TestDetachedPhase_CheckpointWriteExceedsCheckpointTimeout(t *testing.T) {
	controlDB := setupPhaseTest(t)
	realDB := openPhaseTestPool(t)
	faults := &faultState{}
	faults.armCheckpointHang("SELECT pg_sleep(10)")

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	projection := &scriptedDetachedProjection{name: "detached-checkpoint-hang", entered: make(chan struct{}, 64)}

	registry := consumerpkg.NewRegistry()
	if err := registry.AddDetachedProjection(projection); err != nil {
		t.Fatalf("register detached projection: %v", err)
	}

	options := append(defaultProjectorOptions(),
		consumerpkg.WithMaxConsecutiveFailures(0),
		consumerpkg.WithBatchTimeout(20*time.Second),
		consumerpkg.WithCheckpointTimeout(300*time.Millisecond),
	)
	harness := newFaultDaemonHarness(t, realDB, faults, registry, options...)

	appended := appendTestEvents(t, controlDB, eventStore, 2, "Product")
	latest := cursorOf(appended)

	// Two canceled writes inside a few seconds prove the write is bounded by
	// CheckpointTimeout and not by the hanging statement or BatchTimeout.
	waitForErr(t, 5*time.Second, func() error {
		_, writeErrs, execs, _ := faults.checkpointObservations()
		if execs < 2 {
			return fmt.Errorf("checkpoint writes=%d, want at least 2 canceled attempts", execs)
		}
		for index, err := range writeErrs {
			if err == nil {
				return fmt.Errorf("checkpoint write %d returned a nil error", index)
			}
		}
		return nil
	})

	if checkpoint := getCheckpoint(t, controlDB, projection.Name()); !checkpoint.IsZero() {
		t.Fatalf("checkpoint=%+v want zero while the checkpoint write hangs", checkpoint)
	}

	faults.disarmCheckpointHang()

	waitForErr(t, defaultWaitTimeout, func() error {
		if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != latest {
			return fmt.Errorf("checkpoint=%+v want %+v after the hang was cleared", checkpoint, latest)
		}
		return nil
	})

	harness.stop(t)
}

// TestDetachedPhase_CheckpointBlockedByRowLockIsBounded is Q9. A second session
// holds the checkpoint row lock, so the daemon's checkpoint transaction blocks
// on SELECT ... FOR UPDATE. CheckpointTimeout must cancel and retry each attempt
// instead of stalling the projection, and progress must resume on release.
func TestDetachedPhase_CheckpointBlockedByRowLockIsBounded(t *testing.T) {
	controlDB := setupPhaseTest(t)
	realDB := openPhaseTestPool(t)
	faults := &faultState{}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	var gateMu sync.Mutex
	var activeGate chan struct{}
	projection := &scriptedDetachedProjection{name: "detached-checkpoint-lock", entered: make(chan struct{}, 64)}
	projection.onHandle = func(store.PersistedEvent) {
		gateMu.Lock()
		gate := activeGate
		gateMu.Unlock()
		if gate != nil {
			<-gate
		}
	}

	registry := consumerpkg.NewRegistry()
	if err := registry.AddDetachedProjection(projection); err != nil {
		t.Fatalf("register detached projection: %v", err)
	}

	options := append(defaultProjectorOptions(),
		consumerpkg.WithMaxConsecutiveFailures(0),
		consumerpkg.WithBatchTimeout(20*time.Second),
		consumerpkg.WithCheckpointTimeout(300*time.Millisecond),
	)
	harness := newFaultDaemonHarness(t, realDB, faults, registry, options...)

	appended := appendTestEvents(t, controlDB, eventStore, 1, "Product")
	firstCursor := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != firstCursor {
			return fmt.Errorf("checkpoint=%+v want %+v before the lock is taken", checkpoint, firstCursor)
		}
		return nil
	})
	_, _, _, baselineAttempts := faults.checkpointObservations()

	// Drain any earlier signal on projection.entered, then gate the next apply so
	// we can lock the checkpoint row after the later events have already committed.
	for len(projection.entered) > 0 {
		<-projection.entered
	}
	gateMu.Lock()
	activeGate = make(chan struct{})
	gateMu.Unlock()
	gateReleased := false
	defer func() {
		if !gateReleased {
			gateMu.Lock()
			close(activeGate)
			gateMu.Unlock()
		}
	}()

	later := appendTestEvents(t, controlDB, eventStore, 3, "Product")
	latest := cursorOf(later)

	select {
	case <-projection.entered:
	case <-time.After(defaultWaitTimeout):
		t.Fatal("detached handler did not enter on later events")
	}

	lockPool := openTestDBWithMaxConns(t, 1)
	defer lockPool.Close()

	ctx := context.Background()
	lockConn, err := lockPool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire lock connection: %v", err)
	}
	defer lockConn.Release()

	lockTx, err := lockConn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin lock transaction: %v", err)
	}

	released := false
	defer func() {
		if !released {
			_ = lockTx.Rollback(ctx)
		}
	}()

	if _, err := lockTx.Exec(ctx,
		`SELECT 1 FROM consumer_checkpoints WHERE projection_name = $1 FOR UPDATE`,
		projection.Name(),
	); err != nil {
		t.Fatalf("lock checkpoint row: %v", err)
	}

	gateMu.Lock()
	close(activeGate)
	activeGate = nil
	gateMu.Unlock()
	gateReleased = true

	waitForErr(t, 5*time.Second, func() error {
		_, _, _, attempts := faults.checkpointObservations()
		if attempts < baselineAttempts+2 {
			return fmt.Errorf("checkpoint attempts=%d (baseline=%d), want at least 2 canceled attempts while the row is locked", attempts, baselineAttempts)
		}
		return nil
	})

	if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != firstCursor {
		t.Fatalf("checkpoint=%+v want %+v while the checkpoint row is locked", checkpoint, firstCursor)
	}

	if err := lockTx.Rollback(ctx); err != nil {
		t.Fatalf("release checkpoint lock: %v", err)
	}
	released = true

	waitForErr(t, defaultWaitTimeout, func() error {
		if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != latest {
			return fmt.Errorf("checkpoint=%+v want %+v after the lock was released", checkpoint, latest)
		}
		return nil
	})

	harness.stop(t)
}

// TestDetachedPhase_EmptyWindowSkipsApplyAndCheckpoint is Q17. With no events
// the detached path must not enter the applier or open a checkpoint
// transaction, regardless of how the budgets are set.
func TestDetachedPhase_EmptyWindowSkipsApplyAndCheckpoint(t *testing.T) {
	controlDB := setupPhaseTest(t)

	projection := &scriptedDetachedProjection{name: "detached-empty", entered: make(chan struct{}, 8)}

	registry := consumerpkg.NewRegistry()
	if err := registry.AddDetachedProjection(projection); err != nil {
		t.Fatalf("register detached projection: %v", err)
	}

	options := append(defaultProjectorOptions(),
		consumerpkg.WithMaxConsecutiveFailures(0),
		consumerpkg.WithBatchTimeout(2*time.Second),
		consumerpkg.WithCheckpointTimeout(time.Second),
	)
	harness := startTestProjectorFromRegistry(t, "projector-1", registry, 8, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		assignments := getAssignments(t, controlDB)
		if len(assignments) != 1 || !assignments[0].Assigned {
			return errors.New("projection not assigned yet")
		}
		return nil
	})

	time.Sleep(500 * time.Millisecond)

	if attempts := projection.Attempts(); attempts != 0 {
		t.Fatalf("handler attempts=%d, want 0 for an empty window", attempts)
	}
	if checkpoint := getCheckpoint(t, controlDB, projection.Name()); !checkpoint.IsZero() {
		t.Fatalf("checkpoint=%+v, want zero for an empty window", checkpoint)
	}

	harness.stop(t)
}
