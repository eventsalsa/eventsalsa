//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"

	consumerpkg "eventsalsa.dev/consumer"
	consumerpostgres "eventsalsa.dev/consumer/postgres"
)

type matrixDaemon struct {
	daemon *consumerpkg.Daemon
	cancel context.CancelFunc
	done   chan error
	pool   *pgxpool.Pool
}

func startMatrixDaemon(
	t testing.TB,
	eventStore *storepostgres.Store,
	registry *consumerpkg.Registry,
	opts ...consumerpkg.Option,
) (*matrixDaemon, error) {
	t.Helper()

	pool := openTestDBWithMaxConns(t, 8)
	return startMatrixDaemonWithPool(t, pool, eventStore, registry, true, opts...)
}

func startMatrixDaemonWithPool(
	t testing.TB,
	pool *pgxpool.Pool,
	eventStore *storepostgres.Store,
	registry *consumerpkg.Registry,
	closePoolOnStop bool,
	opts ...consumerpkg.Option,
) (*matrixDaemon, error) {
	t.Helper()

	daemon, err := consumerpkg.New(pool, eventStore, registry, opts...)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	go func() {
		done <- daemon.Start(ctx)
	}()

	md := &matrixDaemon{
		daemon: daemon,
		cancel: cancel,
		done:   done,
	}
	if closePoolOnStop {
		md.pool = pool
	}

	readyCtx, readyCancel := context.WithTimeout(context.Background(), defaultWaitTimeout)
	defer readyCancel()

	err = daemon.WaitReady(readyCtx)
	return md, err
}

func (m *matrixDaemon) stop(tb testing.TB) {
	tb.Helper()

	if m == nil {
		return
	}
	m.daemon.Stop()
	m.cancel()

	select {
	case err := <-m.done:
		if err != nil && !errors.Is(err, context.Canceled) {
			tb.Logf("matrix daemon exited with error: %v", err)
		}
	case <-time.After(consumerShutdownTimeout):
		tb.Errorf("timed out waiting for matrix daemon shutdown")
	}

	if m.pool != nil {
		m.pool.Close()
		m.pool = nil
	}
}

func (m *matrixDaemon) awaitExit(tb testing.TB) error {
	tb.Helper()

	select {
	case err := <-m.done:
		if m.pool != nil {
			m.pool.Close()
			m.pool = nil
		}
		return err
	case <-time.After(defaultWaitTimeout):
		tb.Fatalf("timed out waiting for daemon.Start to exit")
		return nil
	}
}

func testPostgresConnStr() string {
	host := os.Getenv("POSTGRES_HOST")
	if host == "" {
		host = "localhost"
	}
	port := os.Getenv("POSTGRES_PORT")
	if port == "" {
		port = "5432"
	}
	user := os.Getenv("POSTGRES_USER")
	if user == "" {
		user = "postgres"
	}
	password := os.Getenv("POSTGRES_PASSWORD")
	if password == "" {
		password = "postgres"
	}
	dbName := os.Getenv("POSTGRES_DB")
	if dbName == "" {
		dbName = "eventsalsa_consumer_test"
	}
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable", user, password, host, port, dbName)
}

func setupIsolatedConsumerSchema(t testing.TB, db *pgxpool.Pool, schema string) {
	t.Helper()

	ctx := context.Background()
	if _, err := db.Exec(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE`, schema)); err != nil {
		t.Fatalf("drop %s schema: %v", schema, err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec(context.Background(), fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE`, schema)); err != nil {
			t.Logf("cleanup drop %s schema: %v", schema, err)
		}
	})

	ddl := generateConsumerSQLForSchema(t, t.TempDir(), schema)
	if _, err := db.Exec(ctx, string(ddl)); err != nil {
		t.Fatalf("execute %s consumer migration: %v", schema, err)
	}
}

func assertImmediateStartupMetadata(t testing.TB, db *pgxpool.Pool, instanceID uuid.UUID, handlerName string, wantCheckpoint store.Cursor) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if !instanceRowExists(t, db, instanceID) {
		t.Fatalf("instance %s not registered immediately after WaitReady", instanceID)
	}

	var cpCount int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM consumer_checkpoints WHERE handler_name = $1`, handlerName).Scan(&cpCount); err != nil {
		t.Fatalf("count checkpoints: %v", err)
	}
	if cpCount != 1 {
		t.Fatalf("checkpoint row count for %s immediately after WaitReady = %d, want 1", handlerName, cpCount)
	}
	if got := getCheckpoint(t, db, handlerName); got != wantCheckpoint {
		t.Fatalf("initial checkpoint for %s immediately after WaitReady = %+v, want %+v", handlerName, got, wantCheckpoint)
	}

	var assignCount int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM consumer_assignments WHERE handler_name = $1`, handlerName).Scan(&assignCount); err != nil {
		t.Fatalf("count assignments: %v", err)
	}
	if assignCount != 1 {
		t.Fatalf("assignment row count for %s immediately after WaitReady = %d, want 1", handlerName, assignCount)
	}
}

// Scenario 1: Happy regression test for StartFromHead immediate write after WaitReady across repeated runs.
func TestStartupReadiness_StartFromHead_ImmediateWriteNeverSkipped(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())

	for iter := range 5 {
		t.Run(fmt.Sprintf("iteration_%d", iter+1), func(t *testing.T) {
			cleanupTables(t, controlDB)

			historical := appendTestEvents(t, controlDB, eventStore, 3, "Order")
			histCursor := cursorOf(historical)

			headCore := &scriptedDetachedProjection{name: "matrix-head-reactor"}
			beginProj := newTestProjection("matrix-begin-proj", "daemon-1", nil)

			reg := consumerpkg.NewRegistry()
			if err := reg.AddReactor(&scriptedReactor{core: headCore}, consumerpkg.WithStartFromHead()); err != nil {
				t.Fatalf("register head reactor: %v", err)
			}
			if err := reg.AddTxProjection(beginProj); err != nil {
				t.Fatalf("register begin projection: %v", err)
			}

			md, readyErr := startMatrixDaemon(t, eventStore, reg, defaultConsumerOptions()...)
			defer md.stop(t)
			if readyErr != nil {
				t.Fatalf("WaitReady failed: %v", readyErr)
			}

			assertImmediateStartupMetadata(t, controlDB, md.daemon.ID(), headCore.Name(), histCursor)

			// Append live events on the very next call without sleeping or polling SQL.
			live := appendTestEvents(t, controlDB, eventStore, 3, "Order")
			latest := cursorOf(live)

			waitForErr(t, defaultWaitTimeout, func() error {
				if cp := getCheckpoint(t, controlDB, headCore.Name()); cp != latest {
					return fmt.Errorf("head checkpoint = %+v, want %+v", cp, latest)
				}
				if cp := getCheckpoint(t, controlDB, beginProj.Name()); cp != latest {
					return fmt.Errorf("begin checkpoint = %+v, want %+v", cp, latest)
				}
				return nil
			})

			for _, ev := range historical {
				if headCore.timesApplied(ev.GlobalPosition) != 0 {
					t.Fatalf("historical event %d was applied by head reactor", ev.GlobalPosition)
				}
			}
			for _, ev := range live {
				if headCore.timesApplied(ev.GlobalPosition) != 1 {
					t.Fatalf("live event %d applied %d times by head reactor, want 1", ev.GlobalPosition, headCore.timesApplied(ev.GlobalPosition))
				}
			}
			if got := len(getHandledRows(t, controlDB, beginProj.Name())); got != 6 {
				t.Fatalf("beginProj handled %d rows, want 6", got)
			}
		})
	}
}

// Scenario 2: Empty event store cold boot with StartFromHead + immediate live write.
func TestStartupReadiness_EmptyStore_ImmediateWriteNeverSkipped(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	headCore := &scriptedDetachedProjection{name: "empty-head-reactor"}

	reg := consumerpkg.NewRegistry()
	if err := reg.AddReactor(&scriptedReactor{core: headCore}, consumerpkg.WithStartFromHead()); err != nil {
		t.Fatalf("register reactor: %v", err)
	}

	md, readyErr := startMatrixDaemon(t, eventStore, reg, defaultConsumerOptions()...)
	defer md.stop(t)
	if readyErr != nil {
		t.Fatalf("WaitReady: %v", readyErr)
	}

	assertImmediateStartupMetadata(t, controlDB, md.daemon.ID(), headCore.Name(), store.Cursor{})

	live := appendTestEvents(t, controlDB, eventStore, 2, "Order")
	latest := cursorOf(live)

	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, headCore.Name()); cp != latest {
			return fmt.Errorf("checkpoint = %+v, want %+v", cp, latest)
		}
		return nil
	})

	for _, ev := range live {
		if headCore.timesApplied(ev.GlobalPosition) != 1 {
			t.Fatalf("live event %d applied=%d, want 1", ev.GlobalPosition, headCore.timesApplied(ev.GlobalPosition))
		}
	}
}

// Scenario 3: Goroutine scheduling race where WaitReady callers block before Start begins.
func TestStartupReadiness_ConcurrentGoroutineScheduling_WaitReadyBeforeStart(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	headCore := &scriptedDetachedProjection{name: "pre-start-head-reactor"}
	reg := consumerpkg.NewRegistry()
	if err := reg.AddReactor(&scriptedReactor{core: headCore}, consumerpkg.WithStartFromHead()); err != nil {
		t.Fatalf("register reactor: %v", err)
	}

	daemonDB := openTestDBWithMaxConns(t, 8)
	defer daemonDB.Close()
	daemon, err := consumerpkg.New(daemonDB, eventStore, reg, defaultConsumerOptions()...)
	if err != nil {
		t.Fatalf("create daemon: %v", err)
	}

	const waiterCount = 3
	waitErrs := make(chan error, waiterCount)
	waitersEntered := make(chan struct{}, waiterCount)

	for range waiterCount {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), defaultWaitTimeout)
			defer cancel()
			waitersEntered <- struct{}{}
			waitErrs <- daemon.WaitReady(ctx)
		}()
	}

	for range waiterCount {
		<-waitersEntered
	}
	time.Sleep(100 * time.Millisecond)

	startCtx, cancelStart := context.WithCancel(context.Background())
	startDone := make(chan error, 1)
	go func() {
		startDone <- daemon.Start(startCtx)
	}()
	defer func() {
		daemon.Stop()
		cancelStart()
		select {
		case err := <-startDone:
			if err != nil {
				t.Errorf("concurrent scheduling daemon exit error: %v", err)
			}
		case <-time.After(consumerShutdownTimeout):
			t.Error("timeout stopping concurrent scheduling daemon")
		}
	}()

	for range waiterCount {
		if err := <-waitErrs; err != nil {
			t.Fatalf("concurrent WaitReady failed: %v", err)
		}
	}

	live := appendTestEvents(t, controlDB, eventStore, 3, "Order")
	latest := cursorOf(live)

	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, headCore.Name()); cp != latest {
			return fmt.Errorf("checkpoint = %+v, want %+v", cp, latest)
		}
		return nil
	})
	for _, ev := range live {
		if headCore.timesApplied(ev.GlobalPosition) != 1 {
			t.Fatalf("event %d applied=%d, want 1", ev.GlobalPosition, headCore.timesApplied(ev.GlobalPosition))
		}
	}
}

// Scenario 4: Cluster leader + standby follower unblocks WaitReady without waiting for local assignments.
func TestStartupReadiness_ClusterLeaderAndStandbyFollower_UnblocksWithoutDeadlock(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	coreA := &scriptedDetachedProjection{name: "single-cluster-handler"}
	coreB := &scriptedDetachedProjection{name: "single-cluster-handler"}

	makeReg := func(c *scriptedDetachedProjection) *consumerpkg.Registry {
		r := consumerpkg.NewRegistry()
		if err := r.AddReactor(&scriptedReactor{core: c}, consumerpkg.WithStartFromHead()); err != nil {
			t.Fatalf("register reactor: %v", err)
		}
		return r
	}

	opts := append(defaultConsumerOptions(),
		consumerpkg.WithLeaderStrategy(consumerpkg.LeaderStrategyAdvisory),
		consumerpkg.WithRebalanceInterval(5*time.Second),
	)

	leader, err := startMatrixDaemon(t, eventStore, makeReg(coreA), opts...)
	defer leader.stop(t)
	if err != nil {
		t.Fatalf("leader WaitReady: %v", err)
	}

	waitForErr(t, defaultWaitTimeout, func() error {
		if !leader.daemon.IsLeader() {
			return fmt.Errorf("leader not elected yet")
		}
		return nil
	})

	standby, err := startMatrixDaemon(t, eventStore, makeReg(coreB), opts...)
	defer standby.stop(t)
	if err != nil {
		t.Fatalf("standby follower WaitReady deadlocked or failed: %v", err)
	}
	if standby.daemon.IsLeader() {
		t.Fatal("standby unexpectedly became leader while leader held lock")
	}

	live := appendTestEvents(t, controlDB, eventStore, 3, "Order")
	latest := cursorOf(live)

	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, "single-cluster-handler"); cp != latest {
			return fmt.Errorf("checkpoint = %+v, want %+v", cp, latest)
		}
		return nil
	})

	for _, ev := range live {
		total := coreA.timesApplied(ev.GlobalPosition) + coreB.timesApplied(ev.GlobalPosition)
		if total != 1 {
			t.Fatalf("event %d cluster executions = %d (a=%d, b=%d), want 1",
				ev.GlobalPosition, total, coreA.timesApplied(ev.GlobalPosition), coreB.timesApplied(ev.GlobalPosition))
		}
	}
}

// Scenario 5: NotifyDispatcher with large fallback poll interval delivers immediate write after WaitReady.
func TestStartupReadiness_NotifyDispatcher_ImmediateWriteNeverLost(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	const notifyCh = "startup_matrix_notify"
	eventStore := storepostgres.NewStore(storepostgres.NewStoreConfig(
		storepostgres.WithNotifyChannel(notifyCh),
	))

	headCore := &scriptedDetachedProjection{name: "notify-head-reactor"}
	reg := consumerpkg.NewRegistry()
	if err := reg.AddReactor(&scriptedReactor{core: headCore}, consumerpkg.WithStartFromHead()); err != nil {
		t.Fatalf("register reactor: %v", err)
	}

	opts := append(defaultConsumerOptions(),
		consumerpkg.WithDispatcherStrategy(consumerpkg.DispatcherStrategyNotify),
		consumerpkg.WithNotifyConnectionString(testPostgresConnStr()),
		consumerpkg.WithNotifyChannel(notifyCh),
		consumerpkg.WithPollInterval(15*time.Second),
		consumerpkg.WithMaxPollInterval(15*time.Second),
	)

	md, err := startMatrixDaemon(t, eventStore, reg, opts...)
	defer md.stop(t)
	if err != nil {
		t.Fatalf("notify WaitReady: %v", err)
	}

	live := appendTestEvents(t, controlDB, eventStore, 2, "Order")
	latest := cursorOf(live)

	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, headCore.Name()); cp != latest {
			return fmt.Errorf("notify checkpoint = %+v, want %+v", cp, latest)
		}
		return nil
	})

	for _, ev := range live {
		if headCore.timesApplied(ev.GlobalPosition) != 1 {
			t.Fatalf("notify event %d applied=%d, want 1", ev.GlobalPosition, headCore.timesApplied(ev.GlobalPosition))
		}
	}
}

// Scenario 6: Restarting the same Daemon instance after clean stop waits for Run 2 initialization cleanly.
func TestStartupReadiness_DaemonRestartAfterCleanStop(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	headCore := &scriptedDetachedProjection{name: "restart-head-reactor"}
	reg := consumerpkg.NewRegistry()
	if err := reg.AddReactor(&scriptedReactor{core: headCore}, consumerpkg.WithStartFromHead()); err != nil {
		t.Fatalf("register reactor: %v", err)
	}

	daemonDB := openTestDBWithMaxConns(t, 8)
	defer daemonDB.Close()
	daemon, err := consumerpkg.New(daemonDB, eventStore, reg, defaultConsumerOptions()...)
	if err != nil {
		t.Fatalf("create daemon: %v", err)
	}

	// Run 1
	ctx1, cancel1 := context.WithCancel(context.Background())
	done1 := make(chan error, 1)
	go func() {
		done1 <- daemon.Start(ctx1)
	}()

	readyCtx1, readyCancel1 := context.WithTimeout(context.Background(), defaultWaitTimeout)
	if err := daemon.WaitReady(readyCtx1); err != nil {
		readyCancel1()
		t.Fatalf("run 1 WaitReady: %v", err)
	}
	readyCancel1()

	e1 := appendTestEvents(t, controlDB, eventStore, 1, "Order")[0]
	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, headCore.Name()); cp != cursorOfEvent(e1) {
			return fmt.Errorf("run 1 checkpoint = %+v, want %+v", cp, cursorOfEvent(e1))
		}
		return nil
	})

	daemon.Stop()
	cancel1()
	if err := <-done1; err != nil {
		t.Fatalf("run 1 exit error: %v", err)
	}

	// Append while daemon is stopped; existing checkpoint ensures it is NOT skipped on restart.
	e2 := appendTestEvents(t, controlDB, eventStore, 1, "Order")[0]

	// Run 2 on same *Daemon
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan error, 1)
	go func() {
		done2 <- daemon.Start(ctx2)
	}()
	defer func() {
		daemon.Stop()
		cancel2()
		if exitErr := <-done2; exitErr != nil {
			t.Errorf("run 2 exit error: %v", exitErr)
		}
	}()

	readyCtx2, readyCancel2 := context.WithTimeout(context.Background(), defaultWaitTimeout)
	defer readyCancel2()
	if err := daemon.WaitReady(readyCtx2); err != nil {
		t.Fatalf("run 2 WaitReady: %v", err)
	}

	e3 := appendTestEvents(t, controlDB, eventStore, 1, "Order")[0]
	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, headCore.Name()); cp != cursorOfEvent(e3) {
			return fmt.Errorf("run 2 checkpoint = %+v, want %+v", cp, cursorOfEvent(e3))
		}
		return nil
	})

	for _, ev := range []store.PersistedEvent{e1, e2, e3} {
		if headCore.timesApplied(ev.GlobalPosition) != 1 {
			t.Fatalf("event %d applied %d times across restart, want 1", ev.GlobalPosition, headCore.timesApplied(ev.GlobalPosition))
		}
	}
}

// Scenario 7: MVCC uncommitted transaction behind settled head + concurrent commit after WaitReady.
func TestStartupContention_MVCCUncommittedBlockerAndHeadRace_NoEventSkipped(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	settled := appendTestEvents(t, controlDB, eventStore, 1, "Order")
	e1Cursor := cursorOfEvent(settled[0])

	openTx := beginControlledAppend(t, controlDB, eventStore, testEventBatch{StreamType: "Order", Count: 1})
	eOpen := openTx.events[0]
	eConcurrent := appendTestEvents(t, controlDB, eventStore, 1, "Order")[0]

	var applied []int64
	var mu sync.Mutex
	headCore := &scriptedDetachedProjection{
		name: "mvcc-waitready-reactor",
		onHandle: func(ev store.PersistedEvent) {
			mu.Lock()
			applied = append(applied, ev.GlobalPosition)
			mu.Unlock()
		},
	}
	reg := consumerpkg.NewRegistry()
	if err := reg.AddReactor(&scriptedReactor{core: headCore}, consumerpkg.WithStartFromHead()); err != nil {
		openTx.Rollback(t)
		t.Fatalf("register reactor: %v", err)
	}

	md, readyErr := startMatrixDaemon(t, eventStore, reg, defaultConsumerOptions()...)
	defer md.stop(t)
	if readyErr != nil {
		openTx.Rollback(t)
		t.Fatalf("WaitReady: %v", readyErr)
	}

	// Checkpoint is immediately pinned at E1 behind openTx's XID.
	if got := getCheckpoint(t, controlDB, headCore.Name()); got != e1Cursor {
		openTx.Rollback(t)
		t.Fatalf("initial checkpoint after WaitReady = %+v, want settled %+v", got, e1Cursor)
	}

	eTail := appendTestEvents(t, controlDB, eventStore, 1, "Order")[0]
	openTx.Commit(t)

	waitForErr(t, defaultWaitTimeout, func() error {
		if cp := getCheckpoint(t, controlDB, headCore.Name()); cp != cursorOfEvent(eTail) {
			return fmt.Errorf("checkpoint = %+v, want %+v", cp, cursorOfEvent(eTail))
		}
		return nil
	})

	mu.Lock()
	gotPositions := append([]int64(nil), applied...)
	mu.Unlock()
	wantPositions := []int64{eOpen.GlobalPosition, eConcurrent.GlobalPosition, eTail.GlobalPosition}
	if !slices.Equal(gotPositions, wantPositions) {
		t.Fatalf("applied positions = %v, want %v in commit horizon order", gotPositions, wantPositions)
	}
}

// Scenarios 8, 9, 10 & 11: Real PostgreSQL failure, cancellation, contention timeout, and invalid config flows.
func TestStartupFailure_RealPostgresModes(t *testing.T) {
	controlDB := openTestDB(t)
	defer controlDB.Close()
	setupSchema(t, controlDB)
	defer cleanupTables(t, controlDB)

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())

	t.Run("closed pool propagates error to both Start and WaitReady", func(t *testing.T) {
		closedPool := openTestDBWithMaxConns(t, 2)
		closedPool.Close()

		reg := consumerpkg.NewRegistry()
		if err := reg.AddReactor(&scriptedReactor{core: &scriptedDetachedProjection{name: "closed-pool"}}); err != nil {
			t.Fatalf("register reactor: %v", err)
		}

		md, waitErr := startMatrixDaemonWithPool(t, closedPool, eventStore, reg, false, defaultConsumerOptions()...)
		if waitErr == nil {
			t.Fatal("WaitReady(closed pool) = nil, want error")
		}
		startErr := md.awaitExit(t)
		if startErr == nil {
			t.Fatal("Start(closed pool) = nil, want error")
		}
		if md.daemon.IsRunning() {
			t.Fatal("IsRunning() = true after failed startup, want false")
		}
	})

	t.Run("missing checkpoints table cleans instance row and unblocks WaitReady with SQL error", func(t *testing.T) {
		const schema = "startup_missing_cp"
		setupIsolatedConsumerSchema(t, controlDB, schema)

		if _, err := controlDB.Exec(context.Background(), fmt.Sprintf(`DROP TABLE %s.consumer_checkpoints CASCADE`, schema)); err != nil {
			t.Fatalf("drop checkpoints table: %v", err)
		}

		reg := consumerpkg.NewRegistry()
		if err := reg.AddReactor(&scriptedReactor{core: &scriptedDetachedProjection{name: "missing-cp"}}); err != nil {
			t.Fatalf("register reactor: %v", err)
		}
		opts := append(defaultConsumerOptions(),
			consumerpkg.WithInstancesTable(schema+".consumer_instances"),
			consumerpkg.WithAssignmentsTable(schema+".consumer_assignments"),
			consumerpkg.WithCheckpointsTable(schema+".consumer_checkpoints"),
		)

		pool := openTestDBWithMaxConns(t, 4)
		defer pool.Close()

		md, waitErr := startMatrixDaemonWithPool(t, pool, eventStore, reg, false, opts...)
		if waitErr == nil {
			t.Fatal("WaitReady(missing checkpoints) = nil, want error")
		}
		if startErr := md.awaitExit(t); startErr == nil {
			t.Fatal("Start(missing checkpoints) = nil, want error")
		}

		var count int
		if err := controlDB.QueryRow(context.Background(), fmt.Sprintf(`SELECT COUNT(*) FROM %s.consumer_instances`, schema)).Scan(&count); err != nil {
			t.Fatalf("count schema instances: %v", err)
		}
		if count != 0 {
			t.Fatalf("orphan instance count = %d after init failure, want 0", count)
		}
	})

	t.Run("invalid start cursor rejects startup cleanly without leaking instance rows", func(t *testing.T) {
		const schema = "startup_bad_cursor"
		setupIsolatedConsumerSchema(t, controlDB, schema)

		reg := consumerpkg.NewRegistry()
		if err := reg.AddReactor(&scriptedReactor{core: &scriptedDetachedProjection{name: "bad-cursor"}}, consumerpkg.WithStartFromCursor(store.Cursor{})); !errors.Is(err, consumerpkg.ErrInvalidStartCursor) {
			t.Fatalf("AddReactor error = %v, want ErrInvalidStartCursor", err)
		}

		opts := append(defaultConsumerOptions(),
			consumerpkg.WithInstancesTable(schema+".consumer_instances"),
			consumerpkg.WithAssignmentsTable(schema+".consumer_assignments"),
			consumerpkg.WithCheckpointsTable(schema+".consumer_checkpoints"),
		)
		pool := openTestDBWithMaxConns(t, 4)
		defer pool.Close()

		md, waitErr := startMatrixDaemonWithPool(t, pool, eventStore, reg, false, opts...)
		if md != nil {
			t.Fatalf("expected nil daemon when consumer.New fails, got %+v", md)
		}
		if !errors.Is(waitErr, consumerpkg.ErrInvalidStartCursor) {
			t.Fatalf("New error = %v, want ErrInvalidStartCursor", waitErr)
		}

		var count int
		if err := controlDB.QueryRow(context.Background(), fmt.Sprintf(`SELECT COUNT(*) FROM %s.consumer_instances`, schema)).Scan(&count); err != nil {
			t.Fatalf("count schema instances: %v", err)
		}
		if count != 0 {
			t.Fatalf("instance count = %d, want 0", count)
		}
	})

	t.Run("parent cancel mid-init returns ErrStoppedBeforeReady while Start exits cleanly", func(t *testing.T) {
		const schema = "startup_cancel_lock"
		setupIsolatedConsumerSchema(t, controlDB, schema)

		ctx := context.Background()
		lockTx, err := controlDB.Begin(ctx)
		if err != nil {
			t.Fatalf("begin lock tx: %v", err)
		}
		defer func() {
			if rbErr := lockTx.Rollback(context.Background()); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				t.Logf("rollback lockTx: %v", rbErr)
			}
		}()

		if _, lockErr := lockTx.Exec(ctx, fmt.Sprintf(`LOCK TABLE %s.consumer_checkpoints IN ACCESS EXCLUSIVE MODE`, schema)); lockErr != nil {
			t.Fatalf("lock checkpoints: %v", lockErr)
		}

		reg := consumerpkg.NewRegistry()
		if regErr := reg.AddReactor(&scriptedReactor{core: &scriptedDetachedProjection{name: "blocked-init"}}, consumerpkg.WithStartFromHead()); regErr != nil {
			t.Fatalf("register reactor: %v", regErr)
		}

		opts := append(defaultConsumerOptions(),
			consumerpkg.WithInstancesTable(schema+".consumer_instances"),
			consumerpkg.WithAssignmentsTable(schema+".consumer_assignments"),
			consumerpkg.WithCheckpointsTable(schema+".consumer_checkpoints"),
		)
		daemonPool := openTestDBWithMaxConns(t, 4)
		defer daemonPool.Close()

		daemon, err := consumerpkg.New(daemonPool, eventStore, reg, opts...)
		if err != nil {
			t.Fatalf("create daemon: %v", err)
		}
		parentCtx, cancelParent := context.WithCancel(context.Background())
		startDone := make(chan error, 1)
		go func() {
			startDone <- daemon.Start(parentCtx)
		}()

		// Confirm RegisterInstance already ran and daemon is now blocked on checkpoint insert.
		waitForErr(t, defaultWaitTimeout, func() error {
			var count int
			if qErr := controlDB.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s.consumer_instances WHERE instance_id = $1`, schema), pgUUID(daemon.ID())).Scan(&count); qErr != nil {
				return qErr
			}
			if count != 1 {
				return fmt.Errorf("instance not registered yet")
			}
			return nil
		})

		cancelParent()

		waitCtx, waitCancel := context.WithTimeout(context.Background(), defaultWaitTimeout)
		defer waitCancel()
		if waitErr := daemon.WaitReady(waitCtx); !errors.Is(waitErr, consumerpkg.ErrStoppedBeforeReady) {
			t.Fatalf("WaitReady(mid-init cancel) = %v, want ErrStoppedBeforeReady", waitErr)
		}
		select {
		case startErr := <-startDone:
			if startErr != nil {
				t.Fatalf("Start(parent cancel during init) = %v, want nil", startErr)
			}
		case <-time.After(defaultWaitTimeout):
			t.Fatal("timed out waiting for canceled Start to exit")
		}

		var count int
		if qErr := controlDB.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s.consumer_instances`, schema)).Scan(&count); qErr != nil {
			t.Fatalf("count post-cancel instances: %v", qErr)
		}
		if count != 0 {
			t.Fatalf("post-cancel instance count = %d, want 0", count)
		}
	})

	t.Run("WaitReady timeout under lock contention preserves daemon until lock releases", func(t *testing.T) {
		const schema = "startup_timeout_recover"
		setupIsolatedConsumerSchema(t, controlDB, schema)

		ctx := context.Background()
		lockTx, err := controlDB.Begin(ctx)
		if err != nil {
			t.Fatalf("begin lock tx: %v", err)
		}
		defer func() {
			if rbErr := lockTx.Rollback(context.Background()); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				t.Logf("rollback lockTx: %v", rbErr)
			}
		}()

		if _, lockErr := lockTx.Exec(ctx, fmt.Sprintf(`LOCK TABLE %s.consumer_checkpoints IN ACCESS EXCLUSIVE MODE`, schema)); lockErr != nil {
			t.Fatalf("lock checkpoints: %v", lockErr)
		}

		core := &scriptedDetachedProjection{name: "recover-init-reactor"}
		reg := consumerpkg.NewRegistry()
		if regErr := reg.AddReactor(&scriptedReactor{core: core}, consumerpkg.WithStartFromHead()); regErr != nil {
			t.Fatalf("register reactor: %v", regErr)
		}

		opts := append(defaultConsumerOptions(),
			consumerpkg.WithInstancesTable(schema+".consumer_instances"),
			consumerpkg.WithAssignmentsTable(schema+".consumer_assignments"),
			consumerpkg.WithCheckpointsTable(schema+".consumer_checkpoints"),
		)
		daemonPool := openTestDBWithMaxConns(t, 6)
		defer daemonPool.Close()

		daemon, err := consumerpkg.New(daemonPool, eventStore, reg, opts...)
		if err != nil {
			t.Fatalf("create daemon: %v", err)
		}
		parentCtx, cancelParent := context.WithCancel(context.Background())
		startDone := make(chan error, 1)
		go func() {
			startDone <- daemon.Start(parentCtx)
		}()
		defer func() {
			daemon.Stop()
			cancelParent()
			select {
			case exitErr := <-startDone:
				if exitErr != nil {
					t.Errorf("recovered daemon exit error: %v", exitErr)
				}
			case <-time.After(consumerShutdownTimeout):
				t.Error("timeout stopping recovered daemon")
			}
		}()

		waitForErr(t, defaultWaitTimeout, func() error {
			var count int
			if qErr := controlDB.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s.consumer_instances WHERE instance_id = $1`, schema), pgUUID(daemon.ID())).Scan(&count); qErr != nil {
				return qErr
			}
			if count != 1 {
				return fmt.Errorf("instance not registered yet")
			}
			return nil
		})

		shortCtx, shortCancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer shortCancel()
		if waitErr := daemon.WaitReady(shortCtx); !errors.Is(waitErr, context.DeadlineExceeded) {
			t.Fatalf("short WaitReady error = %v, want context.DeadlineExceeded", waitErr)
		}

		// Release lock -> startup must finish cleanly and subsequent WaitReady succeeds.
		if rbErr := lockTx.Rollback(ctx); rbErr != nil {
			t.Fatalf("rollback lockTx: %v", rbErr)
		}

		readyCtx, readyCancel := context.WithTimeout(ctx, defaultWaitTimeout)
		defer readyCancel()
		if waitErr := daemon.WaitReady(readyCtx); waitErr != nil {
			t.Fatalf("second WaitReady after unlock failed: %v", waitErr)
		}

		live := appendTestEvents(t, controlDB, eventStore, 2, "Order")
		latest := cursorOf(live)

		waitForErr(t, defaultWaitTimeout, func() error {
			cp, cpErr := consumerpostgres.GetCheckpoint(ctx, controlDB, schema+".consumer_checkpoints", core.Name())
			if cpErr != nil {
				return cpErr
			}
			if cp != latest {
				return fmt.Errorf("recovered checkpoint = %+v, want %+v", cp, latest)
			}
			return nil
		})

		for _, ev := range live {
			if core.timesApplied(ev.GlobalPosition) != 1 {
				t.Fatalf("live event %d applied=%d, want 1", ev.GlobalPosition, core.timesApplied(ev.GlobalPosition))
			}
		}
	})
}
