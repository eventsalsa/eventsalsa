# DLQ Examples

Runnable examples and PostgreSQL integration tests for `eventsalsa.dev/dlq`.

The root `eventsalsa.dev/dlq` module carries zero dependencies on `store`, `consumer`, or Watermill. Integration hooks live in this standalone `dlq/examples` submodule (excluded from `release-please`) so every glue pattern is compiled and verified against real PostgreSQL.

## Examples

| Directory | Demonstrates |
| :--- | :--- |
| [`basic/`](basic/main.go) | Standalone `postgres.DLQ` lifecycle: `Record`, `List`, `Stats`, two-phase `Redrive`, `Resolve`, `Discard`, `ScrubBySubject`, and `PurgeArchive`. |
| [`consumerhook/`](consumerhook/main.go) | Wiring `eventsalsa.dev/consumer`'s `WithPoisonHandler` (with `failure.Permanent` and `WithMaxRetries`) to `postgres.DLQ.RecordBatch`, idempotent keys per handler and global position, non-blocking poison isolation, and `Redrive` / `Discard` after recovery. |
| [`watermillhook/`](watermillhook/main.go) | Outermost Watermill DLQ capture middleware ahead of `middleware.Retry` and `middleware.Recoverer` (propagating `context.Canceled` / `DeadlineExceeded`), recording original topic and headers, and redriving back onto a Watermill publisher with `dlq_redriven_from`. |

## Running Examples

Each example is a runnable `main` package. Point `DATABASE_URL` at a running PostgreSQL 16+ database:

```bash
cd dlq/examples
export DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa_dlq_example?sslmode=disable"

go run ./basic
go run ./consumerhook
go run ./watermillhook
```

## Running Tests

Unit tests run without Docker:

```bash
cd dlq/examples
GOWORK=off go test -v -race -count=1 ./...
```

Integration tests provision ephemeral PostgreSQL 16 containers via `testcontainers-go`:

```bash
cd dlq/examples
GOWORK=off go test -p 1 -v -race -count=1 -tags=integration ./...
```
