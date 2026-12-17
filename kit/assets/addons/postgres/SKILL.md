---
name: eventsalsa-postgres
addon: postgres
summary: PostgreSQL storage and transaction boundaries across Event-Sourced (cqrspostgres) and State-Based (pgx/v5) repositories
description: Configure PostgreSQL transactions, optimistic concurrency, inline projections, EventCodec pool wiring, and PgBouncer compatibility across Event-Sourced and State-Based backends.
---

# PostgreSQL Storage & Transaction Boundaries (`postgres`)

Applies when backing CQRS repositories and inline projections with PostgreSQL via `eventsalsa.dev/cqrs/persistence/postgres` (`cqrspostgres`) and `pgx/v5`.

1. **Event-Sourced vs. State-Based persistence & transaction ownership (honoring `specs/**/infra.md` overrides):**
   - **Event-Sourced (`cqrspostgres`):** `cqrspostgres.NewEventRepository` and `cqrspostgres.NewSnapshotAdapter` manage isolated `InReadTx`/`InTx` calls (running attached `cqrspostgres.Projection`s inside the same write transaction) and are non-reentrant (failing with `ErrTxAlreadyActive` if `ctx` already holds a `pgx.Tx`). Only when combining a single-aggregate append with external SQL writes outside repository projection hooks inside one ACID transaction, mount `cqrspostgres.MustTxMiddleware(pool)` on `command.Bus` paired with `cqrspostgres.NewTxEventRepository` / `cqrspostgres.NewTxSnapshotAdapter`.
   - **State-Based (`persistence` + `pgx/v5`):** Implement `persistence.StateRepository[S]` (`eventsalsa.dev/cqrs/persistence`) so `Load` maps missing rows to `persistence.ErrNotFound`, while `Save` handles new inserts (`expectedVersion == 0`) and version-checked updates (`WHERE version = $N`) mapping unique or 0-row version conflicts to `persistence.ErrConcurrencyConflict`—or compose `persistence.NewAdapter` inside a single `pgx.Tx` when committing state updates alongside transactional SQL outbox writes. Because `eventsalsa.dev/cqrs/persistence/postgres` depends on `eventsalsa.dev/store`, pure State-Based services avoiding any Event Store dependency manage `pgx.Tx` directly with `pgx/v5` rather than importing `cqrspostgres`.
2. **Inline projections (`cqrspostgres.Projection`):** Attach synchronous same-DB projections to `NewEventRepository` / `NewTxEventRepository` (or snapshot adapters) to execute inside the append transaction; keep SQL idempotent with `WHERE table.version < $N`.
3. **Codec execution timing:** Narrow-tx writes (`Append` and `NewSnapshotAdapter`) run `EventCodec.Encode(ctx, ...)` before `InTx` begins and without a `pgx.Tx` parameter. Hold `*pgxpool.Pool` on codecs that query auxiliary PostgreSQL tables, using `cqrspostgres.TxFromContext(ctx)` in wide-tx mode and falling back to `*pgxpool.Pool` in narrow-tx mode.
4. **PgBouncer & `LISTEN/NOTIFY`:** Behind PgBouncer transaction pooling, use `pgx.QueryExecModeSimpleProtocol`, `pgx.QueryExecModeExec`, `pgx.QueryExecModeDescribeExec`, or `pgx.QueryExecModeCacheDescribe` (never `pgx.QueryExecModeCacheStatement`). Route consumer `LISTEN` dispatchers via a session-level connection (`consumer.WithNotifyConnectionString`) or `consumer.DispatcherStrategyPoll` rather than transaction pooling, honoring any explicit pool limits, query modes, or dispatcher overrides in `specs/**/infra.md`.
