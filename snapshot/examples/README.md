# snapshot/examples

Runnable example submodule (`eventsalsa.dev/snapshot/examples`) demonstrating `eventsalsa.dev/snapshot` alongside `eventsalsa.dev/store` and PostgreSQL.

## Examples

### `basic`

End-to-end walkthrough of stream snapshotting in [`basic/main.go`](basic/main.go):

- Schema setup from embedded `eventsalsa.dev/snapshot/migrations.FS` (including `CHECK (stream_version > 0)` and `CHECK (schema_version > 0)`) and `eventsalsa.dev/store/migrations.SQL`.
- Explicit `EventVersion: 1` on appended `store.Event` values, unique stream IDs per run (no table truncation), and fail-loud `default:` handling in `applyUserEvent`.
- State updates performed strictly through `applyUserEvents` on committed `appendRes.Events`.
- `snapshot.Policy`: `snapshot.EveryNEvents` + `res.ShouldSnapshot` and `snapshot.Never`.
- `RepositoryConfig.Version` parity guard and `SkipStreamVerification: true` for same-transaction saves immediately after `Append`.
- Payload transformer chain combining `snapshot.Gzip` / `snapshot.GzipWithMaxBytes` with a `snapshot.FuncTransformer` that authenticates `snapshot.PayloadMeta` via HMAC-SHA256.
- In-memory schema evolution via `Upcasters` (v1 -> v2 without full replay), verifying `meta.SchemaVersion` equals the persisted row version on `Restore`.
- Fallback vs. fail-fast error boundaries: missing-upcaster fallback, `FailOnCorruptSnapshot` (`snapshot.ErrCorruptSnapshot`), `OnSnapshotRejected`, and `IsFatalError`.
- Idempotent per-stream snapshot cleanup via `Store.Delete`.

## Prerequisites

- Go 1.27.4+
- PostgreSQL 16+ (or Docker for the integration test suite via `testcontainers-go`)

## Running the example

The example honors `DATABASE_URL` and falls back to the local development DSN (`host=localhost port=5432 user=postgres password=postgres dbname=eventsalsa_example sslmode=disable`). It handles `SIGINT` and `SIGTERM` cleanly via `signal.NotifyContext`.

```bash
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa_example?sslmode=disable" \
  go run ./basic
```

## Running tests

From `snapshot/examples`:

```bash
# Unit tests (no Docker required)
GOWORK=off go test -race -count=1 ./...

# Integration tests (requires Docker for testcontainers-go)
GOWORK=off go test -p 1 -v -race -count=1 -tags=integration ./...
```
