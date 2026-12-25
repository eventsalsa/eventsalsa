---
name: eventsalsa-event-sourcing
description: Event-Sourced persistence with eventsalsa/store, migrate-gen, eventmap-gen, snapshot, cqrspostgres (InTx/InReadTx, inline projections, batch EventCodec), async consumer (Projector/Reactor, DLQs), PgBouncer/pools, and testcontainers-go.
---

# Event-Sourced Persistence, Consumers & Integration Suites (`eventsalsa-event-sourcing`)

Applies when persisting bounded-context state as append-only event streams using `eventsalsa.dev/store`, `eventsalsa.dev/snapshot`, `eventsalsa.dev/cqrs/persistence/postgres` (`cqrspostgres`), and `eventsalsa.dev/consumer`. Note that `eventsalsa.dev/cqrs/persistence`, `eventsalsa.dev/cqrs/persistence/postgres`, and `eventsalsa.dev/choreo/trace` are standalone Go modules rather than packages inside `eventsalsa.dev/cqrs` or `eventsalsa.dev/choreo`—add them separately via `go get`. Follow `<ctx>/infra/` subpackage ownership in `eventsalsa-boundaries` (`persistence/` for store/snapshot/`eventmap-gen` codecs, `projections/` for inline and async read models, `reactors/` for `consumer.Reactor` policy drivers, relays, external callers, and stateless side-effect workers—encoding `domain/events` -> `*/public/events` inside `reactors/`, not `persistence/`).

## 1. Event Store, Partitioning & Migrations (`eventsalsa/store`)

- **OCC & optional numeric range partitioning:** Use `NoStream()`, `Exact(n)`, or `Any()` with `stream_heads` unpartitioned for OCC. `store/migrations` (`DefaultConfig()`) defaults to `PartitionStrategyNone` (an unpartitioned `events` table); opt into numeric `global_position` RANGE partitioning with `-partition-strategy native` or `-partition-strategy partman` when required. Align `migrations.Config` table names with `storepostgres.StoreConfig`; readers advance behind `pg_snapshot_xmin` ordered by `(transaction_id, global_position)`. Honor any partitioning cadence (e.g., `pg_partman`), premake window, or archive/drop retention declared in `specs/**/infra.md`.
- **Manual `migrate-gen` invocation:** Scaffold one-off SQL migrations manually via `go run eventsalsa.dev/store/cmd/migrate-gen@latest` rather than `//go:generate`—do not rely on a pre-installed `migrate-gen` binary on `PATH`, because multiple `eventsalsa.dev` modules expose `cmd/migrate-gen` under the same name.

## 2. Schema Evolution (`eventmap-gen` & `check-events`)

- **Directory-versioned events:** Place domain events under `events/v1`, `events/v2`, ... reusing canonical struct names. Keep committed `vN` structs immutable and introduce `v(N+1)` side-by-side.
- **Self-contained domain events:** Include all module-owned attributes needed by projections and outbound contracts directly on domain events rather than patching missing fields from read models during publishing.
- **Codegen anchor:** Commit `//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input <rel-path-to-domain-events> -output . -package <pkg>` in the persistence package (omit `-module` so `eventmap-gen` derives the import path from `go.mod`; pass one comma-separated `-custom Event.Field,Event.vN.Field` flag for custom/encrypted fields — see `eventsalsa-encryption` — and one comma-separated `-upcast Event,OtherEvent.v1->v2` flag to generate native compile-time-typed `Upcasters` chains), and regenerate via `go generate ./...`.
- **Pinning codegen tools (`go.mod`):** For reproducible, offline-safe `go generate ./...` runs, pin `eventmap-gen` via Go 1.27 `tool` directives in `go.mod` and invoke it with `//go:generate go tool eventmap-gen -input <rel-path-to-domain-events> -output . -package <pkg>`:

  ```go
  tool (
  	eventsalsa.dev/store/cmd/eventmap-gen
  	// Optional: pin migrate-gen for offline manual scaffolding
  	eventsalsa.dev/store/cmd/migrate-gen
  )
  ```

  When `migrate-gen` is pinned, invoke it with its module-qualified path (`go tool eventsalsa.dev/store/cmd/migrate-gen`) so it cannot collide with other `eventsalsa.dev` modules exposing `cmd/migrate-gen`.
- **Decoding & upcasting:** Pass `-upcast` whenever an event evolves across versions so `eventmap-gen` emits `Upcasters` + `Decoder` (`NewDecoder`, `Decode`, `DecodeWith`, `DecodeEventsWith`) for standard events—or `NewCodec[D](custom, upcasters)` when combined with `-custom`, automatically running custom field decryption before `v1 -> vN` upcasting. Decode historical versions via `Decoder` / `Codec[D]` (legacy `FromESEvent`/`FromESEvents`/`FromESEventAs` fail closed on customized or upcasted versions, and `ToESEvents` fails closed on customized events). Prefer decoding persisted events in projections through the generated `event_mapping.gen.go` / decoder / codec and switching on concrete Go types (`switch ev := decoded.(type)`) rather than raw `event.EventType` switches or ad-hoc `json.Unmarshal(event.Payload, ...)` wire structs, which drift on schema evolution and bypass field-level encryption codecs. Verify with `eventsalsa check-events -dir . -against main` (`-discovery eventmap-gen` for strict discovery, enforcing `EVENT001`–`EVENT006`).

## 3. Snapshots (`eventsalsa/snapshot`)

- `snapshot/migrations` defaults to the unqualified `snapshots` table; when passing a schema-qualified `-snapshots-table <schema>.snapshots`, the generated migration automatically emits `CREATE SCHEMA IF NOT EXISTS <schema>;` before `CREATE TABLE IF NOT EXISTS`. (By contrast, `encryption/postgres/migrations` defaults to `infrastructure.encryption_keys` and requires a preceding `CREATE SCHEMA IF NOT EXISTS infrastructure;`.)
- Configure `SchemaVersion` checks, batch stream replay via `ApplyBatch`, and `PayloadTransformer`s receiving explicit `(ctx, tx, meta)` outside schema versioning (`Load`: `Transformers.Restore` -> `Upcasters` `v -> v+1` over plaintext bytes -> `Codec.Decode`), honoring KMS/KEK or snapshot retention overrides in `specs/**/infra.md`.
- Purge snapshots when deleting a stream via `snapshot.Store.Delete(ctx, tx, streamType, streamID)`. CQRS snapshot adapters fail loudly and roll back atomically on snapshot save errors by default (`BestEffortSnapshotSave: false`); opting into `BestEffortSnapshotSave: true` requires `Logger` or `OnSnapshotSaveError` and isolates only non-fatal codec/transformer errors in a savepoint while always propagating context, `pgx`/`pgconn`, `net.Error`, version-mismatch, and `IsFatalError` failures. Avoid unbatched `DELETE FROM snapshots WHERE schema_version < ...`, which pins `pg_snapshot_xmin`.

## 4. `cqrspostgres` Transactions, Inline Projections & Batch `EventCodec`

- **Explicit transaction ownership:** `cqrspostgres.NewEventRepository` and `cqrspostgres.NewSnapshotAdapter` manage isolated `InReadTx`/`InTx` calls (running attached `cqrspostgres.Projection` / `BatchProjection` hooks inside the same write `pgx.Tx`). When a specific lifecycle handler needs extra SQL inside the write transaction (such as key creation, erasure cleanup, or cross-stream checks) or post-commit steps (such as cache invalidation), open one explicit `cqrspostgres.InTx` directly with `LoadTx` / `AppendTx` in that handler rather than introducing a generic hook wrapper for all handlers (which also avoids `NewSnapshotAdapter` re-saving a snapshot after an erasure projection deletes it).
- **Inline projections:** Keep synchronous `cqrspostgres.Projection` / `BatchProjection` SQL idempotent with `WHERE table.version < $N`. Decode events through the generated `event_mapping.gen.go` / codec and `switch ev := decoded.(type)` so schema evolution, upcasting, and encryption stay centralized in one place.
- **Batch `EventCodec` with explicit `DBTX`:** Repository writes run `EventCodec` inside `InTx` passing the active `pgx.Tx` as an explicit `DBTX`, and reads (`Load` / `LoadTx`) pass the active read `pgx.Tx` (or `*pgxpool.Pool` in standalone queries). Codecs querying auxiliary PostgreSQL tables (such as keystores) must use that explicit `DBTX` directly without `context.Context` transaction lookups or pool fallbacks.

## 5. Async Projections & Reactors (`eventsalsa/consumer`)

1. **Async read models (`projection ... { delivery async }`):** Implement `TxProjection`/`TxBatchProjection` (checkpoint committed atomically in the same PostgreSQL tx) or `DetachedProjection`/`DetachedBatchProjection` (external read stores; opt-in `WithPartialBatchCommit`). Projections default to **`WithStartFromBeginning()`** `(0, 0)` so read models rebuild deterministically from history.
2. **Reactive handlers & relays (`Reactor` / `TxReactor`):** Single-event execution with **`WithStartFromHead()`** by default. Always await `Daemon.WaitReady(ctx)` before seeding tests or live traffic.
   - **`Reactor` (detached, per-event partial commit):** Direct same-context policy driver or external caller (restores causation via `cqrspostgres.ContextWithEventCausation`, dispatches follow-up commands via `command.Bus`, or invokes injected `<ctx>/infra/gateways/` adapters), or outbox-free broker relay publishing settled domain events onto broker topics.
   - **`TxReactor` (transactional, whole-batch rollback, `FailurePolicyFailFast` default):** Use when an intra-context policy writes pure local PostgreSQL rows (such as `watermill-sql/v4` command outbox rows for multi-command policies or local policy state) that must commit atomically with the checkpoint. Keep `React(ctx, tx, event)` strictly fast local SQL—never perform HTTP/network I/O, call `Commit`/`Rollback`, or dispatch directly to `command.Bus` inside it. Pass `WithMaxRetries(n)` / `WithFailurePolicy(FailurePolicyRetry)` to opt into retry. See `eventsalsa-watermill` for `TxFromPgx` + `forwarder.NewPublisher` and independent per-command router subscriptions.
3. **Runnable `cmd/` daemon & worker entrypoints:** Every service running a `consumer.Daemon` (or Watermill `forwarder`/`Router`) must expose a runnable `cmd/` entrypoint (dedicated `cmd/worker` alongside `cmd/server`, or unified `cmd/server` with graceful lifecycle/mode flags documented in `specs/**/infra.md`).
4. **Failure classification & poison DLQ:** Wrap errors with `failure.Retryable` / `failure.Permanent` (`eventsalsa.dev/consumer/failure`). Register `WithMaxRetries` + `WithPoisonHandler` (honoring retry/DLQ limits in `specs/**/infra.md`) so permanent or exhausted failures dead-letter before checkpoint advance. Keep `consumer.OnStreamTypes(...)` and `consumer.OnEventTypes(...)` filters aligned when adding aggregates or events.
5. **Table options:** Match `consumer/migrations` schema/table names with `consumer.WithInstancesTable`, `WithAssignmentsTable`, `WithCheckpointsTable`, and `WithLeaderLeasesTable`. When running separate daemons per bounded-context store, schema-qualify consumer tables per bounded context (`<bc>.consumer_*`)—sharing consumer tables across distinct stores misroutes handlers. Likewise, avoid sharing the same `<bc>.consumer_*` tables between two `consumer` daemons with different handler registries, because leader election and handler assignment assume all participating instances share the same registry; run one daemon per registry or give each daemon distinct table names/schemas.

## 6. PgBouncer, Pools & `LISTEN/NOTIFY`

- Behind PgBouncer transaction pooling, use `pgx.QueryExecModeSimpleProtocol`, `pgx.QueryExecModeExec`, `pgx.QueryExecModeDescribeExec`, or `pgx.QueryExecModeCacheDescribe` (never `pgx.QueryExecModeCacheStatement`).
- Pair `consumer.LeaderStrategyLease` with `consumer.DispatcherStrategyPoll` (default) behind PgBouncer transaction pooling (or route `LISTEN` via `consumer.WithNotifyConnectionString` / use `LeaderStrategyAdvisory` with direct session connections).
- Size shared `*pgxpool.Pool` within Postgres/PgBouncer budgets (`>= NumDaemons * (1 + max concurrent handlers) + Headroom`), configure `idle_in_transaction_session_timeout` so idle transactions never pin `pg_snapshot_xmin`, and apply any explicit pool, leader, or dispatcher overrides in `specs/**/infra.md`.

## 7. PostgreSQL Integration Suites (`testcontainers-go`)

- Gate live DB suites behind `//go:build integration` in a single flat `integration_test/` package (`gopls` `"buildFlags": ["-tags=integration"]`) using `testcontainers-go/modules/postgres`.
- Start one PostgreSQL container in `TestMain` (isolating tests via truncated tables, schemas, or per-test databases) and terminate it after `m.Run()`.
- Size test `pgxpool` `MaxConns` with the same daemon/handler headroom formula, and exercise real authenticated public entrypoints awaiting observable state rather than inspecting internal queues.
