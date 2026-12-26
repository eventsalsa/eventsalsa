# Consumer Examples

Runnable examples and PostgreSQL integration tests demonstrating every handler shape, failure policy, observability hook, and multi-daemon deployment pattern in `eventsalsa.dev/consumer`.

## Examples

| Directory | Demonstrates |
| :--- | :--- |
| [`basic/`](basic/main.go) | `TxProjection` and `TxBatchProjection` writing PostgreSQL read models atomically with checkpoints, `Daemon.WaitReady`, `WithStartFromBeginning`, `OnStreamTypes`, and `OnEventTypes`. |
| [`reactors/`](reactors/main.go) | `DetachedProjection` (`WithPartialBatchCommit`), `DetachedBatchProjection`, `Reactor` (`WithStartFromHead`, `failure.Retryable`, `failure.Permanent`, `WithMaxRetries`, `WithPoisonHandler`), and `TxReactor` (atomic local SQL outbox writes with whole-batch rollback on error). |
| [`telemetry/`](telemetry/main.go) | `Observer`, `MultiObserver`, `NoopObserver`, `slog` bridging via `consumer.WithLogger`, `Detached` on `BatchStats`, and `IsReactor` on `BatchStats`, `DegradedStats`, and `PoisonBatchStats`. |
| [`multidaemon/`](multidaemon/main.go) | Schema-qualified multi-daemon isolation under `errgroup`, `LeaderStrategyLease`, `DispatcherStrategyNotify` paired with `storepostgres.WithNotifyChannel`, and `OnEventTypes` filtering. |

## Choosing a Handler Shape

| Shape | Method Signature | Transaction Scope | Default Start Position | Default Failure Policy | Partial-Batch Commit | Typical Use Case |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `TxProjection` | `Handle(ctx, tx, event)` | Daemon `tx` | `WithStartFromBeginning` | `FailurePolicyFailFast` | No (whole-batch rollback) | Single-row PostgreSQL read models updated atomically with checkpoint |
| `TxBatchProjection` | `Handle(ctx, tx, events)` | Daemon `tx` | `WithStartFromBeginning` | `FailurePolicyFailFast` | No (whole-batch rollback) | Bulk SQL upserts or batched read-model writes inside `tx` |
| `DetachedProjection` | `Handle(ctx, event)` | None (at-least-once) | `WithStartFromBeginning` | `FailurePolicyRetry` | Opt-in via `WithPartialBatchCommit` or `WithMaxRetries(n)` | External search indexes, caches, or HTTP APIs |
| `DetachedBatchProjection` | `Handle(ctx, events)` | None (at-least-once) | `WithStartFromBeginning` | `FailurePolicyRetry` | No (whole-batch) | Bulk external APIs (analytics ingestion, search bulk import) |
| `Reactor` | `React(ctx, event)` | None (at-least-once) | `WithStartFromHead` | `FailurePolicyRetry` | Enabled by default | Webhooks, emails, notifications, and downstream command dispatch |
| `TxReactor` | `React(ctx, tx, event)` | Daemon `tx` | `WithStartFromHead` | `FailurePolicyFailFast` | No (whole-batch rollback) | Atomic local SQL outbox rows or policy state without network I/O |

Never call `Commit` or `Rollback` on the daemon-provided `tx`, and never perform network I/O or dispatch to a command bus inside `TxProjection`, `TxBatchProjection`, or `TxReactor`.

## Generating Consumer Migrations (`migrate-gen`)

Generate the consumer metadata tables (`consumer_instances`, `consumer_assignments`, `consumer_checkpoints`, `consumer_leader_leases`) with `eventsalsa.dev/consumer/cmd/migrate-gen`:

```bash
# Default tables in the active schema
go run eventsalsa.dev/consumer/cmd/migrate-gen \
  -output ./db/migrations \
  -filename 002_consumer_tables.sql

# Schema-qualified tables for isolated domain daemons
go run eventsalsa.dev/consumer/cmd/migrate-gen \
  -output ./db/migrations \
  -filename 002_ordering_consumer.sql \
  -instances-table ordering.consumer_instances \
  -assignments-table ordering.consumer_assignments \
  -checkpoints-table ordering.consumer_checkpoints \
  -leader-leases-table ordering.consumer_leader_leases
```

Pair the generated tables with the matching `consumer.With*Table(...)` options (and generate the event store tables via `eventsalsa.dev/store/migrations`). Each runnable example in this directory bootstraps both schemas automatically at startup for convenience.

## Running Examples

Each example is a standalone `main` package in the `eventsalsa.dev/consumer/examples` submodule. Point `DATABASE_URL` at a running PostgreSQL 16+ database (defaults to `postgres://postgres:postgres@localhost:5432/eventsalsa_example?sslmode=disable`):

```bash
cd consumer/examples
export DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa_example?sslmode=disable"

go run ./basic
go run ./reactors
go run ./telemetry
go run ./multidaemon
```

## Running Tests

Unit tests run without Docker:

```bash
cd consumer/examples
GOWORK=off go test -v -race -count=1 ./...
```

Integration tests provision an ephemeral PostgreSQL 16 container via `testcontainers-go`:

```bash
cd consumer/examples
GOWORK=off go test -p 1 -v -race -count=1 -tags=integration ./...
```

To target an existing PostgreSQL instance instead of Docker:

```bash
cd consumer/examples
TESTCONTAINERS=false \
POSTGRES_HOST=localhost \
POSTGRES_PORT=5432 \
POSTGRES_USER=postgres \
POSTGRES_PASSWORD=postgres \
POSTGRES_DB=eventsalsa_consumer_examples \
GOWORK=off go test -p 1 -v -race -count=1 -tags=integration ./...
```
