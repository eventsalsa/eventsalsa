//go:build integration

package consumer

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/store"

	consumerpostgres "eventsalsa.dev/consumer/postgres"
)

func setupLeaderRacePool(t *testing.T, maxConns int32) *pgxpool.Pool {
	t.Helper()

	ctx := context.Background()
	pgContainer, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("eventsalsa_leader_race_test"),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("postgres"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		t.Fatalf("start postgres testcontainer: %v", err)
	}
	t.Cleanup(func() {
		if termErr := pgContainer.Terminate(ctx); termErr != nil {
			t.Errorf("terminate postgres testcontainer: %v", termErr)
		}
	})

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("get connection string: %v", err)
	}

	cfg, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		t.Fatalf("parse pool config: %v", err)
	}
	cfg.MaxConns = maxConns

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)

	return pool
}

func TestEnsureLeaderConn_ConcurrentCallsNoLeakOrPanic(t *testing.T) {
	ctx := context.Background()
	pool := setupLeaderRacePool(t, 10)

	lockKey := int64(7237492748123999)
	d := &Daemon{
		id: uuid.New(),
		db: pool,
		config: Config{
			LeaderStrategy: LeaderStrategyAdvisory,
			LeaderLockKey:  &lockKey,
			Logger:         store.NoOpLogger{},
		},
	}

	const callers = 8
	start := make(chan struct{})
	conns := make([]*pgxpool.Conn, callers)
	errs := make([]error, callers)

	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			conn, err := d.ensureLeaderConn(ctx)
			conns[idx] = conn
			errs[idx] = err
		}(i)
	}

	close(start)
	wg.Wait()

	for i := range callers {
		if errs[i] != nil {
			t.Fatalf("caller %d failed: %v", i, errs[i])
		}
		if conns[i] == nil {
			t.Fatalf("caller %d returned nil conn", i)
		}
		if conns[i] != conns[0] {
			t.Fatalf("caller %d returned distinct conn %p, want %p", i, conns[i], conns[0])
		}
		// pgxpool.Conn is not safe for concurrent queries; ping sequentially after the race.
		if err := conns[i].Ping(ctx); err != nil {
			t.Fatalf("caller %d conn.Ping() error = %v", i, err)
		}
	}

	if got := pool.Stat().AcquiredConns(); got != 1 {
		t.Fatalf("AcquiredConns() = %d, want 1", got)
	}

	if err := d.releaseLeaderConnection(ctx); err != nil {
		t.Fatalf("releaseLeaderConnection: %v", err)
	}

	if got := pool.Stat().AcquiredConns(); got != 0 {
		t.Fatalf("AcquiredConns() after release = %d, want 0", got)
	}

	closed := make(chan struct{})
	go func() {
		pool.Close()
		close(closed)
	}()

	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("pool.Close() hung after releaseLeaderConnection")
	}
}

func TestDaemonRebalance_LeaseFencedAgainstStaleLeader(t *testing.T) {
	ctx := context.Background()
	pool := setupLeaderRacePool(t, 4)

	schema := `
		CREATE TABLE consumer_instances (
			instance_id UUID PRIMARY KEY,
			heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE TABLE consumer_assignments (
			handler_name TEXT PRIMARY KEY,
			instance_id UUID REFERENCES consumer_instances(instance_id) ON DELETE SET NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE TABLE consumer_leader_leases (
			lease_key TEXT PRIMARY KEY,
			leader_id UUID REFERENCES consumer_instances(instance_id) ON DELETE CASCADE,
			expires_at TIMESTAMPTZ NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
	`
	if _, err := pool.Exec(ctx, schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}

	leaderA := uuid.New()
	leaderB := uuid.New()
	if err := consumerpostgres.RegisterInstance(ctx, pool, consumerpostgres.DefaultInstancesTable, leaderA); err != nil {
		t.Fatalf("register leaderA: %v", err)
	}
	if err := consumerpostgres.RegisterInstance(ctx, pool, consumerpostgres.DefaultInstancesTable, leaderB); err != nil {
		t.Fatalf("register leaderB: %v", err)
	}
	if err := consumerpostgres.EnsureHandlersRegistered(ctx, pool, consumerpostgres.DefaultAssignmentsTable, []string{"h1", "h2"}); err != nil {
		t.Fatalf("register handlers: %v", err)
	}

	// Leader B holds the active lease and owns both handlers.
	acquired, err := consumerpostgres.TryAcquireLease(ctx, pool, consumerpostgres.DefaultLeaderLeasesTable, leaderB, 5*time.Second)
	if err != nil || !acquired {
		t.Fatalf("leaderB TryAcquireLease = (%v, %v), want (true, nil)", acquired, err)
	}
	txB, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin txB: %v", err)
	}
	if err := consumerpostgres.SetAssignments(ctx, txB, consumerpostgres.DefaultAssignmentsTable, map[string]uuid.UUID{
		"h1": leaderB,
		"h2": leaderB,
	}); err != nil {
		t.Fatalf("leaderB SetAssignments: %v", err)
	}
	if err := txB.Commit(ctx); err != nil {
		t.Fatalf("commit txB: %v", err)
	}

	daemonA := &Daemon{
		id:                leaderA,
		db:                pool,
		isLeader:          true,
		lastLeaderSuccess: time.Now(),
		config: Config{
			LeaderStrategy:    LeaderStrategyLease,
			LeaderLeasesTable: consumerpostgres.DefaultLeaderLeasesTable,
			InstancesTable:    consumerpostgres.DefaultInstancesTable,
			AssignmentsTable:  consumerpostgres.DefaultAssignmentsTable,
			HeartbeatTimeout:  5 * time.Second,
			RebalanceInterval: time.Second,
			Logger:            store.NoOpLogger{},
		},
	}

	connA, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire connA: %v", err)
	}
	defer connA.Release()

	// Both leaderA and leaderB are live, so NeedsRebalance returns true (ideal split is 1/1),
	// exercising AssertLeaseHeld inside rebalance.
	err = daemonA.rebalance(ctx, connA)
	if !errors.Is(err, consumerpostgres.ErrLeaseNotHeld) {
		t.Fatalf("stale daemonA.rebalance() error = %v, want ErrLeaseNotHeld", err)
	}
	if daemonA.IsLeader() {
		t.Fatal("stale daemonA.IsLeader() = true after ErrLeaseNotHeld, want false")
	}

	assignments, err := consumerpostgres.GetAssignments(ctx, pool, consumerpostgres.DefaultAssignmentsTable)
	if err != nil {
		t.Fatalf("GetAssignments: %v", err)
	}
	for _, a := range assignments {
		if !a.Assigned || a.InstanceID != leaderB {
			t.Fatalf("handler %s assigned to %s (assigned=%v), want leaderB (%s)", a.HandlerName, a.InstanceID, a.Assigned, leaderB)
		}
	}
}
