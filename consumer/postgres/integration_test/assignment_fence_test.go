//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	consumerpostgres "eventsalsa.dev/consumer/postgres"
)

func setupFenceTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()

	ctx := context.Background()
	pgContainer, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("eventsalsa_assignment_fence_test"),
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

	pool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)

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

	return pool
}

func TestAssertLeaseHeld_FencesStaleLeaderAndExpiredLease(t *testing.T) {
	ctx := context.Background()
	pool := setupFenceTestDB(t)

	leaderA := uuid.New()
	leaderB := uuid.New()
	handlers := []string{"h1", "h2", "h3"}

	for _, id := range []uuid.UUID{leaderA, leaderB} {
		if err := consumerpostgres.RegisterInstance(ctx, pool, consumerpostgres.DefaultInstancesTable, id); err != nil {
			t.Fatalf("register instance %s: %v", id, err)
		}
	}
	if err := consumerpostgres.EnsureHandlersRegistered(ctx, pool, consumerpostgres.DefaultAssignmentsTable, handlers); err != nil {
		t.Fatalf("ensure handlers registered: %v", err)
	}

	// Leader A acquires lease and opens txA, stalling before calling AssertLeaseHeld.
	acquired, err := consumerpostgres.TryAcquireLease(ctx, pool, consumerpostgres.DefaultLeaderLeasesTable, leaderA, 2*time.Second)
	if err != nil || !acquired {
		t.Fatalf("leaderA TryAcquireLease = (%v, %v), want (true, nil)", acquired, err)
	}
	txA, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin txA: %v", err)
	}
	defer func() {
		if rbErr := txA.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			t.Errorf("rollback txA: %v", rbErr)
		}
	}()

	// Expire Leader A's lease; Leader B takes over and writes assignments.
	if _, err := pool.Exec(ctx, `UPDATE consumer_leader_leases SET expires_at = NOW() - INTERVAL '1 second' WHERE lease_key = 'leader'`); err != nil {
		t.Fatalf("expire leaderA lease: %v", err)
	}
	acquired, err = consumerpostgres.TryAcquireLease(ctx, pool, consumerpostgres.DefaultLeaderLeasesTable, leaderB, 5*time.Second)
	if err != nil || !acquired {
		t.Fatalf("leaderB TryAcquireLease = (%v, %v), want (true, nil)", acquired, err)
	}

	txB, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin txB: %v", err)
	}
	if err := consumerpostgres.AssertLeaseHeld(ctx, txB, consumerpostgres.DefaultLeaderLeasesTable, leaderB); err != nil {
		t.Fatalf("leaderB AssertLeaseHeld: %v", err)
	}
	if err := consumerpostgres.SetAssignments(ctx, txB, consumerpostgres.DefaultAssignmentsTable, map[string]uuid.UUID{
		"h1": leaderB,
		"h2": leaderB,
		"h3": leaderB,
	}); err != nil {
		t.Fatalf("leaderB SetAssignments: %v", err)
	}
	if err := txB.Commit(ctx); err != nil {
		t.Fatalf("commit txB: %v", err)
	}

	// Stalled Leader A resumes and must be rejected before modifying assignments.
	err = consumerpostgres.AssertLeaseHeld(ctx, txA, consumerpostgres.DefaultLeaderLeasesTable, leaderA)
	if !errors.Is(err, consumerpostgres.ErrLeaseNotHeld) {
		t.Fatalf("stale leaderA AssertLeaseHeld error = %v, want ErrLeaseNotHeld", err)
	}
	if rbErr := txA.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
		t.Fatalf("rollback txA: %v", rbErr)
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

	// Leader B begins a transaction while its lease is valid, stalls until wall-clock expiry,
	// and is rejected by clock_timestamp() even before another leader acquires the lease.
	if _, err := pool.Exec(ctx, `UPDATE consumer_leader_leases SET expires_at = NOW() + INTERVAL '150 milliseconds' WHERE lease_key = 'leader'`); err != nil {
		t.Fatalf("shorten leaderB lease: %v", err)
	}
	txExpired, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin txExpired: %v", err)
	}
	defer func() {
		if rbErr := txExpired.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			t.Errorf("rollback txExpired: %v", rbErr)
		}
	}()

	time.Sleep(250 * time.Millisecond)

	err = consumerpostgres.AssertLeaseHeld(ctx, txExpired, consumerpostgres.DefaultLeaderLeasesTable, leaderB)
	if !errors.Is(err, consumerpostgres.ErrLeaseNotHeld) {
		t.Fatalf("expired leaderB AssertLeaseHeld error = %v, want ErrLeaseNotHeld", err)
	}
}

func TestAssertLeaseHeld_SerializesConcurrentTakeover(t *testing.T) {
	ctx := context.Background()
	pool := setupFenceTestDB(t)

	leaderA := uuid.New()
	leaderB := uuid.New()
	for _, id := range []uuid.UUID{leaderA, leaderB} {
		if err := consumerpostgres.RegisterInstance(ctx, pool, consumerpostgres.DefaultInstancesTable, id); err != nil {
			t.Fatalf("register instance %s: %v", id, err)
		}
	}
	if err := consumerpostgres.EnsureHandlersRegistered(ctx, pool, consumerpostgres.DefaultAssignmentsTable, []string{"h1", "h2"}); err != nil {
		t.Fatalf("ensure handlers registered: %v", err)
	}

	acquired, err := consumerpostgres.TryAcquireLease(ctx, pool, consumerpostgres.DefaultLeaderLeasesTable, leaderA, 200*time.Millisecond)
	if err != nil || !acquired {
		t.Fatalf("leaderA TryAcquireLease = (%v, %v), want (true, nil)", acquired, err)
	}

	txA, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin txA: %v", err)
	}
	if err := consumerpostgres.AssertLeaseHeld(ctx, txA, consumerpostgres.DefaultLeaderLeasesTable, leaderA); err != nil {
		t.Fatalf("leaderA AssertLeaseHeld: %v", err)
	}

	// Wait past Leader A's lease TTL while txA still holds the FOR UPDATE lock on the lease row.
	time.Sleep(300 * time.Millisecond)

	type acquireResult struct {
		acquired bool
		err      error
	}
	bDone := make(chan acquireResult, 1)
	go func() {
		ok, acqErr := consumerpostgres.TryAcquireLease(ctx, pool, consumerpostgres.DefaultLeaderLeasesTable, leaderB, 5*time.Second)
		bDone <- acquireResult{acquired: ok, err: acqErr}
	}()

	select {
	case res := <-bDone:
		t.Fatalf("leaderB TryAcquireLease returned before txA committed: %+v", res)
	case <-time.After(150 * time.Millisecond):
	}

	if err := consumerpostgres.SetAssignments(ctx, txA, consumerpostgres.DefaultAssignmentsTable, map[string]uuid.UUID{
		"h1": leaderA,
		"h2": leaderA,
	}); err != nil {
		t.Fatalf("leaderA SetAssignments: %v", err)
	}
	if err := txA.Commit(ctx); err != nil {
		t.Fatalf("commit txA: %v", err)
	}

	var resB acquireResult
	select {
	case resB = <-bDone:
	case <-time.After(3 * time.Second):
		t.Fatal("leaderB TryAcquireLease did not unblock after txA committed")
	}
	if resB.err != nil || !resB.acquired {
		t.Fatalf("leaderB TryAcquireLease = (%v, %v), want (true, nil)", resB.acquired, resB.err)
	}

	txB, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin txB: %v", err)
	}
	if err := consumerpostgres.AssertLeaseHeld(ctx, txB, consumerpostgres.DefaultLeaderLeasesTable, leaderB); err != nil {
		t.Fatalf("leaderB AssertLeaseHeld: %v", err)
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

func TestSetAssignments_MissingHandler_Integration(t *testing.T) {
	ctx := context.Background()
	pool := setupFenceTestDB(t)

	instanceID := uuid.New()
	if err := consumerpostgres.RegisterInstance(ctx, pool, consumerpostgres.DefaultInstancesTable, instanceID); err != nil {
		t.Fatalf("register instance: %v", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	err = consumerpostgres.SetAssignments(ctx, tx, consumerpostgres.DefaultAssignmentsTable, map[string]uuid.UUID{
		"nonexistent_handler": instanceID,
	})
	if !errors.Is(err, consumerpostgres.ErrHandlerAssignmentNotFound) {
		t.Fatalf("SetAssignments(missing) error = %v, want ErrHandlerAssignmentNotFound", err)
	}
}

func TestReleaseLease_NotHeld_Integration(t *testing.T) {
	ctx := context.Background()
	pool := setupFenceTestDB(t)

	holderID := uuid.New()
	otherID := uuid.New()
	for _, id := range []uuid.UUID{holderID, otherID} {
		if err := consumerpostgres.RegisterInstance(ctx, pool, consumerpostgres.DefaultInstancesTable, id); err != nil {
			t.Fatalf("register instance %s: %v", id, err)
		}
	}

	// No lease row exists yet.
	if err := consumerpostgres.ReleaseLease(ctx, pool, consumerpostgres.DefaultLeaderLeasesTable, otherID); !errors.Is(err, consumerpostgres.ErrLeaseNotHeld) {
		t.Fatalf("ReleaseLease(no row) error = %v, want ErrLeaseNotHeld", err)
	}

	acquired, err := consumerpostgres.TryAcquireLease(ctx, pool, consumerpostgres.DefaultLeaderLeasesTable, holderID, time.Minute)
	if err != nil || !acquired {
		t.Fatalf("TryAcquireLease = (%v, %v), want (true, nil)", acquired, err)
	}

	// Held by a different instance.
	if err := consumerpostgres.ReleaseLease(ctx, pool, consumerpostgres.DefaultLeaderLeasesTable, otherID); !errors.Is(err, consumerpostgres.ErrLeaseNotHeld) {
		t.Fatalf("ReleaseLease(other instance) error = %v, want ErrLeaseNotHeld", err)
	}

	// Holder releases cleanly.
	if err := consumerpostgres.ReleaseLease(ctx, pool, consumerpostgres.DefaultLeaderLeasesTable, holderID); err != nil {
		t.Fatalf("ReleaseLease(holder) error = %v, want nil", err)
	}

	// Second release by the former holder returns ErrLeaseNotHeld.
	if err := consumerpostgres.ReleaseLease(ctx, pool, consumerpostgres.DefaultLeaderLeasesTable, holderID); !errors.Is(err, consumerpostgres.ErrLeaseNotHeld) {
		t.Fatalf("ReleaseLease(already released) error = %v, want ErrLeaseNotHeld", err)
	}
}
