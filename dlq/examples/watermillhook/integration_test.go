//go:build integration

package main

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/dlq"
	dlqmigrations "eventsalsa.dev/dlq/migrations"
	dlqpostgres "eventsalsa.dev/dlq/postgres"
)

func TestWatermillHook_EndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	pgContainer, err := tcpostgres.Run(ctx,
		"postgres:16-alpine",
		tcpostgres.WithDatabase("eventsalsa_dlq_watermillhook"),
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

	cfg := dlqmigrations.DefaultConfig()
	ddl, err := dlqmigrations.SQL(&cfg)
	if err != nil {
		t.Fatalf("migrations.SQL: %v", err)
	}
	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("apply dlq schema: %v", err)
	}

	q, err := dlqpostgres.New()
	if err != nil {
		t.Fatalf("dlqpostgres.New: %v", err)
	}

	processed, err := runWorkflow(ctx, pool, q)
	if err != nil {
		t.Fatalf("runWorkflow: %v", err)
	}

	active, err := q.List(ctx, pool, dlq.ListFilter{Queue: dlqQueueName})
	if err != nil {
		t.Fatalf("List active: %v", err)
	}
	if len(active) != 0 {
		t.Fatalf("active entries = %d, want 0", len(active))
	}

	archive, err := q.ListArchive(ctx, pool, dlq.ArchiveFilter{Queue: dlqQueueName})
	if err != nil {
		t.Fatalf("ListArchive: %v", err)
	}
	if len(archive) != 2 {
		t.Fatalf("archive entries = %d, want 2", len(archive))
	}

	var sawRedriven, sawDiscarded bool
	for i := range archive {
		a := archive[i]
		switch a.Outcome {
		case dlq.OutcomeRedriven:
			sawRedriven = true
			if a.ErrorClass != dlq.ErrorClassRetriesExhausted || a.Attempts != 3 || a.RedriveAttempts != 1 || a.SubjectID != "customer-flaky" || a.Actor != "ops-cli" {
				t.Errorf("unexpected redriven archive entry: %+v", a)
			}
		case dlq.OutcomeDiscarded:
			sawDiscarded = true
			if a.ErrorClass != dlq.ErrorClassPermanent || a.Attempts != 1 || a.SubjectID != "customer-bad" || a.Actor != "oncall" {
				t.Errorf("unexpected discarded archive entry: %+v", a)
			}
		}
	}
	if !sawRedriven || !sawDiscarded {
		t.Fatalf("expected both redriven and discarded archive entries, got sawRedriven=%v sawDiscarded=%v", sawRedriven, sawDiscarded)
	}

	for _, id := range []string{"order-1", "order-2", "order-flaky"} {
		if _, ok := processed[id]; !ok {
			t.Errorf("missing processed order %q in %+v", id, processed)
		}
	}
	flaky := processed["order-flaky"]
	if flaky.CorrelationID != "corr-flaky" || flaky.RedrivenFrom == "" {
		t.Errorf("redriven order-flaky headers mismatch: %+v", flaky)
	}
}
