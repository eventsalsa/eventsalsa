//go:build integration

package consumer

import (
	"context"
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	consumerpostgres "eventsalsa.dev/consumer/postgres"
)

func TestDropLeaderConnection_CanceledPingReleasesAdvisoryLock(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("eventsalsa_consumer_lock_test"),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("postgres"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		if pgContainer != nil {
			_ = pgContainer.Terminate(ctx)
		}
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

	pool1, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("open pool1: %v", err)
	}
	t.Cleanup(pool1.Close)

	pool2, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("open pool2: %v", err)
	}
	t.Cleanup(pool2.Close)

	lockKey := int64(7237492748123847)
	cfg := DefaultConfig()
	cfg.LeaderStrategy = LeaderStrategyAdvisory
	cfg.LeaderLockKey = &lockKey
	d := &Daemon{
		id:     uuid.New(),
		db:     pool1,
		config: cfg,
	}

	conn1, err := d.ensureLeaderConn(ctx)
	if err != nil {
		t.Fatalf("ensureLeaderConn: %v", err)
	}

	acquired, err := consumerpostgres.TryAcquireLeaderLockWithKey(ctx, conn1, lockKey)
	if err != nil {
		t.Fatalf("TryAcquireLeaderLockWithKey (pool1): %v", err)
	}
	if !acquired {
		t.Fatal("pool1 did not acquire advisory lock")
	}
	d.setLeader(true)

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	if err := d.leaderCycle(canceledCtx); err != nil {
		t.Fatalf("leaderCycle(canceledCtx) = %v, want nil", err)
	}
	if d.IsLeader() {
		t.Fatal("IsLeader() = true after canceled ping, want false")
	}

	if err := d.releaseLeaderConnection(ctx); err != nil {
		t.Fatalf("releaseLeaderConnection: %v", err)
	}

	conn2, err := pool2.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire pool2 conn: %v", err)
	}
	defer conn2.Release()

	// Closing the TCP session lets the server backend clean up session locks asynchronously.
	deadline := time.Now().Add(2 * time.Second)
	var lastErr error
	for {
		var rows int
		lastErr = conn2.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM pg_locks
			WHERE locktype = 'advisory'
			  AND ((classid::bigint << 32) | objid::bigint) = $1
		`, lockKey).Scan(&rows)
		if lastErr == nil && rows == 0 {
			break
		}
		if lastErr == nil {
			lastErr = fmt.Errorf("leaked pg_locks rows = %d, want 0", rows)
		}
		if time.Now().After(deadline) {
			t.Fatalf("advisory lock %d remained held after dropLeaderConnection: %v", lockKey, lastErr)
		}
		time.Sleep(10 * time.Millisecond)
	}

	acquiredByPool2, err := consumerpostgres.TryAcquireLeaderLockWithKey(ctx, conn2, lockKey)
	if err != nil {
		t.Fatalf("TryAcquireLeaderLockWithKey (pool2): %v", err)
	}
	if !acquiredByPool2 {
		t.Fatal("pool2 failed to acquire advisory lock after dropLeaderConnection")
	}
	if err := consumerpostgres.ReleaseLeaderLockWithKey(ctx, conn2, lockKey); err != nil {
		t.Fatalf("ReleaseLeaderLockWithKey (pool2): %v", err)
	}
}
