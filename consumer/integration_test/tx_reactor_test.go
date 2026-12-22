//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"

	consumerpkg "eventsalsa.dev/consumer"
	consumerfailure "eventsalsa.dev/consumer/failure"
)

type outboxRow struct {
	ReactorName    string
	GlobalPosition int64
	CommandType    string
}

func setupTxReactorOutbox(t testing.TB, db *pgxpool.Pool) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := db.Exec(ctx, `
DROP TABLE IF EXISTS tx_reactor_outbox;
CREATE TABLE tx_reactor_outbox (
	reactor_name TEXT NOT NULL,
	global_position BIGINT NOT NULL,
	command_type TEXT NOT NULL,
	PRIMARY KEY (reactor_name, global_position, command_type)
)
`); err != nil {
		t.Fatalf("create tx_reactor_outbox table: %v", err)
	}

	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer dropCancel()
		_, _ = db.Exec(dropCtx, `DROP TABLE IF EXISTS tx_reactor_outbox`)
	})
}

func getOutboxRows(t testing.TB, db *pgxpool.Pool, reactorName string) []outboxRow {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	rows, err := db.Query(ctx, `
SELECT reactor_name, global_position, command_type
FROM tx_reactor_outbox
WHERE reactor_name = $1
ORDER BY global_position ASC, command_type ASC
`, reactorName)
	if err != nil {
		t.Fatalf("query outbox rows for %s: %v", reactorName, err)
	}
	defer rows.Close()

	var result []outboxRow
	for rows.Next() {
		var row outboxRow
		if err := rows.Scan(&row.ReactorName, &row.GlobalPosition, &row.CommandType); err != nil {
			t.Fatalf("scan outbox row: %v", err)
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate outbox rows: %v", err)
	}
	return result
}

type scriptedTxReactor struct {
	name     string
	commands []string

	mu       sync.Mutex
	attempts map[int64]int
	failures map[int64]failurePlan
}

func newScriptedTxReactor(name string, commands ...string) *scriptedTxReactor {
	if len(commands) == 0 {
		commands = []string{"CmdA", "CmdB"}
	}
	return &scriptedTxReactor{
		name:     name,
		commands: commands,
		attempts: make(map[int64]int),
		failures: make(map[int64]failurePlan),
	}
}

func (r *scriptedTxReactor) Name() string { return r.name }

func (r *scriptedTxReactor) FailTimes(position int64, times int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures[position] = failurePlan{err: err, remaining: times}
}

func (r *scriptedTxReactor) FailUntilCleared(position int64, err error) {
	r.FailTimes(position, -1, err)
}

func (r *scriptedTxReactor) ClearFailure(position int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.failures, position)
}

func (r *scriptedTxReactor) AttemptCount(position int64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.attempts[position]
}

//nolint:gocritic // hugeParam: implements consumer.TxReactor
func (r *scriptedTxReactor) React(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error {
	r.mu.Lock()
	r.attempts[event.GlobalPosition]++
	plan, shouldFail := r.failures[event.GlobalPosition]
	if shouldFail {
		if plan.remaining > 0 {
			plan.remaining--
		}
		if plan.remaining == 0 {
			delete(r.failures, event.GlobalPosition)
		} else {
			r.failures[event.GlobalPosition] = plan
		}
	}
	r.mu.Unlock()

	if shouldFail {
		return plan.err
	}

	for _, cmd := range r.commands {
		if _, err := tx.Exec(ctx, `
INSERT INTO tx_reactor_outbox (reactor_name, global_position, command_type)
VALUES ($1, $2, $3)
`, r.name, event.GlobalPosition, cmd); err != nil {
			return fmt.Errorf("insert outbox %s for pos %d: %w", cmd, event.GlobalPosition, err)
		}
	}

	return nil
}

func TestTxReactor_HappyMultiRowFanOutAndFilters(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	setupTxReactorOutbox(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	reactor := newScriptedTxReactor("txr-fanout", "CmdA", "CmdB")
	observer := &testIntegrationObserver{}

	registry := consumerpkg.NewRegistry()
	if err := registry.AddTxReactor(
		reactor,
		consumerpkg.OnStreamTypes("Order"),
		consumerpkg.OnEventTypes("Order.event.1"),
	); err != nil {
		t.Fatalf("AddTxReactor() error = %v", err)
	}

	options := append(defaultConsumerOptions(), consumerpkg.WithObserver(observer))
	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, options...)

	// Append 2 Order events (only Order.event.1 matches) and 1 User event.
	orders := appendTestEvents(t, controlDB, eventStore, 2, "Order")
	users := appendTestEvents(t, controlDB, eventStore, 1, "User")
	latest := cursorOf(users)

	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, reactor.Name()); cp != latest {
			return fmt.Errorf("checkpoint = %+v, want %+v", cp, latest)
		}
		return nil
	})

	rows := getOutboxRows(t, controlDB, reactor.Name())
	if len(rows) != 2 {
		t.Fatalf("outbox rows = %+v, want 2 rows ([CmdA, CmdB]) for matching Order.event.1", rows)
	}
	if rows[0].GlobalPosition != orders[0].GlobalPosition || rows[0].CommandType != "CmdA" ||
		rows[1].GlobalPosition != orders[0].GlobalPosition || rows[1].CommandType != "CmdB" {
		t.Fatalf("unexpected outbox rows: %+v", rows)
	}
	if got := reactor.AttemptCount(orders[0].GlobalPosition); got != 1 {
		t.Fatalf("matching event attempts = %d, want 1", got)
	}
	if got := reactor.AttemptCount(orders[1].GlobalPosition); got != 0 {
		t.Fatalf("filtered event attempts = %d, want 0", got)
	}

	var sawMatchBatch bool
	for _, b := range observer.Batches() {
		if b.EventsHandled > 0 {
			sawMatchBatch = true
			if b.Detached || !b.IsReactor {
				t.Fatalf("BatchStats Detached=%v IsReactor=%v, want false/true", b.Detached, b.IsReactor)
			}
		}
	}
	if !sawMatchBatch {
		t.Fatal("expected observer batch with EventsHandled > 0")
	}

	harness.stop(t)
}

func TestTxReactor_StartPositionDefaultsAndOverrides(t *testing.T) {
	t.Run("default head skips settled history", func(t *testing.T) {
		controlDB := openTestDB(t)
		defer controlDB.Close()
		setupSchema(t, controlDB)
		setupTxReactorOutbox(t, controlDB)
		defer cleanupTables(t, controlDB)

		eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
		historical := appendTestEvents(t, controlDB, eventStore, 3, "Order")
		histHead := cursorOf(historical)

		reactor := newScriptedTxReactor("txr-head-default", "CmdA")
		registry := consumerpkg.NewRegistry()
		if err := registry.AddTxReactor(reactor); err != nil {
			t.Fatalf("AddTxReactor() error = %v", err)
		}

		harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, defaultConsumerOptions()...)
		if cp := getCheckpoint(t, controlDB, reactor.Name()); cp != histHead {
			t.Fatalf("initial checkpoint = %+v, want head %+v", cp, histHead)
		}

		live := appendTestEvents(t, controlDB, eventStore, 1, "Order")
		liveCursor := cursorOf(live)

		waitForErr(t, defaultWaitTimeout, func() error {
			if cp := getCheckpoint(t, controlDB, reactor.Name()); cp != liveCursor {
				return fmt.Errorf("checkpoint = %+v, want %+v", cp, liveCursor)
			}
			return nil
		})

		rows := getOutboxRows(t, controlDB, reactor.Name())
		if len(rows) != 1 || rows[0].GlobalPosition != live[0].GlobalPosition {
			t.Fatalf("outbox rows = %+v, want only live event pos %d", rows, live[0].GlobalPosition)
		}
		harness.stop(t)
	})

	t.Run("default head on empty store seeds zero and delivers all events", func(t *testing.T) {
		controlDB := openTestDB(t)
		defer controlDB.Close()
		setupSchema(t, controlDB)
		setupTxReactorOutbox(t, controlDB)
		defer cleanupTables(t, controlDB)

		eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
		reactor := newScriptedTxReactor("txr-head-empty", "CmdA")
		registry := consumerpkg.NewRegistry()
		if err := registry.AddTxReactor(reactor); err != nil {
			t.Fatalf("AddTxReactor() error = %v", err)
		}

		harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, defaultConsumerOptions()...)
		if cp := getCheckpoint(t, controlDB, reactor.Name()); cp != (store.Cursor{}) {
			t.Fatalf("initial empty checkpoint = %+v, want zero cursor", cp)
		}

		appended := appendTestEvents(t, controlDB, eventStore, 2, "Order")
		latest := cursorOf(appended)

		waitForErr(t, defaultWaitTimeout, func() error {
			if cp := getCheckpoint(t, controlDB, reactor.Name()); cp != latest {
				return fmt.Errorf("checkpoint = %+v, want %+v", cp, latest)
			}
			return nil
		})

		if rows := getOutboxRows(t, controlDB, reactor.Name()); len(rows) != 2 {
			t.Fatalf("outbox rows = %+v, want 2 rows", rows)
		}
		harness.stop(t)
	})

	t.Run("WithStartFromBeginning and WithStartFromCursor replay override", func(t *testing.T) {
		controlDB := openTestDB(t)
		defer controlDB.Close()
		setupSchema(t, controlDB)
		setupTxReactorOutbox(t, controlDB)
		defer cleanupTables(t, controlDB)

		eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
		first := appendTestEvents(t, controlDB, eventStore, 1, "Order")
		rest := appendTestEvents(t, controlDB, eventStore, 2, "Order")
		latest := cursorOf(rest)

		fromBegin := newScriptedTxReactor("txr-begin", "CmdA")
		fromCur := newScriptedTxReactor("txr-cursor", "CmdA")

		registry := consumerpkg.NewRegistry()
		if err := registry.AddTxReactor(fromBegin, consumerpkg.WithStartFromBeginning()); err != nil {
			t.Fatalf("AddTxReactor(begin) error = %v", err)
		}
		if err := registry.AddTxReactor(fromCur, consumerpkg.WithStartFromCursor(cursorOf(first))); err != nil {
			t.Fatalf("AddTxReactor(cursor) error = %v", err)
		}

		harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, defaultConsumerOptions()...)

		waitForErr(t, defaultWaitTimeout, func() error {
			if cp := getCheckpoint(t, controlDB, fromBegin.Name()); cp != latest {
				return fmt.Errorf("fromBegin checkpoint = %+v, want %+v", cp, latest)
			}
			if cp := getCheckpoint(t, controlDB, fromCur.Name()); cp != latest {
				return fmt.Errorf("fromCur checkpoint = %+v, want %+v", cp, latest)
			}
			return nil
		})

		if rows := getOutboxRows(t, controlDB, fromBegin.Name()); len(rows) != 3 {
			t.Fatalf("fromBegin outbox rows = %+v, want 3 rows", rows)
		}
		curRows := getOutboxRows(t, controlDB, fromCur.Name())
		if len(curRows) != 2 || curRows[0].GlobalPosition != rest[0].GlobalPosition || curRows[1].GlobalPosition != rest[1].GlobalPosition {
			t.Fatalf("fromCur outbox rows = %+v, want only positions [%d, %d]", curRows, rest[0].GlobalPosition, rest[1].GlobalPosition)
		}
		harness.stop(t)
	})
}

func TestTxReactor_AtomicityRollbackOnMidBatchError(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	setupTxReactorOutbox(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	reactor := newScriptedTxReactor("txr-atomic", "CmdA", "CmdB")

	registry := consumerpkg.NewRegistry()
	if err := registry.AddTxReactor(reactor, consumerpkg.WithFailurePolicy(consumerpkg.FailurePolicyRetry)); err != nil {
		t.Fatalf("AddTxReactor() error = %v", err)
	}

	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, defaultConsumerOptions()...)

	// Append 3 events in a single batch; fail on event #2 while event #1 writes inside tx.
	appended := appendTestEvents(t, controlDB, eventStore, 3, "Order")
	reactor.FailUntilCleared(appended[1].GlobalPosition, errors.New("mid-batch transient error"))
	latest := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		if reactor.AttemptCount(appended[1].GlobalPosition) < 2 {
			return errors.New("waiting for mid-batch failure retries")
		}
		return nil
	})

	// While failing, ZERO outbox rows from e1 may be committed and checkpoint must stay at (0, 0).
	if rows := getOutboxRows(t, controlDB, reactor.Name()); len(rows) != 0 {
		t.Fatalf("outbox rows during rollback = %+v, want 0 (whole batch must roll back)", rows)
	}
	if cp := getCheckpoint(t, controlDB, reactor.Name()); cp != (store.Cursor{}) {
		t.Fatalf("checkpoint during rollback = %+v, want zero cursor", cp)
	}

	reactor.ClearFailure(appended[1].GlobalPosition)

	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, reactor.Name()); cp != latest {
			return fmt.Errorf("checkpoint after recovery = %+v, want %+v", cp, latest)
		}
		return nil
	})

	rows := getOutboxRows(t, controlDB, reactor.Name())
	if len(rows) != 6 {
		t.Fatalf("outbox rows after recovery = %+v, want 6 rows (2 per event across 3 events)", rows)
	}
	harness.stop(t)
}

func TestTxReactor_FailFastDefaultStopsDaemon(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	setupTxReactorOutbox(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	reactor := newScriptedTxReactor("txr-failfast", "CmdA")
	observer := &testIntegrationObserver{}

	registry := consumerpkg.NewRegistry()
	if err := registry.AddTxReactor(reactor); err != nil {
		t.Fatalf("AddTxReactor() error = %v", err)
	}

	options := append(defaultConsumerOptions(),
		consumerpkg.WithMaxConsecutiveFailures(3),
		consumerpkg.WithObserver(observer),
	)
	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, options...)

	appended := appendTestEvents(t, controlDB, eventStore, 2, "Order")
	reactor.FailUntilCleared(appended[1].GlobalPosition, errors.New("buggy policy"))

	exitErr := harness.awaitExit(t, defaultWaitTimeout)
	if !errors.Is(exitErr, consumerpkg.ErrConsecutiveFailures) {
		t.Fatalf("daemon exit error = %v, want ErrConsecutiveFailures", exitErr)
	}

	if rows := getOutboxRows(t, controlDB, reactor.Name()); len(rows) != 0 {
		t.Fatalf("outbox rows after fail-fast = %+v, want 0 (no partial writes)", rows)
	}
	batches := observer.Batches()
	if len(batches) != 3 {
		t.Fatalf("observed batches = %d, want 3 failed fail-fast attempts", len(batches))
	}
	for i, b := range batches {
		if b.Detached || !b.IsReactor || b.Error == nil {
			t.Fatalf("batch[%d] = %+v, want Detached=false IsReactor=true Error!=nil", i, b)
		}
	}
}

func TestTxReactor_PermanentAndPoisonSkipsWholeBatch(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	setupTxReactorOutbox(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	reactor := newScriptedTxReactor("txr-perm-poison", "CmdA")
	observer := &testIntegrationObserver{}

	var poisonMu sync.Mutex
	var poisonBatches [][]store.PersistedEvent

	registry := consumerpkg.NewRegistry()
	if err := registry.AddTxReactor(
		reactor,
		consumerpkg.WithPoisonHandler(func(_ context.Context, _ string, evs []store.PersistedEvent, _ error) error {
			poisonMu.Lock()
			defer poisonMu.Unlock()
			poisonBatches = append(poisonBatches, append([]store.PersistedEvent(nil), evs...))
			return nil
		}),
	); err != nil {
		t.Fatalf("AddTxReactor() error = %v", err)
	}

	options := append(defaultConsumerOptions(), consumerpkg.WithObserver(observer))
	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, options...)

	// Append failing batch of 2 events (fails on second event).
	badBatch := appendTestEvents(t, controlDB, eventStore, 2, "Order")
	reactor.FailUntilCleared(badBatch[1].GlobalPosition, consumerfailure.Permanent(errors.New("unrecoverable")))
	badCursor := cursorOf(badBatch)

	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, reactor.Name()); cp != badCursor {
			return fmt.Errorf("checkpoint after poison skip = %+v, want %+v", cp, badCursor)
		}
		return nil
	})

	poisonMu.Lock()
	if len(poisonBatches) != 1 || len(poisonBatches[0]) != 2 {
		t.Fatalf("poisonBatches = %+v, want 1 whole batch of 2 events", poisonBatches)
	}
	poisonMu.Unlock()

	if rows := getOutboxRows(t, controlDB, reactor.Name()); len(rows) != 0 {
		t.Fatalf("outbox rows from poisoned batch = %+v, want 0", rows)
	}
	poisonStats := observer.PoisonSkipped()
	if len(poisonStats) != 1 || !poisonStats[0].IsReactor || poisonStats[0].EventCount != 2 {
		t.Fatalf("poisonStats = %+v, want 1 entry with IsReactor=true EventCount=2", poisonStats)
	}

	// Trailing events are processed cleanly.
	goodBatch := appendTestEvents(t, controlDB, eventStore, 1, "Order")
	goodCursor := cursorOf(goodBatch)

	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, reactor.Name()); cp != goodCursor {
			return fmt.Errorf("checkpoint after trailing event = %+v, want %+v", cp, goodCursor)
		}
		return nil
	})

	rows := getOutboxRows(t, controlDB, reactor.Name())
	if len(rows) != 1 || rows[0].GlobalPosition != goodBatch[0].GlobalPosition {
		t.Fatalf("outbox rows = %+v, want only trailing event pos %d", rows, goodBatch[0].GlobalPosition)
	}
	harness.stop(t)
}

func TestTxReactor_MaxRetriesWithPoisonAndWithoutPoison(t *testing.T) {
	t.Run("exhausts 1+2 retries then poisons whole batch", func(t *testing.T) {
		controlDB := openTestDB(t)
		defer controlDB.Close()
		setupSchema(t, controlDB)
		setupTxReactorOutbox(t, controlDB)
		defer cleanupTables(t, controlDB)

		eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
		reactor := newScriptedTxReactor("txr-retries-poison", "CmdA")

		var poisonMu sync.Mutex
		var poisonBatches [][]store.PersistedEvent

		registry := consumerpkg.NewRegistry()
		if err := registry.AddTxReactor(
			reactor,
			consumerpkg.WithMaxRetries(2),
			consumerpkg.WithPoisonHandler(func(_ context.Context, _ string, evs []store.PersistedEvent, _ error) error {
				poisonMu.Lock()
				defer poisonMu.Unlock()
				poisonBatches = append(poisonBatches, append([]store.PersistedEvent(nil), evs...))
				return nil
			}),
		); err != nil {
			t.Fatalf("AddTxReactor() error = %v", err)
		}

		harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, defaultConsumerOptions()...)

		appended := appendTestEvents(t, controlDB, eventStore, 2, "Order")
		reactor.FailUntilCleared(appended[1].GlobalPosition, errors.New("transient error"))
		latest := cursorOf(appended)

		waitForErr(t, defaultWaitTimeout, func() error {
			if cp := getCheckpoint(t, controlDB, reactor.Name()); cp != latest {
				return fmt.Errorf("checkpoint = %+v, want %+v", cp, latest)
			}
			return nil
		})

		if got := reactor.AttemptCount(appended[1].GlobalPosition); got != 3 {
			t.Fatalf("attempts = %d, want 3 (1 initial + 2 retries)", got)
		}
		poisonMu.Lock()
		if len(poisonBatches) != 1 || len(poisonBatches[0]) != 2 {
			t.Fatalf("poisonBatches = %+v, want 1 whole batch of 2 events", poisonBatches)
		}
		poisonMu.Unlock()
		if rows := getOutboxRows(t, controlDB, reactor.Name()); len(rows) != 0 {
			t.Fatalf("outbox rows = %+v, want 0 (whole batch rolled back)", rows)
		}
		harness.stop(t)
	})

	t.Run("exhausts without poison stops only TxReactor while sibling TxProjection runs", func(t *testing.T) {
		controlDB := openTestDB(t)
		defer controlDB.Close()
		setupSchema(t, controlDB)
		setupTxReactorOutbox(t, controlDB)
		defer cleanupTables(t, controlDB)

		eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
		reactor := newScriptedTxReactor("txr-retries-stop", "CmdA")
		healthy := newTestProjection("txp-sibling", "consumer-1", nil)

		registry := consumerpkg.NewRegistry()
		if err := registry.AddTxReactor(reactor, consumerpkg.WithMaxRetries(1)); err != nil {
			t.Fatalf("AddTxReactor() error = %v", err)
		}
		if err := registry.AddTxProjection(healthy); err != nil {
			t.Fatalf("AddTxProjection() error = %v", err)
		}

		harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, defaultConsumerOptions()...)

		first := appendTestEvents(t, controlDB, eventStore, 2, "Order")
		reactor.FailUntilCleared(first[1].GlobalPosition, errors.New("always fails"))

		waitForErr(t, defaultWaitTimeout, func() error {
			if reactor.AttemptCount(first[1].GlobalPosition) < 2 {
				return errors.New("waiting for TxReactor to exhaust 1+1 attempts")
			}
			if rows := getHandledRows(t, controlDB, healthy.Name()); len(rows) != len(first) {
				return fmt.Errorf("sibling handled = %d, want %d", len(rows), len(first))
			}
			return nil
		})

		second := appendTestEvents(t, controlDB, eventStore, 1, "Order")
		total := len(first) + len(second)

		waitForErr(t, defaultWaitTimeout, func() error {
			if rows := getHandledRows(t, controlDB, healthy.Name()); len(rows) != total {
				return fmt.Errorf("sibling handled = %d, want %d", len(rows), total)
			}
			return nil
		})

		select {
		case <-harness.done:
			t.Fatalf("daemon exited when TxReactor exhausted retries without poison: %v", harness.result)
		default:
		}
		if got := reactor.AttemptCount(first[1].GlobalPosition); got != 2 {
			t.Fatalf("stopped TxReactor attempts = %d, want 2 (must not restart)", got)
		}
		if rows := getOutboxRows(t, controlDB, reactor.Name()); len(rows) != 0 {
			t.Fatalf("outbox rows = %+v, want 0", rows)
		}
		harness.stop(t)
	})
}

func TestTxReactor_RestartResumesFromSavedCheckpoint(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	setupTxReactorOutbox(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	reactor1 := newScriptedTxReactor("txr-restart", "CmdA")
	reg1 := consumerpkg.NewRegistry()
	if err := reg1.AddTxReactor(reactor1); err != nil {
		t.Fatalf("AddTxReactor() error = %v", err)
	}

	h1 := startTestConsumerFromRegistry(t, "consumer-1", reg1, 8, defaultConsumerOptions()...)
	batch1 := appendTestEvents(t, controlDB, eventStore, 2, "Order")
	cursor1 := cursorOf(batch1)

	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, reactor1.Name()); cp != cursor1 {
			return fmt.Errorf("checkpoint = %+v, want %+v", cp, cursor1)
		}
		return nil
	})
	h1.stop(t)

	// Append events while daemon is stopped; restart must resume from cursor1, not jump to head.
	batch2 := appendTestEvents(t, controlDB, eventStore, 2, "Order")
	cursor2 := cursorOf(batch2)

	reactor2 := newScriptedTxReactor("txr-restart", "CmdA")
	reg2 := consumerpkg.NewRegistry()
	if err := reg2.AddTxReactor(reactor2); err != nil {
		t.Fatalf("AddTxReactor() restart error = %v", err)
	}

	h2 := startTestConsumerFromRegistry(t, "consumer-2", reg2, 8, defaultConsumerOptions()...)
	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, reactor2.Name()); cp != cursor2 {
			return fmt.Errorf("checkpoint after restart = %+v, want %+v", cp, cursor2)
		}
		return nil
	})

	rows := getOutboxRows(t, controlDB, reactor2.Name())
	if len(rows) != 4 {
		t.Fatalf("outbox rows after restart = %+v, want 4 distinct rows (no skip, no dupes)", rows)
	}
	if reactor2.AttemptCount(batch1[0].GlobalPosition) != 0 || reactor2.AttemptCount(batch1[1].GlobalPosition) != 0 {
		t.Fatalf("restarted reactor replayed already-committed events")
	}
	h2.stop(t)
}
