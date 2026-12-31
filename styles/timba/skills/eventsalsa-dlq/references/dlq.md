# `eventsalsa.dev/dlq` Integration Reference

Verified offline recipes matching `eventsalsa.dev/dlq` (`*dlqpostgres.DLQ`, `dlqpostgres.New(opts...)`) and runnable examples under `dlq/examples/{basic,consumerhook,watermillhook}`.

## 1. Migration Generation (`eventsalsa.dev/dlq/cmd/migrate-gen`)

```bash
# Default unpartitioned active + archive tables
go run eventsalsa.dev/dlq/cmd/migrate-gen \
  -output migrations \
  -filename 003_init_dlq.sql

# Schema-qualified tables with pg_partman monthly archive partitions + retention
go run eventsalsa.dev/dlq/cmd/migrate-gen \
  -output ordering/infra/migrations \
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

Use `-partition-strategy native` when `pg_partman` is not installed (emits pre-created range partitions plus a `DEFAULT` partition), and pair custom table names with `dlqpostgres.WithEntriesTable(...)` and `dlqpostgres.WithArchiveTable(...)`.

## 2. `eventsalsa.dev/consumer` Poison-Handler Adapter

Pass the returned `consumer.PoisonHandler` to `consumer.WithPoisonHandler(...)` alongside `consumer.WithMaxRetries(n)`. Returning any error stops the handler instead of advancing the checkpoint and dropping events.

```go
package reactors

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/dlq"
	dlqpostgres "eventsalsa.dev/dlq/postgres"
	"eventsalsa.dev/store"
)

type EventEnvelopeMeta struct {
	StreamType     string `json:"stream_type"`
	StreamID       string `json:"stream_id"`
	EventType      string `json:"event_type"`
	StreamVersion  int64  `json:"stream_version"`
	GlobalPosition int64  `json:"global_position"`
	EventVersion   int    `json:"event_version"`
}

func NewConsumerPoisonHandler(pool *pgxpool.Pool, q *dlqpostgres.DLQ, maxRetries int) consumer.PoisonHandler {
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
			meta, err := json.Marshal(EventEnvelopeMeta{
				StreamType:     ev.StreamType,
				StreamID:       ev.StreamID,
				StreamVersion:  ev.StreamVersion,
				EventType:      ev.EventType,
				EventVersion:   ev.EventVersion,
				GlobalPosition: ev.GlobalPosition,
			})
			if err != nil {
				return fmt.Errorf("marshal envelope metadata for event %s: %w", ev.EventID, err)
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
		if _, err := q.RecordBatch(ctx, pool, entries); err != nil {
			return fmt.Errorf("record poison batch: %w", err)
		}
		return nil
	}
}
```

## 3. Watermill Outermost Middleware & Redriver Adapter

Mount the DLQ middleware **outermost** per subscriber handler (never globally on a router shared with an outbox forwarder), placing `decryptMW` (which clones `orig` via `orig.Copy()` per `eventsalsa-messaging/references/watermill.md`) inside `middleware.Recoverer` so captured entries retain ciphertext rather than plaintext:

```go
handler.AddMiddleware(
	NewWatermillDLQMiddleware(pool, q, queueName, topic, maxRetries, isPermanent),
	retryMW.Middleware,
	middleware.Recoverer,
	decryptMW,
)
```

```go
package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/messaging"
	"eventsalsa.dev/dlq"
	dlqpostgres "eventsalsa.dev/dlq/postgres"
)

const redrivenFromHeader = "dlq_redriven_from"

type WatermillEnvelopeMeta struct {
	Headers map[string]string `json:"headers,omitempty"`
	Topic   string            `json:"topic"`
}

func extractSubjectID(meta message.Metadata) string {
	if meta.Get(messaging.MetaEncryption) == string(messaging.EncryptionEntity) {
		if scopeID := meta.Get(messaging.MetaEncScopeID); scopeID != "" {
			return scopeID
		}
	}
	return meta.Get("subject_id")
}

func NewWatermillDLQMiddleware(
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
			meta, marshalErr := json.Marshal(WatermillEnvelopeMeta{
				Topic:   topic,
				Headers: headers,
			})
			if marshalErr != nil {
				return nil, fmt.Errorf("marshal watermill metadata: %w", marshalErr)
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
				SubjectID:      extractSubjectID(orig.Metadata),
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

func NewWatermillRedriver(pub message.Publisher, isReservedHeader func(string) bool) dlq.Redriver {
	return dlq.RedriverFunc(func(_ context.Context, entry dlq.Entry) error {
		var meta WatermillEnvelopeMeta
		if err := json.Unmarshal(entry.Metadata, &meta); err != nil {
			return fmt.Errorf("decode watermill metadata: %w", err)
		}
		if meta.Topic == "" {
			return errors.New("watermill metadata missing topic")
		}

		// Preserve entry.OriginalID as the logical message ID bound into messaging.BuildAAD;
		// the broker transport layer assigns a fresh broker dedup ID for redriven deliveries
		// (for example, derived from dlq_redriven_from).
		replayed := message.NewMessage(entry.OriginalID, entry.Payload)
		for k, v := range meta.Headers {
			if isReservedHeader != nil && isReservedHeader(k) {
				continue
			}
			replayed.Metadata.Set(k, v)
		}
		replayed.Metadata.Set(redrivenFromHeader, entry.ID.String())
		return pub.Publish(meta.Topic, replayed)
	})
}
```

Ensure broker redrives satisfy both invariants together: assign a fresh broker deduplication ID so broker dedup windows do not silently drop replayed messages, and preserve the logical message ID bound into `messaging.BuildAAD` so encrypted payloads remain decryptable after replay.

## 4. Optional `cmd/dlq` Operator CLI Skeleton

Load and validate `DATABASE_URL` via your `eventsalsa-runtime-config` loader in production, wire `*dlqpostgres.DLQ` at the entrypoint, and inject your service's `dlq.Redriver` for `redrive`:

```go
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"
	"github.com/google/uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/dlq"
	dlqpostgres "eventsalsa.dev/dlq/postgres"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "dlq: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: dlq <stats|list|redrive|resolve|discard|scrub|purge> [flags]")
	}

	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	queue := fs.String("queue", "", "Queue name filter")
	idFlag := fs.String("id", "", "Entry UUID")
	actor := fs.String("actor", "", "Operator actor identifier")
	note := fs.String("note", "", "Audit note")
	subject := fs.String("subject", "", "Subject ID for GDPR scrub")
	olderThan := fs.Duration("older-than", 90*24*time.Hour, "Archive purge age threshold")
	limit := fs.Int("limit", 50, "List or purge batch limit")
	if parseErr := fs.Parse(args[1:]); parseErr != nil {
		return parseErr
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}
	if args[0] == "purge" && *olderThan <= 0 {
		return fmt.Errorf("-older-than must be > 0 (got %s)", *olderThan)
	}

	// Replace with config.Load() from eventsalsa-runtime-config in production.
	// When schema-isolation is enabled, either wrap pool with RoleScopedPool(<bc>_rw)
	// so operators can pass the NOINHERIT app_rw DSN, or connect with a <bc>_worker DSN.
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()

	q, err := dlqpostgres.New()
	if err != nil {
		return err
	}

	switch args[0] {
	case "stats":
		stats, err := q.Stats(ctx, pool)
		if err != nil {
			return err
		}
		fmt.Printf("pending=%d redriving=%d queues=%d\n", stats.TotalPending, stats.TotalRedriving, len(stats.Queues))
	case "list":
		entries, err := q.List(ctx, pool, dlq.ListFilter{Queue: *queue, Limit: *limit})
		if err != nil {
			return err
		}
		for i := range entries {
			fmt.Printf("%s\t%s\t%s\t%s\n", entries[i].ID, entries[i].Queue, entries[i].Status, entries[i].ErrorClass)
		}
	case "redrive":
		id, err := uuid.Parse(*idFlag)
		if err != nil {
			return err
		}
		// Inject your service's real dlq.Redriver (e.g. NewWatermillRedriver(pub, isReservedHeader)).
		return fmt.Errorf("wire a service-specific dlq.Redriver for entry %s (actor=%q note=%q)", id, *actor, *note)
	case "resolve":
		id, err := uuid.Parse(*idFlag)
		if err != nil {
			return err
		}
		archived, err := q.Resolve(ctx, pool, id, dlq.ResolveOptions{Actor: *actor, Note: *note})
		if err != nil {
			return err
		}
		fmt.Printf("resolved %s (%s)\n", archived.ID, archived.Outcome)
	case "discard":
		id, err := uuid.Parse(*idFlag)
		if err != nil {
			return err
		}
		archived, err := q.Discard(ctx, pool, id, dlq.DiscardOptions{Actor: *actor, Note: *note})
		if err != nil {
			return err
		}
		fmt.Printf("discarded %s (%s)\n", archived.ID, archived.Outcome)
	case "scrub":
		res, err := q.ScrubBySubject(ctx, pool, *subject)
		if err != nil {
			return err
		}
		fmt.Printf("scrubbed entries=%d archive=%d\n", res.EntriesScrubbed, res.ArchiveScrubbed)
	case "purge":
		purged, err := q.PurgeArchive(ctx, pool, time.Now().UTC().Add(-*olderThan), *limit)
		if err != nil {
			return err
		}
		fmt.Printf("purged=%d\n", purged)
	default:
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
	return nil
}
```
