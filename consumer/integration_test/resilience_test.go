//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"

	consumerpkg "eventsalsa.dev/consumer"
	consumerpostgres "eventsalsa.dev/consumer/postgres"
)

// slowTxProjection is a transactional projection that holds its batch open for a
// fixed delay before writing, used to exercise graceful shutdown draining.
type slowTxProjection struct {
	name    string
	label   string
	delay   time.Duration
	entered chan struct{}
}

func (p *slowTxProjection) Name() string { return p.name }

//nolint:gocritic // hugeParam: implements the Projection contract
func (p *slowTxProjection) Handle(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error {
	select {
	case p.entered <- struct{}{}:
	default:
	}

	select {
	case <-time.After(p.delay):
	case <-ctx.Done():
		return ctx.Err()
	}

	_, err := tx.Exec(ctx, `
INSERT INTO test_projection_events (
	projection_name,
	global_position,
	stream_type,
	stream_id,
	event_type,
	handled_by,
	attempt_no
) VALUES ($1, $2, $3, $4, $5, $6, $7)
`, p.name, event.GlobalPosition, event.StreamType, event.StreamID, event.EventType, p.label, 1)
	if err != nil {
		return fmt.Errorf("insert slow projection row: %w", err)
	}

	return nil
}

// stubbornTxProjection blocks in its handler and deliberately ignores context
// cancellation, so shutdown has to give up after ShutdownTimeout.
type stubbornTxProjection struct {
	name     string
	label    string
	entered  chan struct{}
	release  chan struct{}
	finished chan struct{}
}

func (p *stubbornTxProjection) Name() string { return p.name }

//nolint:gocritic // hugeParam: implements the Projection contract
func (p *stubbornTxProjection) Handle(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error {
	defer close(p.finished)

	select {
	case p.entered <- struct{}{}:
	default:
	}

	<-p.release

	_, err := tx.Exec(ctx, `
INSERT INTO test_projection_events (
	projection_name,
	global_position,
	stream_type,
	stream_id,
	event_type,
	handled_by,
	attempt_no
) VALUES ($1, $2, $3, $4, $5, $6, $7)
`, p.name, event.GlobalPosition, event.StreamType, event.StreamID, event.EventType, p.label, 1)
	if err != nil {
		return fmt.Errorf("insert stubborn projection row: %w", err)
	}

	return nil
}

func saveCheckpointInTx(t *testing.T, ctx context.Context, db interface {
	Begin(context.Context) (pgx.Tx, error)
}, table, name string, cursor store.Cursor) {
	t.Helper()

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin save checkpoint transaction: %v", err)
	}
	if err := consumerpostgres.SaveCheckpoint(ctx, tx, table, name, cursor); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("save checkpoint %+v: %v", cursor, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit checkpoint %+v: %v", cursor, err)
	}
}

func TestCheckpointNeverRegresses(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	ctx := context.Background()
	table := consumerpostgres.DefaultCheckpointsTable
	const name = "monotonic-projection"

	getUpdatedAt := func() time.Time {
		t.Helper()
		var updatedAt time.Time
		if err := controlDB.QueryRow(ctx, `SELECT updated_at FROM consumer_checkpoints WHERE handler_name = $1`, name).Scan(&updatedAt); err != nil {
			t.Fatalf("query updated_at: %v", err)
		}
		return updatedAt
	}

	initial := store.Cursor{TransactionID: 10, GlobalPosition: 5}
	saveCheckpointInTx(t, ctx, controlDB, table, name, initial)
	initialUpdatedAt := getUpdatedAt()

	// Ensure PostgreSQL NOW() would advance if a row update executed.
	time.Sleep(10 * time.Millisecond)

	saveCheckpointInTx(t, ctx, controlDB, table, name, initial)
	if checkpoint := getCheckpoint(t, controlDB, name); checkpoint != initial {
		t.Fatalf("checkpoint=%+v, want %+v on equal write", checkpoint, initial)
	}
	if got := getUpdatedAt(); !got.Equal(initialUpdatedAt) {
		t.Fatalf("updated_at=%v, want %v: equal checkpoint write must not advance updated_at", got, initialUpdatedAt)
	}

	lowerTxHigherPos := store.Cursor{TransactionID: 9, GlobalPosition: 99}
	saveCheckpointInTx(t, ctx, controlDB, table, name, lowerTxHigherPos)
	if checkpoint := getCheckpoint(t, controlDB, name); checkpoint != initial {
		t.Fatalf("checkpoint=%+v, want %+v: a lower transaction ID must not regress the checkpoint even with higher global_position", checkpoint, initial)
	}
	if got := getUpdatedAt(); !got.Equal(initialUpdatedAt) {
		t.Fatalf("updated_at=%v, want %v: regressed transaction ID write must not advance updated_at", got, initialUpdatedAt)
	}

	sameTxLowerPos := store.Cursor{TransactionID: 10, GlobalPosition: 3}
	saveCheckpointInTx(t, ctx, controlDB, table, name, sameTxLowerPos)
	if checkpoint := getCheckpoint(t, controlDB, name); checkpoint != initial {
		t.Fatalf("checkpoint=%+v, want %+v: a lower global_position at equal transaction ID must not regress the checkpoint", checkpoint, initial)
	}
	if got := getUpdatedAt(); !got.Equal(initialUpdatedAt) {
		t.Fatalf("updated_at=%v, want %v: regressed global_position write must not advance updated_at", got, initialUpdatedAt)
	}

	higherTxLowerPos := store.Cursor{TransactionID: 11, GlobalPosition: 1}
	saveCheckpointInTx(t, ctx, controlDB, table, name, higherTxLowerPos)
	if checkpoint := getCheckpoint(t, controlDB, name); checkpoint != higherTxLowerPos {
		t.Fatalf("checkpoint=%+v, want %+v: a higher transaction ID must advance the checkpoint even with lower global_position", checkpoint, higherTxLowerPos)
	}
	if got := getUpdatedAt(); !got.After(initialUpdatedAt) {
		t.Fatalf("updated_at=%v, want after %v: advancing checkpoint must update updated_at", got, initialUpdatedAt)
	}
}

func TestHeartbeatRegistrationLossIsFatal(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	projection := newTestProjection("heartbeat-fatal", "consumer-1", nil)
	harness := startTestConsumer(t, "consumer-1", []*testProjection{projection}, defaultConsumerOptions()...)

	waitForErr(t, defaultWaitTimeout, func() error {
		assignments := getAssignments(t, controlDB)
		if len(assignments) != 1 || !assignments[0].Assigned {
			return errors.New("projection not assigned yet")
		}
		return nil
	})

	if _, err := controlDB.Exec(context.Background(),
		`DELETE FROM consumer_instances WHERE instance_id = $1`, pgUUID(harness.daemon.ID())); err != nil {
		t.Fatalf("delete registration row: %v", err)
	}

	err := harness.awaitExit(t, defaultWaitTimeout)
	if err == nil {
		t.Fatal("daemon exited without an error after losing its registration")
	}
	if !errors.Is(err, consumerpostgres.ErrInstanceRegistrationMissing) {
		t.Fatalf("fatal error = %v, want ErrInstanceRegistrationMissing", err)
	}
}

func TestMaxConsecutiveFailuresIsFatal(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	projection := newTestProjection("always-failing", "consumer-1", nil)
	projection.handleErr = errors.New("projection always fails")

	options := append(defaultConsumerOptions(), consumerpkg.WithMaxConsecutiveFailures(2))
	harness := startTestConsumer(t, "consumer-1", []*testProjection{projection}, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		assignments := getAssignments(t, controlDB)
		if len(assignments) != 1 || !assignments[0].Assigned {
			return errors.New("projection not assigned yet")
		}
		return nil
	})

	appendTestEvents(t, controlDB, eventStore, 1, "Order")

	err := harness.awaitExit(t, defaultWaitTimeout)
	if err == nil {
		t.Fatal("daemon exited without an error after exceeding max consecutive failures")
	}
	if !errors.Is(err, consumerpkg.ErrConsecutiveFailures) {
		t.Fatalf("fatal error = %v, want ErrConsecutiveFailures", err)
	}
}

func TestGracefulShutdownDrainsInFlightBatch(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	projection := &slowTxProjection{
		name:    "slow-drain",
		label:   "consumer-1",
		delay:   500 * time.Millisecond,
		entered: make(chan struct{}, 8),
	}

	options := append(defaultConsumerOptions(), consumerpkg.WithShutdownTimeout(5*time.Second))
	harness := startTestConsumerWithProjections(t, "consumer-1", []consumerpkg.TxProjection{projection}, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		assignments := getAssignments(t, controlDB)
		if len(assignments) != 1 || !assignments[0].Assigned {
			return errors.New("projection not assigned yet")
		}
		return nil
	})

	appended := appendTestEvents(t, controlDB, eventStore, 1, "Order")
	latest := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		select {
		case <-projection.entered:
			return nil
		default:
			return errors.New("slow handler was not entered yet")
		}
	})

	harness.stop(t)

	if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != latest {
		t.Fatalf("checkpoint=%+v want %+v: an in-flight batch should drain within ShutdownTimeout", checkpoint, latest)
	}
	if rows := getHandledRows(t, controlDB, projection.Name()); len(rows) != 1 {
		t.Fatalf("handled rows=%d, want 1 after draining", len(rows))
	}
}

func TestGracefulShutdownDrainsInFlightDetachedHandler(t *testing.T) {
	strategies := []struct {
		name     string
		strategy consumerpkg.LeaderStrategy
	}{
		{name: "advisory", strategy: consumerpkg.LeaderStrategyAdvisory},
		{name: "lease", strategy: consumerpkg.LeaderStrategyLease},
	}

	for _, tc := range strategies {
		t.Run(tc.name, func(t *testing.T) {
			controlDB := openTestDB(t)
			defer controlDB.Close()
			setupSchema(t, controlDB)
			defer cleanupTables(t, controlDB)

			eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
			projection := &gatedDetachedProjection{
				name:    "slow-detached-drain-" + tc.name,
				entered: make(chan struct{}, 1),
				gate:    make(chan struct{}),
			}

			registry := consumerpkg.NewRegistry()
			if err := registry.AddDetachedProjection(projection); err != nil {
				t.Fatalf("register detached projection: %v", err)
			}

			options := append(defaultConsumerOptions(),
				consumerpkg.WithLeaderStrategy(tc.strategy),
				consumerpkg.WithShutdownTimeout(5*time.Second),
			)
			harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, options...)

			waitForErr(t, defaultWaitTimeout, func() error {
				assignments := getAssignments(t, controlDB)
				if len(assignments) != 1 || !assignments[0].Assigned {
					return errors.New("projection not assigned yet")
				}
				return nil
			})

			appended := appendTestEvents(t, controlDB, eventStore, 1, "Order")
			latest := cursorOf(appended)

			waitForErr(t, defaultWaitTimeout, func() error {
				select {
				case <-projection.entered:
					return nil
				default:
					return errors.New("detached handler was not entered yet")
				}
			})

			harness.cancel()
			time.Sleep(150 * time.Millisecond)

			// Verify the instance row remains present while the detached handler is still draining.
			var countWhileDraining int
			if err := controlDB.QueryRow(context.Background(),
				`SELECT COUNT(*) FROM consumer_instances WHERE instance_id = $1`, pgUUID(harness.daemon.ID())).Scan(&countWhileDraining); err != nil {
				t.Fatalf("query consumer_instances while draining: %v", err)
			}
			if countWhileDraining != 1 {
				t.Fatalf("consumer_instances count while draining = %d, want 1", countWhileDraining)
			}

			close(projection.gate)
			harness.stop(t)

			if got := projection.AppliedCount(); got != 1 {
				t.Fatalf("appliedCount=%d, want 1 after graceful shutdown", got)
			}
			if checkpoint := getCheckpoint(t, controlDB, projection.Name()); checkpoint != latest {
				t.Fatalf("checkpoint=%+v, want %+v after graceful shutdown", checkpoint, latest)
			}

			var countAfterShutdown int
			if err := controlDB.QueryRow(context.Background(),
				`SELECT COUNT(*) FROM consumer_instances WHERE instance_id = $1`, pgUUID(harness.daemon.ID())).Scan(&countAfterShutdown); err != nil {
				t.Fatalf("query consumer_instances after shutdown: %v", err)
			}
			if countAfterShutdown != 0 {
				t.Fatalf("consumer_instances count after shutdown = %d, want 0", countAfterShutdown)
			}
		})
	}
}

func TestShutdownTimeout_ForceCancelsHandlerThatIgnoresContext(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	projection := &stubbornTxProjection{
		name:     "stubborn-projection",
		label:    "consumer-1",
		entered:  make(chan struct{}, 8),
		release:  make(chan struct{}),
		finished: make(chan struct{}),
	}

	registry := consumerpkg.NewRegistry()
	if err := registry.AddTxProjection(projection); err != nil {
		t.Fatalf("register projection: %v", err)
	}

	options := append(defaultConsumerOptions(), consumerpkg.WithShutdownTimeout(300*time.Millisecond))
	harness := startTestConsumerFromRegistry(t, "consumer-1", registry, 8, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		assignments := getAssignments(t, controlDB)
		if len(assignments) != 1 || !assignments[0].Assigned {
			return errors.New("projection not assigned yet")
		}
		return nil
	})

	appendTestEvents(t, controlDB, eventStore, 1, "Order")

	waitForErr(t, defaultWaitTimeout, func() error {
		select {
		case <-projection.entered:
			return nil
		default:
			return errors.New("stubborn handler was not entered yet")
		}
	})

	start := time.Now()
	harness.stop(t)
	elapsed := time.Since(start)

	// Release the leaked handler goroutine and wait for it to finish before the
	// test tears down the pool or the tables.
	close(projection.release)
	select {
	case <-projection.finished:
	case <-time.After(3 * time.Second):
		t.Fatal("stubborn handler did not finish after release")
	}

	if elapsed > 5*time.Second {
		t.Fatalf("shutdown took %v; it should give up after ShutdownTimeout instead of blocking", elapsed)
	}
	if checkpoint := getCheckpoint(t, controlDB, projection.Name()); !checkpoint.IsZero() {
		t.Fatalf("checkpoint=%+v, want zero: a batch canceled by shutdown must not be checkpointed", checkpoint)
	}
}

func TestRealSerializationFailureIsRetried(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	const name = "serialization-recovery"
	ctx := context.Background()

	seedCheckpoint(t, controlDB, name, store.Cursor{})

	// A sequence-backed trigger raises a genuine SQLSTATE 40001 from the server on
	// the first checkpoint update, then lets later updates through. Sequences are
	// not rolled back, so the fault fires exactly once.
	statements := []string{
		`CREATE SEQUENCE IF NOT EXISTS cp_fault_seq`,
		`CREATE OR REPLACE FUNCTION cp_fault_40001() RETURNS trigger AS $$
BEGIN
	IF nextval('cp_fault_seq') <= 1 THEN
		RAISE EXCEPTION 'serialization failure' USING ERRCODE = '40001';
	END IF;
	RETURN NEW;
END $$ LANGUAGE plpgsql`,
		`CREATE TRIGGER cp_fault_trigger BEFORE UPDATE ON consumer_checkpoints
FOR EACH ROW EXECUTE FUNCTION cp_fault_40001()`,
	}
	for _, statement := range statements {
		if _, err := controlDB.Exec(ctx, statement); err != nil {
			t.Fatalf("install fault trigger: %v", err)
		}
	}

	options := append(defaultConsumerOptions(), consumerpkg.WithMaxConsecutiveFailures(0))
	harness := startTestConsumer(t, "consumer-1", []*testProjection{
		newTestProjection(name, "consumer-1", nil),
	}, options...)

	waitForErr(t, defaultWaitTimeout, func() error {
		assignments := getAssignments(t, controlDB)
		if len(assignments) != 1 || !assignments[0].Assigned {
			return errors.New("projection not assigned yet")
		}
		return nil
	})

	appended := appendTestEvents(t, controlDB, eventStore, 2, "Order")
	latest := cursorOf(appended)

	waitForErr(t, defaultWaitTimeout, func() error {
		if checkpoint := getCheckpoint(t, controlDB, name); checkpoint != latest {
			return fmt.Errorf("checkpoint=%+v want %+v after the serialization failure", checkpoint, latest)
		}
		return nil
	})

	var fired int64
	if err := controlDB.QueryRow(ctx, `SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM cp_fault_seq`).Scan(&fired); err != nil {
		t.Fatalf("read fault sequence: %v", err)
	}
	if fired < 1 {
		t.Fatalf("fault sequence fired %d times, want at least 1", fired)
	}

	harness.stop(t)
}

func TestErrgroupPropagatesFatalToSibling(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	sharedDB := openTestDB(t)
	defer sharedDB.Close()

	projection1 := newTestProjection("errgroup-1", "daemon-1", nil)
	projection2 := newTestProjection("errgroup-2", "daemon-2", nil)

	daemon1, err := consumerpkg.New(sharedDB, eventStore,
		consumerpkg.FromHandlers(projection1), defaultConsumerOptions()...)
	if err != nil {
		t.Fatalf("create daemon1: %v", err)
	}
	daemon2, err := consumerpkg.New(sharedDB, eventStore,
		consumerpkg.FromHandlers(projection2), defaultConsumerOptions()...)
	if err != nil {
		t.Fatalf("create daemon2: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	g, gCtx := errgroup.WithContext(ctx)
	g.Go(func() error { return daemon1.Start(gCtx) })
	g.Go(func() error { return daemon2.Start(gCtx) })

	readyCtx, readyCancel := context.WithTimeout(context.Background(), defaultWaitTimeout)
	defer readyCancel()
	if err := daemon1.WaitReady(readyCtx); err != nil {
		t.Fatalf("daemon1 WaitReady: %v", err)
	}
	if err := daemon2.WaitReady(readyCtx); err != nil {
		t.Fatalf("daemon2 WaitReady: %v", err)
	}

	if _, err := controlDB.Exec(context.Background(),
		`DELETE FROM consumer_instances WHERE instance_id = $1`, pgUUID(daemon1.ID())); err != nil {
		t.Fatalf("delete daemon-1 registration: %v", err)
	}

	resultCh := make(chan error, 1)
	go func() {
		resultCh <- g.Wait()
	}()

	select {
	case err := <-resultCh:
		if err == nil {
			t.Fatal("errgroup.Wait() returned nil, want the fatal error from daemon-1")
		}
	case <-time.After(defaultWaitTimeout):
		t.Fatal("timeout waiting for errgroup.Wait() to return after a sibling fatal")
	}
}
