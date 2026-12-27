//go:build integration

package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/dlq"
	"eventsalsa.dev/dlq/migrations"
	"eventsalsa.dev/dlq/postgres"
)

type smokeObserver struct {
	enqueued      int
	redriven      int
	redriveFailed int
	resolved      int
	discarded     int
	scrubbed      int
	purged        int
}

func (o *smokeObserver) OnEnqueued(context.Context, dlq.EntryStats)               { o.enqueued++ }
func (o *smokeObserver) OnRedriven(context.Context, dlq.ArchiveStats)             { o.redriven++ }
func (o *smokeObserver) OnRedriveFailed(context.Context, dlq.RedriveFailureStats) { o.redriveFailed++ }
func (o *smokeObserver) OnResolved(context.Context, dlq.ArchiveStats)             { o.resolved++ }
func (o *smokeObserver) OnDiscarded(context.Context, dlq.ArchiveStats)            { o.discarded++ }
func (o *smokeObserver) OnScrubbed(context.Context, dlq.ScrubStats)               { o.scrubbed++ }
func (o *smokeObserver) OnPurged(context.Context, dlq.PurgeStats)                 { o.purged++ }

// EXM-02
func TestExamples_EndToEndSmoke(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	pgContainer, err := tcpostgres.Run(ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("eventsalsa_dlq_example"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() {
		termCtx, termCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer termCancel()
		if termErr := pgContainer.Terminate(termCtx); termErr != nil {
			t.Logf("terminate postgres container: %v", termErr)
		}
	})

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("connection string: %v", err)
	}

	pool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)

	cfg := migrations.DefaultConfig()
	ddl, err := migrations.SQL(&cfg)
	if err != nil {
		t.Fatalf("migrations.SQL: %v", err)
	}
	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("apply migration: %v", err)
	}

	// Run the example's own runWorkflow against real Postgres.
	defaultStore, err := postgres.NewStore(postgres.NewConfig())
	if err != nil {
		t.Fatalf("NewStore default: %v", err)
	}
	if err := runWorkflow(ctx, pool, defaultStore); err != nil {
		t.Fatalf("example runWorkflow failed: %v", err)
	}

	// Reset and verify full end-to-end lifecycle with observer telemetry + RedriveTx + Discard + PurgeArchive.
	if _, err := pool.Exec(ctx, "TRUNCATE dlq_entries, dlq_archive; CREATE TABLE side_effects (id UUID PRIMARY KEY, payload BYTEA);"); err != nil {
		t.Fatalf("reset tables: %v", err)
	}

	obs := &smokeObserver{}
	store, err := postgres.NewStore(postgres.NewConfig(postgres.WithObserver(obs)))
	if err != nil {
		t.Fatalf("NewStore smoke: %v", err)
	}

	e1, err := store.Record(ctx, pool, dlq.NewEntry{Queue: "orders", SubjectID: "cust-1", Payload: []byte("p1")})
	if err != nil {
		t.Fatalf("Record e1: %v", err)
	}
	e2, err := store.Record(ctx, pool, dlq.NewEntry{Queue: "orders", SubjectID: "cust-1", Payload: []byte("p2")})
	if err != nil {
		t.Fatalf("Record e2: %v", err)
	}
	e3, err := store.Record(ctx, pool, dlq.NewEntry{Queue: "orders", SubjectID: "cust-1", Payload: []byte("p3")})
	if err != nil {
		t.Fatalf("Record e3: %v", err)
	}
	e4, err := store.Record(ctx, pool, dlq.NewEntry{Queue: "orders", SubjectID: "cust-1", Payload: []byte("p4")})
	if err != nil {
		t.Fatalf("Record e4: %v", err)
	}

	if listed, err := store.List(ctx, pool, dlq.ListFilter{Queue: "orders"}); err != nil || len(listed) != 4 {
		t.Fatalf("List: len=%d err=%v", len(listed), err)
	}
	if stats, err := store.Stats(ctx, pool); err != nil || stats.TotalPending != 4 {
		t.Fatalf("Stats: %+v err=%v", stats, err)
	}

	failErr := errors.New("temporary failure")
	if _, err := store.Redrive(ctx, pool, e1.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return failErr })); !errors.Is(err, failErr) {
		t.Fatalf("expected failed redrive: %v", err)
	}
	if _, err := store.Redrive(ctx, pool, e1.ID, dlq.RedriverFunc(func(context.Context, dlq.Entry) error { return nil }), dlq.WithActor("ops")); err != nil {
		t.Fatalf("Redrive e1: %v", err)
	}
	if _, err := store.RedriveTx(ctx, pool, e2.ID, func(txCtx context.Context, tx pgx.Tx, entry dlq.Entry) error {
		_, execErr := tx.Exec(txCtx, "INSERT INTO side_effects (id, payload) VALUES ($1, $2)", entry.ID.String(), entry.Payload)
		return execErr
	}); err != nil {
		t.Fatalf("RedriveTx e2: %v", err)
	}
	if _, err := store.Resolve(ctx, pool, e3.ID, dlq.ResolveOptions{Actor: "oncall"}); err != nil {
		t.Fatalf("Resolve e3: %v", err)
	}
	if _, err := store.Discard(ctx, pool, e4.ID, dlq.DiscardOptions{Actor: "oncall"}); err != nil {
		t.Fatalf("Discard e4: %v", err)
	}

	scrubbed, err := store.ScrubBySubject(ctx, pool, "cust-1")
	if err != nil || scrubbed.ArchiveScrubbed != 4 {
		t.Fatalf("ScrubBySubject: %+v err=%v", scrubbed, err)
	}
	purged, err := store.PurgeArchive(ctx, pool, time.Now().UTC().Add(time.Hour), 10)
	if err != nil || purged != 4 {
		t.Fatalf("PurgeArchive: purged=%d err=%v", purged, err)
	}

	var sideCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM side_effects").Scan(&sideCount); err != nil || sideCount != 1 {
		t.Fatalf("side_effects count=%d err=%v, want 1", sideCount, err)
	}

	if obs.enqueued != 4 || obs.redriveFailed != 1 || obs.redriven != 2 || obs.resolved != 1 || obs.discarded != 1 || obs.scrubbed != 1 || obs.purged != 1 {
		t.Errorf("unexpected observer counts: %+v", obs)
	}
}
