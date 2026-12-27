// Command basic demonstrates core eventsalsa.dev/dlq operations against
// PostgreSQL: Record, List, Stats, Redrive, Resolve, and ScrubBySubject.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/dlq"
	"eventsalsa.dev/dlq/postgres"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("DATABASE_URL environment variable is required")
	}

	q, err := postgres.New()
	if err != nil {
		return fmt.Errorf("new dlq: %w", err)
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	return runWorkflow(ctx, pool, q)
}

// errClassSchemaMismatch shows how callers can define domain-specific
// dlq.ErrorClass values alongside the standard constants.
const errClassSchemaMismatch dlq.ErrorClass = "schema_mismatch"

func runWorkflow(ctx context.Context, pool *pgxpool.Pool, q *postgres.DLQ) error {
	// Record an entry with an idempotency key and subject ID.
	recorded, err := q.Record(ctx, pool, dlq.NewEntry{
		Queue:          "orders",
		Source:         "order-projector",
		OriginalID:     "evt-1001",
		IdempotencyKey: "order-projector:evt-1001",
		SubjectID:      "customer-42",
		ErrorClass:     dlq.ErrorClassRetriesExhausted,
		ErrorMessage:   "downstream API timed out",
		Attempts:       3,
		Payload:        []byte(`{"order_id":"ord-1001"}`),
		Metadata:       json.RawMessage(`{"region":"eu-west-1"}`),
	})
	if err != nil {
		return fmt.Errorf("record entry: %w", err)
	}
	fmt.Printf("Recorded entry %s in queue %q\n", recorded.ID, recorded.Queue)

	// Record a second entry for manual resolution.
	manual, err := q.Record(ctx, pool, dlq.NewEntry{
		Queue:        "orders",
		Source:       "order-projector",
		OriginalID:   "evt-1002",
		SubjectID:    "customer-42",
		ErrorClass:   errClassSchemaMismatch,
		ErrorMessage: "unrecognized field",
		Attempts:     1,
		Payload:      []byte(`{"order_id":"ord-1002"}`),
	})
	if err != nil {
		return fmt.Errorf("record manual entry: %w", err)
	}

	// List active entries.
	entries, err := q.List(ctx, pool, dlq.ListFilter{
		Queue:  "orders",
		Status: dlq.StatusPending,
		Limit:  20,
	})
	if err != nil {
		return fmt.Errorf("list entries: %w", err)
	}
	fmt.Printf("Pending entries in orders queue: %d\n", len(entries))

	// Inspect aggregate queue stats.
	stats, err := q.Stats(ctx, pool)
	if err != nil {
		return fmt.Errorf("stats: %w", err)
	}
	fmt.Printf("Total pending=%d redriving=%d\n", stats.TotalPending, stats.TotalRedriving)

	// Redrive using a two-phase lease (no DB transaction held during callback).
	redriver := dlq.RedriverFunc(func(_ context.Context, entry dlq.Entry) error {
		fmt.Printf("Replaying entry %s (%s)\n", entry.ID, entry.OriginalID)
		return nil
	})
	redriven, err := q.Redrive(
		ctx,
		pool,
		recorded.ID,
		redriver,
		dlq.WithActor("ops-cli"),
		dlq.WithNote("downstream API recovered"),
	)
	if err != nil {
		return fmt.Errorf("redrive entry: %w", err)
	}
	fmt.Printf("Archived %s with outcome %s\n", redriven.ID, redriven.Outcome)

	// Manually resolve the second entry.
	resolved, err := q.Resolve(ctx, pool, manual.ID, dlq.ResolveOptions{
		Actor: "oncall-engineer",
		Note:  "fixed upstream producer",
	})
	if err != nil {
		return fmt.Errorf("resolve entry: %w", err)
	}
	fmt.Printf("Resolved %s with outcome %s\n", resolved.ID, resolved.Outcome)

	// Scrub payloads for GDPR subject deletion across both active and archive tables.
	scrubbed, err := q.ScrubBySubject(ctx, pool, "customer-42")
	if err != nil {
		return fmt.Errorf("scrub subject: %w", err)
	}
	fmt.Printf("Scrubbed entries=%d archive=%d\n", scrubbed.EntriesScrubbed, scrubbed.ArchiveScrubbed)
	return nil
}
