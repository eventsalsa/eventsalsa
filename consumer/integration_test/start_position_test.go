//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"

	consumerpkg "eventsalsa.dev/consumer"
	consumerpostgres "eventsalsa.dev/consumer/postgres"
)

func waitForCheckpointRowExists(t *testing.T, db *pgxpool.Pool, handlerName string) store.Cursor {
	t.Helper()

	var cur store.Cursor
	waitForErr(t, defaultWaitTimeout, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		var count int
		if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM consumer_checkpoints WHERE handler_name = $1`, handlerName).Scan(&count); err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("checkpoint row for %s count=%d, want 1", handlerName, count)
		}
		cur = getCheckpoint(t, db, handlerName)
		return nil
	})
	return cur
}

func TestStartPosition_AllShapes_MixedBeginningHeadCursor(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	historical := appendTestEventBatches(t, controlDB, eventStore,
		testEventBatch{StreamType: "Order", Count: 2},
		testEventBatch{StreamType: "Order", Count: 3},
	)
	if len(historical) != 5 {
		t.Fatalf("seeded %d historical events, want 5", len(historical))
	}
	e2Cursor := cursorOfEvent(historical[1])
	e5Cursor := cursorOfEvent(historical[4])

	txBegin := newTestProjection("sp-tx-begin", "consumer-1", nil)
	txbCursor := &batchTestProjection{name: "sp-txb-cursor", instanceLabel: "consumer-1"}
	detHead := &scriptedDetachedProjection{name: "sp-det-head"}
	detbHead := &scriptedDetachedBatchProjection{name: "sp-detb-head"}

	var reactHeadOrder []int64
	var reactMu sync.Mutex
	reactHeadCore := &scriptedDetachedProjection{
		name: "sp-react-head",
		onHandle: func(event store.PersistedEvent) {
			reactMu.Lock()
			reactHeadOrder = append(reactHeadOrder, event.GlobalPosition)
			reactMu.Unlock()
		},
	}
	reactHead := &scriptedReactor{core: reactHeadCore}
	reactBeginCore := &scriptedDetachedProjection{name: "sp-react-begin"}
	reactBegin := &scriptedReactor{core: reactBeginCore}

	registry := consumerpkg.NewRegistry()
	if err := registry.Add(txBegin); err != nil {
		t.Fatalf("add txBegin: %v", err)
	}
	if err := registry.AddTxBatchProjection(txbCursor, consumerpkg.WithStartFromCursor(e2Cursor)); err != nil {
		t.Fatalf("add txbCursor: %v", err)
	}
	if err := registry.AddDetachedProjection(detHead, consumerpkg.WithStartFromHead()); err != nil {
		t.Fatalf("add detHead: %v", err)
	}
	if err := registry.AddDetachedBatchProjection(detbHead, consumerpkg.WithStartFromHead()); err != nil {
		t.Fatalf("add detbHead: %v", err)
	}
	if err := registry.AddReactor(reactHead, consumerpkg.WithStartFromHead()); err != nil {
		t.Fatalf("add reactHead: %v", err)
	}
	if err := registry.AddReactor(reactBegin, consumerpkg.WithStartFromBeginning()); err != nil {
		t.Fatalf("add reactBegin: %v", err)
	}

	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 10, defaultConsumerOptions()...)

	// Wait until all initial checkpoints converge on historical events before appending live events.
	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{txBegin.Name(), txbCursor.Name(), detHead.Name(), detbHead.Name(), reactHead.Name(), reactBegin.Name()} {
			if cp := getCheckpoint(t, controlDB, name); cp != e5Cursor {
				return fmt.Errorf("checkpoint(%s) = %+v, want %+v", name, cp, e5Cursor)
			}
		}
		return nil
	})

	if got := len(getHandledRows(t, controlDB, txBegin.Name())); got != 5 {
		t.Fatalf("txBegin handled %d historical rows, want 5", got)
	}
	if got := getHandledPositionsInOrder(t, controlDB, txbCursor.Name()); !slices.Equal(got, []int64{historical[2].GlobalPosition, historical[3].GlobalPosition, historical[4].GlobalPosition}) {
		t.Fatalf("txbCursor handled = %v, want positions [3,4,5]", got)
	}
	if detHead.uniqueApplied() != 0 || detbHead.callsCount() != 0 || reactHeadCore.uniqueApplied() != 0 {
		t.Fatalf("head handlers unexpectedly ran historical events: det=%d detbCalls=%d react=%d", detHead.uniqueApplied(), detbHead.callsCount(), reactHeadCore.uniqueApplied())
	}
	if reactBeginCore.uniqueApplied() != 5 {
		t.Fatalf("reactBegin applied %d historical events, want 5", reactBeginCore.uniqueApplied())
	}

	live := appendTestEvents(t, controlDB, eventStore, 3, "Order")
	e8Cursor := cursorOfEvent(live[2])

	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{txBegin.Name(), txbCursor.Name(), detHead.Name(), detbHead.Name(), reactHead.Name(), reactBegin.Name()} {
			if cp := getCheckpoint(t, controlDB, name); cp != e8Cursor {
				return fmt.Errorf("checkpoint(%s) = %+v, want %+v", name, cp, e8Cursor)
			}
		}
		return nil
	})

	if got := len(getHandledRows(t, controlDB, txBegin.Name())); got != 8 {
		t.Fatalf("txBegin total rows = %d, want 8", got)
	}
	if got := len(getHandledRows(t, controlDB, txbCursor.Name())); got != 6 {
		t.Fatalf("txbCursor total rows = %d, want 6", got)
	}
	if reactBeginCore.uniqueApplied() != 8 {
		t.Fatalf("reactBegin total applied = %d, want 8", reactBeginCore.uniqueApplied())
	}

	for _, ev := range historical {
		if detHead.timesApplied(ev.GlobalPosition) != 0 || detbHead.timesApplied(ev.GlobalPosition) != 0 || reactHeadCore.timesApplied(ev.GlobalPosition) != 0 {
			t.Fatalf("historical event %d was applied by a head-started handler", ev.GlobalPosition)
		}
	}
	wantLivePositions := make([]int64, 0, len(live))
	for _, ev := range live {
		wantLivePositions = append(wantLivePositions, ev.GlobalPosition)
		if detHead.timesApplied(ev.GlobalPosition) != 1 || detbHead.timesApplied(ev.GlobalPosition) != 1 || reactHeadCore.timesApplied(ev.GlobalPosition) != 1 {
			t.Fatalf("live event %d counts: det=%d detb=%d react=%d, want 1 each",
				ev.GlobalPosition, detHead.timesApplied(ev.GlobalPosition), detbHead.timesApplied(ev.GlobalPosition), reactHeadCore.timesApplied(ev.GlobalPosition))
		}
	}

	reactMu.Lock()
	gotOrder := append([]int64(nil), reactHeadOrder...)
	reactMu.Unlock()
	if !slices.Equal(gotOrder, wantLivePositions) {
		t.Fatalf("reactHead order = %v, want %v", gotOrder, wantLivePositions)
	}

	harness.stop(t)
}

func TestStartPosition_StartFromHead_WithFilters(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	appendTestEventBatches(t, controlDB, eventStore,
		testEventBatch{StreamType: "Order", Count: 2},
		testEventBatch{StreamType: "Invoice", Count: 2},
	)

	var handled []int64
	var mu sync.Mutex
	core := &scriptedDetachedProjection{
		name: "filtered-head-reactor",
		onHandle: func(event store.PersistedEvent) {
			mu.Lock()
			handled = append(handled, event.GlobalPosition)
			mu.Unlock()
		},
	}
	registry := consumerpkg.NewRegistry()
	if err := registry.AddReactor(
		&scriptedReactor{core: core},
		consumerpkg.WithStartFromHead(),
		consumerpkg.OnStreamTypes("Order"),
		consumerpkg.OnEventTypes("OrderConfirmed"),
	); err != nil {
		t.Fatalf("register filtered reactor: %v", err)
	}

	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, defaultConsumerOptions()...)

	// Append mixed live events: non-matching Invoice, non-matching OrderPlaced, matching OrderConfirmed.
	appendExplicitEvent := func(streamType, eventType string) store.PersistedEvent {
		ctx := context.Background()
		tx, err := controlDB.Begin(ctx)
		if err != nil {
			t.Fatalf("begin tx: %v", err)
		}
		res, err := eventStore.Append(ctx, tx, store.NoStream(), []store.Event{{
			StreamType:   streamType,
			StreamID:     uuid.New().String(),
			EventID:      uuid.New(),
			EventType:    eventType,
			EventVersion: 1,
			Payload:      []byte(`{}`),
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now().UTC(),
		}})
		if err != nil {
			if rbErr := tx.Rollback(ctx); rbErr != nil {
				t.Logf("rollback after append error: %v", rbErr)
			}
			t.Fatalf("append %s/%s: %v", streamType, eventType, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit %s/%s: %v", streamType, eventType, err)
		}
		return res.Events[0]
	}

	_ = appendExplicitEvent("Invoice", "OrderConfirmed")
	_ = appendExplicitEvent("Order", "OrderPlaced")
	matched := appendExplicitEvent("Order", "OrderConfirmed")
	trailingUnmatched := appendExplicitEvent("Order", "OrderShipped")
	targetCursor := cursorOfEvent(trailingUnmatched)

	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, core.Name()); cp != targetCursor {
			return fmt.Errorf("checkpoint = %+v, want %+v", cp, targetCursor)
		}
		return nil
	})

	mu.Lock()
	got := append([]int64(nil), handled...)
	mu.Unlock()
	if !slices.Equal(got, []int64{matched.GlobalPosition}) {
		t.Fatalf("handled positions = %v, want only [%d]", got, matched.GlobalPosition)
	}

	harness.stop(t)
}

func TestStartPosition_ExistingCheckpointNeverOverwritten_AndDeleteRebuildBehavior(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	ctx := context.Background()
	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	seeded := appendTestEventBatches(t, controlDB, eventStore,
		testEventBatch{StreamType: "Order", Count: 1},
		testEventBatch{StreamType: "Order", Count: 1},
		testEventBatch{StreamType: "Order", Count: 1},
		testEventBatch{StreamType: "Order", Count: 1},
		testEventBatch{StreamType: "Order", Count: 1},
	)
	e1, e2, e4, e5 := seeded[0], seeded[1], seeded[3], seeded[4]

	seedCheckpoint(t, controlDB, "existing-nonzero", cursorOfEvent(e2))
	if err := consumerpostgres.EnsureCheckpointExists(ctx, controlDB, consumerpostgres.DefaultCheckpointsTable, "existing-zero"); err != nil {
		t.Fatalf("seed zero checkpoint row: %v", err)
	}
	seedCheckpoint(t, controlDB, "existing-ahead", cursorOfEvent(e4))

	nonZeroCore := &scriptedDetachedProjection{name: "existing-nonzero"}
	zeroCore := &scriptedDetachedProjection{name: "existing-zero"}
	aheadCore := &scriptedDetachedProjection{name: "existing-ahead"}

	buildRegistry := func() *consumerpkg.Registry {
		r := consumerpkg.NewRegistry()
		if err := r.AddReactor(&scriptedReactor{core: nonZeroCore}, consumerpkg.WithStartFromHead()); err != nil {
			t.Fatalf("register nonZeroCore: %v", err)
		}
		if err := r.AddReactor(&scriptedReactor{core: zeroCore}, consumerpkg.WithStartFromHead()); err != nil {
			t.Fatalf("register zeroCore: %v", err)
		}
		if err := r.AddReactor(&scriptedReactor{core: aheadCore}, consumerpkg.WithStartFromCursor(cursorOfEvent(e1))); err != nil {
			t.Fatalf("register aheadCore: %v", err)
		}
		return r
	}

	harness := startTestConsumerFromRegistry(t, "consumer-1", buildRegistry(), 8, defaultConsumerOptions()...)
	e5Cursor := cursorOfEvent(e5)
	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{"existing-nonzero", "existing-zero", "existing-ahead"} {
			if cp := getCheckpoint(t, controlDB, name); cp != e5Cursor {
				return fmt.Errorf("checkpoint(%s) = %+v, want %+v", name, cp, e5Cursor)
			}
		}
		return nil
	})

	// Non-zero checkpoint resumes from e3..e5.
	for idx, ev := range seeded {
		wantNonZero := 0
		if idx >= 2 {
			wantNonZero = 1
		}
		if nonZeroCore.timesApplied(ev.GlobalPosition) != wantNonZero {
			t.Fatalf("existing-nonzero event[%d] pos=%d applied=%d, want %d", idx, ev.GlobalPosition, nonZeroCore.timesApplied(ev.GlobalPosition), wantNonZero)
		}
		if zeroCore.timesApplied(ev.GlobalPosition) != 1 {
			t.Fatalf("existing-zero event[%d] pos=%d applied=%d, want 1", idx, ev.GlobalPosition, zeroCore.timesApplied(ev.GlobalPosition))
		}
		wantAhead := 0
		if idx >= 4 {
			wantAhead = 1
		}
		if aheadCore.timesApplied(ev.GlobalPosition) != wantAhead {
			t.Fatalf("existing-ahead event[%d] pos=%d applied=%d, want %d", idx, ev.GlobalPosition, aheadCore.timesApplied(ev.GlobalPosition), wantAhead)
		}
	}

	// Stop daemon, append events 6..7, manually delete checkpoint row for existing-nonzero, restart -> jumps to head (e7).
	harness.stop(t)
	skippedAfterDelete := appendTestEvents(t, controlDB, eventStore, 2, "Order")
	e7Cursor := cursorOf(skippedAfterDelete)

	if _, err := controlDB.Exec(ctx, `DELETE FROM consumer_checkpoints WHERE handler_name = $1`, "existing-nonzero"); err != nil {
		t.Fatalf("delete checkpoint row: %v", err)
	}

	harness2 := startTestConsumerFromRegistry(t, "consumer-2", buildRegistry(), 8, defaultConsumerOptions()...)
	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, "existing-nonzero"); cp != e7Cursor {
			return fmt.Errorf("re-seeded checkpoint = %+v, want %+v", cp, e7Cursor)
		}
		return nil
	})

	finalEv := appendTestEvents(t, controlDB, eventStore, 1, "Order")[0]
	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, "existing-nonzero"); cp != cursorOfEvent(finalEv) {
			return fmt.Errorf("final checkpoint = %+v, want %+v", cp, cursorOfEvent(finalEv))
		}
		return nil
	})

	for _, ev := range skippedAfterDelete {
		if nonZeroCore.timesApplied(ev.GlobalPosition) != 0 {
			t.Fatalf("event %d appended while checkpoint deleted was replayed instead of skipped to head", ev.GlobalPosition)
		}
	}
	if nonZeroCore.timesApplied(finalEv.GlobalPosition) != 1 {
		t.Fatalf("post-restart live event %d applied=%d, want 1", finalEv.GlobalPosition, nonZeroCore.timesApplied(finalEv.GlobalPosition))
	}

	harness2.stop(t)
}

func TestStartPosition_StartFromHead_EmptyStore(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	core := &scriptedDetachedProjection{name: "empty-store-head-reactor"}
	registry := consumerpkg.NewRegistry()
	if err := registry.AddReactor(&scriptedReactor{core: core}, consumerpkg.WithStartFromHead()); err != nil {
		t.Fatalf("add reactor: %v", err)
	}

	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, defaultConsumerOptions()...)
	if cp := waitForCheckpointRowExists(t, controlDB, core.Name()); cp != (store.Cursor{}) {
		t.Fatalf("empty store initial checkpoint = %+v, want zero cursor", cp)
	}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	appended := appendTestEvents(t, controlDB, eventStore, 3, "Order")
	latest := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, core.Name()); cp != latest {
			return fmt.Errorf("checkpoint = %+v, want %+v", cp, latest)
		}
		return nil
	})

	for _, ev := range appended {
		if core.timesApplied(ev.GlobalPosition) != 1 {
			t.Fatalf("event %d applied=%d, want 1", ev.GlobalPosition, core.timesApplied(ev.GlobalPosition))
		}
	}

	harness.stop(t)
}

func TestStartPosition_MVCCHorizon_OpenTxAndRollback(t *testing.T) {
	t.Run("open tx and concurrent commit behind xmin are never skipped on StartFromHead boot", func(t *testing.T) {
		controlDB := openTestDB(t)
		defer controlDB.Close()
		setupSchema(t, controlDB)
		defer cleanupTables(t, controlDB)

		eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
		settled := appendTestEventBatches(t, controlDB, eventStore,
			testEventBatch{StreamType: "Order", Count: 1},
			testEventBatch{StreamType: "Order", Count: 1},
		)
		e2Cursor := cursorOfEvent(settled[1])

		// Start open TX pinning pg_snapshot_xmin before booting the consumer.
		openTx := beginControlledAppend(t, controlDB, eventStore, testEventBatch{StreamType: "Order", Count: 1})
		openEvent := openTx.events[0]

		// Commit a concurrent TX with higher XID while openTx is still uncommitted.
		concurrentCommitted := appendTestEvents(t, controlDB, eventStore, 1, "Order")[0]

		var reactorPositions []int64
		var mu sync.Mutex
		reactorCore := &scriptedDetachedProjection{
			name: "mvcc-head-reactor",
			onHandle: func(event store.PersistedEvent) {
				mu.Lock()
				reactorPositions = append(reactorPositions, event.GlobalPosition)
				mu.Unlock()
			},
		}
		txProj := newTestProjection("mvcc-head-tx", "consumer-1", nil)

		registry := consumerpkg.NewRegistry()
		if err := registry.AddReactor(&scriptedReactor{core: reactorCore}, consumerpkg.WithStartFromHead()); err != nil {
			t.Fatalf("register reactorCore: %v", err)
		}
		if err := registry.AddTxProjection(txProj, consumerpkg.WithStartFromHead()); err != nil {
			t.Fatalf("register txProj: %v", err)
		}

		harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, defaultConsumerOptions()...)

		// Initial checkpoint must stop at e2 (behind openTx's xmin).
		for _, name := range []string{reactorCore.Name(), txProj.Name()} {
			if cp := waitForCheckpointRowExists(t, controlDB, name); cp != e2Cursor {
				openTx.Rollback(t)
				t.Fatalf("initial checkpoint(%s) = %+v, want settled %+v (must not skip openTx/concurrent)", name, cp, e2Cursor)
			}
		}

		// Commit openTx, then append a settled tail event.
		openTx.Commit(t)
		tailEvent := appendTestEvents(t, controlDB, eventStore, 1, "Order")[0]
		tailCursor := cursorOfEvent(tailEvent)

		waitForErr(t, defaultWaitTimeout, func() error {
			for _, name := range []string{reactorCore.Name(), txProj.Name()} {
				if cp := getCheckpoint(t, controlDB, name); cp != tailCursor {
					return fmt.Errorf("checkpoint(%s) = %+v, want %+v", name, cp, tailCursor)
				}
			}
			return nil
		})

		wantPositions := []int64{openEvent.GlobalPosition, concurrentCommitted.GlobalPosition, tailEvent.GlobalPosition}
		if got := getHandledPositionsInOrder(t, controlDB, txProj.Name()); !slices.Equal(got, wantPositions) {
			t.Fatalf("txProj handled = %v, want %v", got, wantPositions)
		}
		mu.Lock()
		gotReact := append([]int64(nil), reactorPositions...)
		mu.Unlock()
		if !slices.Equal(gotReact, wantPositions) {
			t.Fatalf("reactor handled = %v, want %v", gotReact, wantPositions)
		}

		harness.stop(t)
	})

	t.Run("uncommitted tx rolled back on empty store does not stall StartFromHead", func(t *testing.T) {
		controlDB := openTestDB(t)
		defer controlDB.Close()
		setupSchema(t, controlDB)
		defer cleanupTables(t, controlDB)

		eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
		openTx := beginControlledAppend(t, controlDB, eventStore, testEventBatch{StreamType: "Order", Count: 1})

		core := &scriptedDetachedProjection{name: "mvcc-rollback-head"}
		registry := consumerpkg.NewRegistry()
		if err := registry.AddReactor(&scriptedReactor{core: core}, consumerpkg.WithStartFromHead()); err != nil {
			t.Fatalf("register rollback head reactor: %v", err)
		}

		harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, defaultConsumerOptions()...)
		if cp := waitForCheckpointRowExists(t, controlDB, core.Name()); cp != (store.Cursor{}) {
			openTx.Rollback(t)
			t.Fatalf("initial checkpoint = %+v, want zero cursor", cp)
		}

		openTx.Rollback(t)
		committed := appendTestEvents(t, controlDB, eventStore, 1, "Order")[0]
		waitForErr(t, defaultWaitTimeout, func() error {
			if cp := getCheckpoint(t, controlDB, core.Name()); cp != cursorOfEvent(committed) {
				return fmt.Errorf("checkpoint = %+v, want %+v", cp, cursorOfEvent(committed))
			}
			return nil
		})
		if core.timesApplied(committed.GlobalPosition) != 1 || core.uniqueApplied() != 1 {
			t.Fatalf("applied count mismatch: unique=%d committed=%d", core.uniqueApplied(), core.timesApplied(committed.GlobalPosition))
		}

		harness.stop(t)
	})
}

func TestStartPosition_ConcurrentTwoDaemonsColdBoot(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	historical := appendTestEvents(t, controlDB, eventStore, 4, "Order")

	reactorCore := &scriptedDetachedProjection{name: "race-head-reactor"}
	makeRegistry := func(label string) *consumerpkg.Registry {
		r := consumerpkg.NewRegistry()
		if err := r.AddReactor(&scriptedReactor{core: reactorCore}, consumerpkg.WithStartFromHead()); err != nil {
			t.Fatalf("register race reactor: %v", err)
		}
		if err := r.AddTxProjection(newTestProjection("race-begin-tx", label, nil)); err != nil {
			t.Fatalf("register race tx: %v", err)
		}
		return r
	}

	poolA := openTestDBWithMaxConns(t, 8)
	poolB := openTestDBWithMaxConns(t, 8)

	daemonA, err := consumerpkg.New(poolA, eventStore, makeRegistry("daemon-A"), defaultConsumerOptions()...)
	if err != nil {
		t.Fatalf("new daemon-A: %v", err)
	}
	daemonB, err := consumerpkg.New(poolB, eventStore, makeRegistry("daemon-B"), defaultConsumerOptions()...)
	if err != nil {
		t.Fatalf("new daemon-B: %v", err)
	}

	ctxA, cancelA := context.WithCancel(context.Background())
	ctxB, cancelB := context.WithCancel(context.Background())
	doneA := make(chan error, 1)
	doneB := make(chan error, 1)
	gate := make(chan struct{})

	go func() {
		<-gate
		doneA <- daemonA.Start(ctxA)
	}()
	go func() {
		<-gate
		doneB <- daemonB.Start(ctxB)
	}()
	close(gate)

	var stopOnce sync.Once
	stopBoth := func() {
		stopOnce.Do(func() {
			daemonA.Stop()
			daemonB.Stop()
			cancelA()
			cancelB()
			for _, ch := range []chan error{doneA, doneB} {
				select {
				case err := <-ch:
					if err != nil && !errors.Is(err, context.Canceled) {
						t.Errorf("daemon exit error = %v", err)
					}
				case <-time.After(consumerShutdownTimeout):
					t.Error("timeout shutting down concurrent daemon")
				}
			}
			poolB.Close()
			poolA.Close()
		})
	}
	defer stopBoth()

	readyCtx, readyCancel := context.WithTimeout(context.Background(), defaultWaitTimeout)
	defer readyCancel()
	if err := daemonA.WaitReady(readyCtx); err != nil {
		t.Fatalf("daemonA WaitReady: %v", err)
	}
	if err := daemonB.WaitReady(readyCtx); err != nil {
		t.Fatalf("daemonB WaitReady: %v", err)
	}

	live := appendTestEvents(t, controlDB, eventStore, 4, "Order")
	latest := cursorOf(live)

	waitForErr(t, defaultWaitTimeout, func() error {
		for _, name := range []string{"race-head-reactor", "race-begin-tx"} {
			if cp := getCheckpoint(t, controlDB, name); cp != latest {
				return fmt.Errorf("checkpoint(%s) = %+v, want %+v", name, cp, latest)
			}
		}
		return nil
	})

	for _, ev := range historical {
		if reactorCore.timesApplied(ev.GlobalPosition) != 0 {
			t.Fatalf("historical event %d was applied by concurrent head reactor", ev.GlobalPosition)
		}
	}
	for _, ev := range live {
		if reactorCore.timesApplied(ev.GlobalPosition) != 1 {
			t.Fatalf("live event %d applied %d times across cluster, want 1", ev.GlobalPosition, reactorCore.timesApplied(ev.GlobalPosition))
		}
	}
	if rows := getHandledRows(t, controlDB, "race-begin-tx"); len(rows) != 8 {
		t.Fatalf("race-begin-tx total rows = %d, want 8", len(rows))
	}

	stopBoth()
}

func TestStartPosition_LeaseSchemaAndInvalidRegistryStartup(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	ctx := context.Background()
	const customSchema = "start_pos_schema"
	_, err := controlDB.Exec(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE`, customSchema))
	if err != nil {
		t.Fatalf("drop schema: %v", err)
	}
	defer func() {
		if _, cleanupErr := controlDB.Exec(context.Background(), fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE`, customSchema)); cleanupErr != nil {
			t.Logf("cleanup drop schema %s: %v", customSchema, cleanupErr)
		}
	}()

	ddl := generateConsumerSQLForSchema(t, t.TempDir(), customSchema)
	if _, err := controlDB.Exec(ctx, string(ddl)); err != nil {
		t.Fatalf("execute schema migration: %v", err)
	}

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	historical := appendTestEvents(t, controlDB, eventStore, 3, "Order")

	badRegistry := consumerpkg.NewRegistry()
	if regErr := badRegistry.AddReactor(&scriptedReactor{core: &scriptedDetachedProjection{name: "bad"}}, consumerpkg.WithStartFromCursor(store.Cursor{})); !errors.Is(regErr, consumerpkg.ErrInvalidStartCursor) {
		t.Fatalf("AddReactor invalid cursor error = %v, want ErrInvalidStartCursor", regErr)
	}
	if _, err := consumerpkg.New(controlDB, eventStore, badRegistry,
		consumerpkg.WithInstancesTable(customSchema+".consumer_instances"),
		consumerpkg.WithAssignmentsTable(customSchema+".consumer_assignments"),
		consumerpkg.WithCheckpointsTable(customSchema+".consumer_checkpoints"),
	); !errors.Is(err, consumerpkg.ErrInvalidStartCursor) {
		t.Fatalf("invalid New() error = %v, want ErrInvalidStartCursor", err)
	}

	var cpRows int
	if err := controlDB.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s.consumer_checkpoints`, customSchema)).Scan(&cpRows); err != nil {
		t.Fatalf("count checkpoints after invalid start: %v", err)
	}
	if cpRows != 0 {
		t.Fatalf("invalid Start() wrote %d checkpoint rows, want 0", cpRows)
	}

	core := &scriptedDetachedProjection{name: "schema-head-reactor"}
	validRegistry := consumerpkg.NewRegistry()
	if err := validRegistry.AddReactor(&scriptedReactor{core: core}, consumerpkg.WithStartFromHead()); err != nil {
		t.Fatalf("register schema reactor: %v", err)
	}

	options := append(defaultConsumerOptions(),
		consumerpkg.WithLeaderStrategy(consumerpkg.LeaderStrategyLease),
		consumerpkg.WithInstancesTable(customSchema+".consumer_instances"),
		consumerpkg.WithAssignmentsTable(customSchema+".consumer_assignments"),
		consumerpkg.WithCheckpointsTable(customSchema+".consumer_checkpoints"),
		consumerpkg.WithLeaderLeasesTable(customSchema+".consumer_leader_leases"),
	)
	daemonDB := openTestDBWithMaxConns(t, 8)
	t.Cleanup(daemonDB.Close)
	harness := startTestConsumerWithPool(t, "consumer-1", daemonDB, validRegistry, options...)

	histHead := cursorOf(historical)
	waitForErr(t, defaultWaitTimeout, func() error {
		cp, getErr := consumerpostgres.GetCheckpoint(ctx, controlDB, customSchema+".consumer_checkpoints", core.Name())
		if getErr != nil {
			return getErr
		}
		if cp != histHead {
			return fmt.Errorf("schema checkpoint = %+v, want %+v", cp, histHead)
		}
		return nil
	})

	live := appendTestEvents(t, controlDB, eventStore, 2, "Order")
	liveHead := cursorOf(live)
	waitForErr(t, defaultWaitTimeout, func() error {
		cp, getErr := consumerpostgres.GetCheckpoint(ctx, controlDB, customSchema+".consumer_checkpoints", core.Name())
		if getErr != nil {
			return getErr
		}
		if cp != liveHead {
			return fmt.Errorf("schema live checkpoint = %+v, want %+v", cp, liveHead)
		}
		return nil
	})

	for _, ev := range historical {
		if core.timesApplied(ev.GlobalPosition) != 0 {
			t.Fatalf("historical event %d applied under custom schema head mode", ev.GlobalPosition)
		}
	}
	for _, ev := range live {
		if core.timesApplied(ev.GlobalPosition) != 1 {
			t.Fatalf("live event %d applied=%d under custom schema head mode, want 1", ev.GlobalPosition, core.timesApplied(ev.GlobalPosition))
		}
	}

	harness.stop(t)
}

func TestStartPosition_DefaultsByShape_ReactorHeadAndProjectionsBeginning(t *testing.T) {
	t.Run("existing store skips settled history for default reactors while replaying projections and explicit beginning reactor", func(t *testing.T) {
		controlDB := openTestDB(t)
		t.Cleanup(controlDB.Close)
		setupSchema(t, controlDB)
		t.Cleanup(func() { cleanupTables(t, controlDB) })

		eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
		historical := appendTestEvents(t, controlDB, eventStore, 4, "Order")
		histHead := cursorOf(historical)

		txDefault := newTestProjection("def-tx", "consumer-1", nil)
		txbDefault := &batchTestProjection{name: "def-txb", instanceLabel: "consumer-1"}
		detDefault := &scriptedDetachedProjection{name: "def-det"}
		detbDefault := &scriptedDetachedBatchProjection{name: "def-detb"}
		reactFromHandlersCore := &scriptedDetachedProjection{name: "def-react-from-handlers"}
		reactAddReactorCore := &scriptedDetachedProjection{name: "def-react-add-reactor"}
		reactExplicitBeginCore := &scriptedDetachedProjection{name: "def-react-explicit-begin"}

		// Daemon 1 exercises FromHandlers across all 5 shapes without any explicit start options.
		fromRegistry := consumerpkg.FromHandlers(
			txDefault,
			txbDefault,
			detDefault,
			detbDefault,
			&scriptedReactor{core: reactFromHandlersCore},
		)

		// Daemon 2 exercises direct AddReactor default (StartFromHead) alongside AddReactor(..., WithStartFromBeginning()).
		directRegistry := consumerpkg.NewRegistry()
		if err := directRegistry.AddReactor(&scriptedReactor{core: reactAddReactorCore}); err != nil {
			t.Fatalf("AddReactor default: %v", err)
		}
		if err := directRegistry.AddReactor(&scriptedReactor{core: reactExplicitBeginCore}, consumerpkg.WithStartFromBeginning()); err != nil {
			t.Fatalf("AddReactor WithStartFromBeginning: %v", err)
		}

		// Use isolated consumer tables for Daemon 2 so both daemons run concurrently against the shared event log.
		const schema2 = "default_start_direct"
		setupIsolatedConsumerSchema(t, controlDB, schema2)

		h1 := startTestConsumerFromRegistry(t, "consumer-from", fromRegistry, 8, defaultConsumerOptions()...)
		opts2 := append(defaultConsumerOptions(),
			consumerpkg.WithInstancesTable(schema2+".consumer_instances"),
			consumerpkg.WithAssignmentsTable(schema2+".consumer_assignments"),
			consumerpkg.WithCheckpointsTable(schema2+".consumer_checkpoints"),
		)
		pool2 := openTestDBWithMaxConns(t, 8)
		t.Cleanup(pool2.Close)
		h2 := startTestConsumerWithPool(t, "consumer-direct", pool2, directRegistry, opts2...)

		// Immediately after WaitReady, default Reactors must have settled-head checkpoints at histHead.
		if cp := getCheckpoint(t, controlDB, reactFromHandlersCore.Name()); cp != histHead {
			t.Fatalf("FromHandlers reactor initial checkpoint = %+v, want histHead %+v", cp, histHead)
		}
		cpDirect, err := consumerpostgres.GetCheckpoint(context.Background(), controlDB, schema2+".consumer_checkpoints", reactAddReactorCore.Name())
		if err != nil {
			t.Fatalf("get direct reactor initial checkpoint: %v", err)
		}
		if cpDirect != histHead {
			t.Fatalf("AddReactor default initial checkpoint = %+v, want histHead %+v", cpDirect, histHead)
		}

		allFromNames := []string{txDefault.Name(), txbDefault.Name(), detDefault.Name(), detbDefault.Name(), reactFromHandlersCore.Name()}
		waitForErr(t, defaultWaitTimeout, func() error {
			for _, name := range allFromNames {
				if cp := getCheckpoint(t, controlDB, name); cp != histHead {
					return fmt.Errorf("checkpoint(%s) = %+v, want %+v", name, cp, histHead)
				}
			}
			for _, name := range []string{reactAddReactorCore.Name(), reactExplicitBeginCore.Name()} {
				cp, cpErr := consumerpostgres.GetCheckpoint(context.Background(), controlDB, schema2+".consumer_checkpoints", name)
				if cpErr != nil {
					return cpErr
				}
				if cp != histHead {
					return fmt.Errorf("schema2 checkpoint(%s) = %+v, want %+v", name, cp, histHead)
				}
			}
			return nil
		})

		// Historical events must be replayed by all 4 projection shapes and explicit WithStartFromBeginning reactor,
		// while skipped by both default Reactors.
		if got := len(getHandledRows(t, controlDB, txDefault.Name())); got != 4 {
			t.Fatalf("txDefault historical rows = %d, want 4", got)
		}
		if got := len(getHandledRows(t, controlDB, txbDefault.Name())); got != 4 {
			t.Fatalf("txbDefault historical rows = %d, want 4", got)
		}
		if detDefault.uniqueApplied() != 4 {
			t.Fatalf("detDefault historical applied = %d, want 4", detDefault.uniqueApplied())
		}
		for _, ev := range historical {
			if detbDefault.timesApplied(ev.GlobalPosition) != 1 {
				t.Fatalf("detbDefault missed historical event %d", ev.GlobalPosition)
			}
			if reactExplicitBeginCore.timesApplied(ev.GlobalPosition) != 1 {
				t.Fatalf("reactExplicitBeginCore missed historical event %d", ev.GlobalPosition)
			}
			if reactFromHandlersCore.timesApplied(ev.GlobalPosition) != 0 {
				t.Fatalf("FromHandlers default reactor replayed historical event %d", ev.GlobalPosition)
			}
			if reactAddReactorCore.timesApplied(ev.GlobalPosition) != 0 {
				t.Fatalf("AddReactor default reactor replayed historical event %d", ev.GlobalPosition)
			}
		}

		// Live events emitted after WaitReady must be delivered to every handler.
		live := appendTestEvents(t, controlDB, eventStore, 2, "Order")
		liveHead := cursorOf(live)

		waitForErr(t, defaultWaitTimeout, func() error {
			for _, name := range allFromNames {
				if cp := getCheckpoint(t, controlDB, name); cp != liveHead {
					return fmt.Errorf("checkpoint(%s) = %+v, want %+v", name, cp, liveHead)
				}
			}
			for _, name := range []string{reactAddReactorCore.Name(), reactExplicitBeginCore.Name()} {
				cp, cpErr := consumerpostgres.GetCheckpoint(context.Background(), controlDB, schema2+".consumer_checkpoints", name)
				if cpErr != nil {
					return cpErr
				}
				if cp != liveHead {
					return fmt.Errorf("schema2 checkpoint(%s) = %+v, want %+v", name, cp, liveHead)
				}
			}
			return nil
		})

		for _, ev := range live {
			if reactFromHandlersCore.timesApplied(ev.GlobalPosition) != 1 {
				t.Fatalf("FromHandlers reactor live event %d applied=%d, want 1", ev.GlobalPosition, reactFromHandlersCore.timesApplied(ev.GlobalPosition))
			}
			if reactAddReactorCore.timesApplied(ev.GlobalPosition) != 1 {
				t.Fatalf("AddReactor reactor live event %d applied=%d, want 1", ev.GlobalPosition, reactAddReactorCore.timesApplied(ev.GlobalPosition))
			}
			if reactExplicitBeginCore.timesApplied(ev.GlobalPosition) != 1 {
				t.Fatalf("WithStartFromBeginning reactor live event %d applied=%d, want 1", ev.GlobalPosition, reactExplicitBeginCore.timesApplied(ev.GlobalPosition))
			}
		}

		h1.stop(t)
		h2.stop(t)
	})

	t.Run("empty store initializes default reactors at zero cursor and processes live events", func(t *testing.T) {
		controlDB := openTestDB(t)
		defer controlDB.Close()
		setupSchema(t, controlDB)
		defer cleanupTables(t, controlDB)

		addReactorCore := &scriptedDetachedProjection{name: "empty-default-add-reactor"}
		addCore := &scriptedDetachedProjection{name: "empty-default-add"}
		fromReactorCore := &scriptedDetachedProjection{name: "empty-default-from-reactor"}

		registry := consumerpkg.FromHandlers(&scriptedReactor{core: fromReactorCore})
		if err := registry.AddReactor(&scriptedReactor{core: addReactorCore}); err != nil {
			t.Fatalf("AddReactor: %v", err)
		}
		if err := registry.Add(&scriptedReactor{core: addCore}); err != nil {
			t.Fatalf("Add: %v", err)
		}

		harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, defaultConsumerOptions()...)

		for _, name := range []string{addReactorCore.Name(), addCore.Name(), fromReactorCore.Name()} {
			if cp := waitForCheckpointRowExists(t, controlDB, name); cp != (store.Cursor{}) {
				t.Fatalf("empty store initial checkpoint(%s) = %+v, want zero cursor", name, cp)
			}
		}

		eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
		live := appendTestEvents(t, controlDB, eventStore, 3, "Order")
		latest := cursorOf(live)

		waitForErr(t, defaultWaitTimeout, func() error {
			for _, name := range []string{addReactorCore.Name(), addCore.Name(), fromReactorCore.Name()} {
				if cp := getCheckpoint(t, controlDB, name); cp != latest {
					return fmt.Errorf("checkpoint(%s) = %+v, want %+v", name, cp, latest)
				}
			}
			return nil
		})

		for _, ev := range live {
			if addReactorCore.timesApplied(ev.GlobalPosition) != 1 || addCore.timesApplied(ev.GlobalPosition) != 1 || fromReactorCore.timesApplied(ev.GlobalPosition) != 1 {
				t.Fatalf("live event %d applied counts = (%d, %d, %d), want (1, 1, 1)",
					ev.GlobalPosition, addReactorCore.timesApplied(ev.GlobalPosition), addCore.timesApplied(ev.GlobalPosition), fromReactorCore.timesApplied(ev.GlobalPosition))
			}
		}

		harness.stop(t)
	})
}
