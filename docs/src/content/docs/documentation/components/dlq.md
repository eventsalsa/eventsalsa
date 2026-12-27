---
title: DLQ
description: Standalone PostgreSQL-backed dead-letter queue with two-phase redrive leases, atomic RedriveTx, partitioned archive retention, GDPR payload scrubbing, and zero-payload-leak telemetry in eventsalsa.dev/dlq.
---

`eventsalsa.dev/dlq` provides a standalone, PostgreSQL-backed dead-letter queue for Go applications.

The root `eventsalsa.dev/dlq` package uses only the Go standard library, and `eventsalsa.dev/dlq/postgres` talks solely to PostgreSQL via `pgx/v5`. You adopt it alongside `eventsalsa.dev/consumer`, Watermill, or any custom worker through small adapter hooks.

## Package layout

| Package | Responsibility |
| --- | --- |
| `eventsalsa.dev/dlq` | Pure-stdlib domain types (`NewEntry`, `Entry`, `ArchiveEntry`, `Status`, `Outcome`, extensible `ErrorClass`), filters, `Stats`, `ScrubResult`, `Redriver` / `RedriverFunc`, lifecycle options, 14 sentinel errors, and passive zero-payload-leak `Observer` contracts |
| `eventsalsa.dev/dlq/postgres` | `pgx/v5` `*postgres.DLQ` implementation (`postgres.New(opts...)`), PgBouncer `QueryExecModeExec` safety, two-phase `Redrive`, single-transaction `RedriveTx`, atomic `Resolve`/`Discard`, `ScrubBySubject`, and bounded `PurgeArchive` |
| `eventsalsa.dev/dlq/migrations` | SQL DDL generator (`SQL`, `GeneratePostgres`, `DefaultConfig`) for the hot `dlq_entries` table and optional range-partitioned `dlq_archive` table (`none`, `native`, `partman`) |
| `eventsalsa.dev/dlq/cmd/migrate-gen` | CLI wrapper generating PostgreSQL migration files from flags |
| `eventsalsa.dev/dlq/examples` | Standalone runnable submodule with [`basic`](https://github.com/eventsalsa/eventsalsa/tree/main/dlq/examples/basic), [`consumerhook`](https://github.com/eventsalsa/eventsalsa/tree/main/dlq/examples/consumerhook), and [`watermillhook`](https://github.com/eventsalsa/eventsalsa/tree/main/dlq/examples/watermillhook) |

## Installation

Add `eventsalsa.dev/dlq` and `pgx/v5` (`Go 1.27.4+`):

```bash
go get eventsalsa.dev/dlq
go get github.com/jackc/pgx/v5
```

## Database migrations

`dlq/migrations` owns two decoupled tables with no foreign key blocking archival or partitioning:

- **`dlq_entries`** (hot active queue): stores `pending` and leased `redriving` entries, with a partial unique index on `(queue, idempotency_key) WHERE idempotency_key IS NOT NULL` so idempotency keys deduplicate strictly among active rows and can be reused after archival.
- **`dlq_archive`** (terminal log): stores `redriven`, `resolved`, and `discarded` outcomes, optionally range-partitioned by `archived_at` for cheap retention drops. Both tables carry nullable `payload BYTEA`, `payload_scrubbed_at`, and a partial subject-scrub index (`WHERE subject_id IS NOT NULL AND payload IS NOT NULL`).

Generate migrations with `eventsalsa.dev/dlq/cmd/migrate-gen`:

```bash
# Unpartitioned active + archive tables in the active schema
go run eventsalsa.dev/dlq/cmd/migrate-gen \
  -output migrations \
  -filename 003_init_dlq.sql

# Schema-qualified tables with native monthly archive partitions
go run eventsalsa.dev/dlq/cmd/migrate-gen \
  -output migrations \
  -filename 003_ordering_dlq.sql \
  -entries-table ordering.dlq_entries \
  -archive-table ordering.dlq_archive \
  -partition-strategy native \
  -partition-interval "1 month" \
  -initial-partitions 4

# Dynamic pg_partman-managed archive partitions with retention
go run eventsalsa.dev/dlq/cmd/migrate-gen \
  -output migrations \
  -filename 003_ordering_dlq.sql \
  -entries-table ordering.dlq_entries \
  -archive-table ordering.dlq_archive \
  -partition-strategy partman \
  -partition-interval "1 month" \
  -initial-partitions 4 \
  -partman-schema partman \
  -partman-maintenance bgw \
  -retention "90 days"
```

Supported CLI flags:

| Flag | Values / Default | Purpose |
| --- | --- | --- |
| `-output` | `"migrations"` | Output directory (created only after validation succeeds) |
| `-filename` | timestamped `*_init_dlq.sql` | Output SQL filename (rejects path traversal, null bytes, and leading/trailing whitespace) |
| `-entries-table` | `"dlq_entries"` | Active table identifier (`[schema.]table`, max 63 bytes per part) |
| `-archive-table` | `"dlq_archive"` | Archive table identifier (must differ from `-entries-table`) |
| `-partition-strategy` | `none` \| `native` \| `partman` | Archive table partitioning strategy (default `none`) |
| `-partition-interval` | `"1 day"` \| `"1 week"` \| `"1 month"` | Range partition width (default `"1 month"`) |
| `-initial-partitions` | `1..1000` (default `4`) | Initial partitions to create or premake |
| `-partman-schema` | `"partman"` | Schema hosting `pg_partman` |
| `-partman-maintenance` | `none` \| `bgw` \| `pg_cron` | `pg_partman` maintenance automation mode |
| `-retention` | e.g. `"90 days"`, `"6 months"` | Optional `pg_partman` retention interval |

For Go-driven workflows, call `migrations.DefaultConfig()`, `migrations.SQL(&cfg)`, or `migrations.GeneratePostgres(&cfg)`.

## Quick start

Construct an immutable `*postgres.DLQ` via variadic `postgres.New(opts...)` and pass any `pgx/v5` handle (`*pgxpool.Pool`, `*pgx.Conn`, or `pgx.Tx`):

```go
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/dlq"
	dlqpostgres "eventsalsa.dev/dlq/postgres"
)

func run(ctx context.Context, pool *pgxpool.Pool) error {
	q, err := dlqpostgres.New(
		dlqpostgres.WithLeaseDuration(2*time.Minute),
		dlqpostgres.WithFinalizeTimeout(5*time.Second),
	)
	if err != nil {
		return err
	}

	// Record an entry with an active-only idempotency key and GDPR subject ID.
	entry, err := q.Record(ctx, pool, dlq.NewEntry{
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
		return err
	}

	// Inspect active entries and per-queue stats.
	pending, err := q.List(ctx, pool, dlq.ListFilter{
		Queue:  "orders",
		Status: dlq.StatusPending,
		Limit:  20,
	})
	if err != nil {
		return err
	}
	stats, err := q.Stats(ctx, pool)
	if err != nil {
		return err
	}
	fmt.Printf("pending=%d total=%d\n", len(pending), stats.TotalPending)

	// Two-phase Redrive: claims a lease, closes TX 1, runs Redriver with NO open
	// DB transaction/lock, then atomically archives (or records failure) in TX 2.
	archived, err := q.Redrive(
		ctx,
		pool,
		entry.ID,
		dlq.RedriverFunc(func(ctx context.Context, e dlq.Entry) error {
			return replayExternally(ctx, e.Payload)
		}),
		dlq.WithActor("ops-cli"),
		dlq.WithNote("downstream API recovered"),
	)
	if err != nil {
		return err
	}
	fmt.Printf("archived %s (%s)\n", archived.ID, archived.Outcome)

	// Or, for a separate pending entry whose replay performs local SQL work
	// atomically with archival, use RedriveTx:
	txEntry, err := q.Record(ctx, pool, dlq.NewEntry{
		Queue:   "orders",
		Payload: []byte(`{"order_id":"ord-1002"}`),
	})
	if err != nil {
		return err
	}
	_, err = q.RedriveTx(ctx, pool, txEntry.ID, func(ctx context.Context, tx pgx.Tx, e dlq.Entry) error {
		_, execErr := tx.Exec(ctx, "INSERT INTO replayed_ids (id) VALUES ($1)", e.OriginalID)
		return execErr
	})
	return err
}
```

## Core operations

| Method | Behavior |
| --- | --- |
| `Record(ctx, db, entry)` | Inserts an active entry (binary `BYTEA` payload, nullable `nil` for metadata-only mode, `JSONB` metadata encoded as text `string` + `pgtype.UUID` for PgBouncer `pgx.QueryExecModeExec`). Deduplicates active `(queue, idempotency_key)` rows. |
| `RecordBatch(ctx, db, entries)` | Validates all entries upfront (returning `dlq.ErrEmptyBatch` on empty slice) and inserts atomically inside a caller `pgx.Tx` or a managed transaction when `db` implements `TxBeginner`. |
| `Get(ctx, db, id)` / `GetArchive(ctx, db, id)` | Fetches a single active or archived record (`dlq.ErrNotFound` when absent). |
| `List(ctx, db, filter)` / `ListArchive(ctx, db, filter)` | Deterministic paginated queries (`DefaultListLimit = 50`, `MaxListLimit = 500`) with exact-match filters and ID tie-breakers. |
| `Stats(ctx, db)` | Returns `TotalPending`, `TotalRedriving`, and per-queue breakdown (`OldestPendingAt` considers `pending` rows only). |
| `Redrive(ctx, db, id, redriver, opts...)` | Two-phase lease claim: never holds a database transaction or lock across `redriver.Redrive(...)`. Fences finalization on `(id, status='redriving', redrive_attempts)` with detached finalize timeout and UTF-8-safe error sanitization (strips `\x00`, caps at 16 KiB). |
| `RedriveTx(ctx, db, id, txRedriver, opts...)` | Single-transaction atomic claim, `txRedriver` SQL execution, and archive move. Rolls back user SQL on error and records incremented `redrive_attempts` + sanitized error inside a fenced detached transaction (`db.BeginTx`). |
| `Resolve(ctx, db, id, opts)` / `Discard(ctx, db, id, opts)` | Atomically moves an unleased or lease-expired entry to `dlq_archive` with `OutcomeResolved` or `OutcomeDiscarded` (rejects actively leased entries with `dlq.ErrAlreadyClaimed`). |
| `ScrubBySubject(ctx, db, subjectID)` | Sets `payload = NULL` and `payload_scrubbed_at = now` across **both** `dlq_entries` and `dlq_archive` (including native/partman partitions). Prevents GDPR payload resurrection during concurrent in-flight `Redrive`. |
| `PurgeArchive(ctx, db, olderThan, batchLimit)` | Deletes at most `batchLimit` rows strictly older than `olderThan` from `dlq_archive` only; never touches active `dlq_entries`. |

## Observability (`dlq.Observer`)

`dlq.Observer` provides passive lifecycle telemetry across 7 callbacks (`OnEnqueued`, `OnRedriven`, `OnRedriveFailed`, `OnResolved`, `OnDiscarded`, `OnScrubbed`, `OnPurged`). Event structs expose metadata, counts, outcomes, and `HasPayload`/`PayloadSize`—**never raw `Payload` bytes**.

- Pass `dlq.NoopObserver{}` (the default) to disable telemetry.
- Compose multiple observers with `dlq.MultiObserver(obs...)` (recursively flattens nested multi-observers, copies the slice defensively, and rejects empty slices, `nil`, and typed-`nil` values).
- Callbacks fire **post-commit** only. When a method runs inside a caller-supplied `pgx.Tx` (`Record`, `RecordBatch`, `ScrubBySubject`, `PurgeArchive`), callbacks are suppressed so rolled-back transactions never leak telemetry.

## Configuration options & sentinel errors

`postgres.New(opts...)` accepts functional options (failing loudly with `dlq.ErrInvalidOption` on `nil` option elements):

| Option | Default | Notes |
| --- | --- | --- |
| `WithEntriesTable(name)` | `"dlq_entries"` | `[schema.]table`, max 63 bytes per identifier |
| `WithArchiveTable(name)` | `"dlq_archive"` | Must differ from entries table |
| `WithLeaseDuration(d)` | `5 * time.Minute` | Must be `> 0` |
| `WithFinalizeTimeout(d)` | `5 * time.Second` | Detached finish/failure/rollback timeout (`> 0`) |
| `WithObserver(obs)` | `dlq.NoopObserver{}` | Rejects `nil` and typed-`nil` |
| `WithClock(fn)` | `time.Now().UTC()` | Rejects `nil` |
| `WithIDGen(fn)` | `uuid.New` | Rejects `nil` |

Per-operation options in `eventsalsa.dev/dlq`: `WithActor`, `WithNote`, `WithScrubPayload`, and `WithLeaseDuration` (for `Redrive`/`RedriveTx`), plus `ResolveOptions` and `DiscardOptions` (`Actor`, `Note`, `ScrubPayload`).

`dlq.ErrorClass` ships four standard lowercase `snake_case` constants (`ErrorClassRetriesExhausted`, `ErrorClassPermanent`, `ErrorClassDecode`, and `ErrorClassPanic`). It remains unvalidated at both the Go and SQL layers so you can define domain-specific `dlq.ErrorClass` values freely.

All 14 distinct sentinel errors live in `eventsalsa.dev/dlq`: `ErrNotFound`, `ErrAlreadyClaimed`, `ErrInvalidEntry`, `ErrInvalidFilter`, `ErrInvalidOutcome`, `ErrInvalidOption`, `ErrNilObserver`, `ErrEmptyObservers`, `ErrNilRedriver`, `ErrNilDB`, `ErrNilTx`, `ErrNilContext`, `ErrInvalidTableName`, and `ErrEmptyBatch`.

## Integration recipes

Because `eventsalsa.dev/dlq` carries zero dependencies on `consumer` or Watermill, keep adapter hooks inside your service wiring or `infra/` package. Full runnable, integration-tested versions live in [`dlq/examples/`](https://github.com/eventsalsa/eventsalsa/tree/main/dlq/examples).

### Wiring with `eventsalsa.dev/consumer`

Adapt `consumer.PoisonHandler` to `q.RecordBatch`. Returning any error stops the handler instead of advancing the checkpoint and dropping events; deterministic `IdempotencyKey` (`<handlerName>:<globalPosition>`) guards against crashes before checkpoint advance:

```go
func newConsumerPoisonHandler(pool *pgxpool.Pool, q *dlqpostgres.DLQ, maxRetries int) consumer.PoisonHandler {
	return func(ctx context.Context, handlerName string, events []store.PersistedEvent, cause error) error {
		errorClass := dlq.ErrorClassRetriesExhausted
		attempts := 1 + maxRetries
		if failure.IsPermanent(cause) {
			errorClass = dlq.ErrorClassPermanent
			attempts = 1
		}

		errMsg := ""
		if cause != nil {
			errMsg = cause.Error()
		}

		entries := make([]dlq.NewEntry, len(events))
		for i := range events {
			ev := events[i]
			meta, err := json.Marshal(map[string]any{
				"stream_type":     ev.StreamType,
				"stream_id":       ev.StreamID,
				"stream_version":  ev.StreamVersion,
				"event_type":      ev.EventType,
				"event_version":   ev.EventVersion,
				"global_position": ev.GlobalPosition,
			})
			if err != nil {
				return err
			}
			entries[i] = dlq.NewEntry{
				Queue:          handlerName,
				Source:         ev.StreamType + "/" + ev.EventType,
				OriginalID:     ev.EventID.String(),
				IdempotencyKey: fmt.Sprintf("%s:%d", handlerName, ev.GlobalPosition),
				SubjectID:      ev.StreamID,
				ErrorClass:     errorClass,
				ErrorMessage:   errMsg,
				Attempts:       attempts,
				Payload:        ev.Payload,
				Metadata:       meta,
			}
		}
		_, err := q.RecordBatch(ctx, pool, entries)
		return err
	}
}
```

See the complete runnable flow (with partial-batch poison isolation, `Redrive`, and `Discard`) in [`dlq/examples/consumerhook`](https://github.com/eventsalsa/eventsalsa/tree/main/dlq/examples/consumerhook).

### Wiring with Watermill

Mount the DLQ middleware **outermost** on each subscriber handler (`dlqMW`, `retryMW.Middleware`, `middleware.Recoverer`)—never globally on a shared router with an outbox forwarder. Propagate `context.Canceled` and `context.DeadlineExceeded` so Watermill Nacks instead of poisoning messages on shutdown, and fail closed if `q.Record` errors:

```go
func newWatermillDLQMiddleware(
	pool *pgxpool.Pool,
	q *dlqpostgres.DLQ,
	queueName, fallbackTopic string,
	maxRetries int,
	isPermanent func(error) bool,
) message.HandlerMiddleware {
	return func(next message.HandlerFunc) message.HandlerFunc {
		return func(orig *message.Message) ([]*message.Message, error) {
			msgs, err := next(orig)
			if err == nil {
				return msgs, nil
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			topic := message.SubscribeTopicFromCtx(orig.Context())
			if topic == "" {
				topic = fallbackTopic
			}
			headers := make(map[string]string, len(orig.Metadata))
			for k, v := range orig.Metadata {
				headers[k] = v
			}
			meta, marshalErr := json.Marshal(struct {
				Headers map[string]string `json:"headers,omitempty"`
				Topic   string            `json:"topic"`
			}{Topic: topic, Headers: headers})
			if marshalErr != nil {
				return nil, marshalErr
			}

			errorClass := dlq.ErrorClassRetriesExhausted
			attempts := 1 + maxRetries
			if isPermanent != nil && isPermanent(err) {
				errorClass = dlq.ErrorClassPermanent
				attempts = 1
			}
			_, recErr := q.Record(orig.Context(), pool, dlq.NewEntry{
				Queue:          queueName,
				Source:         topic,
				OriginalID:     orig.UUID,
				IdempotencyKey: queueName + ":" + orig.UUID,
				SubjectID:      orig.Metadata.Get("subject_id"),
				ErrorClass:     errorClass,
				ErrorMessage:   err.Error(),
				Attempts:       attempts,
				Payload:        orig.Payload,
				Metadata:       meta,
			})
			if recErr != nil {
				return nil, fmt.Errorf("record to dlq: %w", recErr)
			}
			return nil, nil
		}
	}
}
```

Pair it with a `dlq.Redriver` that decodes `topic` and `headers` from `entry.Metadata`, restores them onto a new `message.Message`, tags `dlq_redriven_from`, and republishes via `pub.Publish`. See the full runnable example in [`dlq/examples/watermillhook`](https://github.com/eventsalsa/eventsalsa/tree/main/dlq/examples/watermillhook).
