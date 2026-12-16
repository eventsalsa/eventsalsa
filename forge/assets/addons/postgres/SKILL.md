---
name: eventsalsa-postgres
addon: postgres
summary: cqrs/persistence/postgres transactions (InReadTx/InTx/MustTxMiddleware), StateRepository OCC, inline projections, codec timing, and PgBouncer
description: Configure cqrs/persistence/postgres transactions across Event-Sourced and State-Based backends, inline projections, EventCodec pool wiring, and PgBouncer compatibility.
---

# PostgreSQL Storage & Transaction Boundaries (`cqrs/persistence/postgres`)

Applies when backing CQRS repositories and inline projections with PostgreSQL via `eventsalsa.dev/cqrs/persistence/postgres` (`cqrspostgres`) and `pgx/v5`.

1. **Narrow vs. wide transaction ownership:**
   - **Event-Sourced:** `cqrspostgres.NewEventRepository` and `cqrspostgres.NewSnapshotAdapter` manage isolated `InReadTx`/`InTx` calls and are non-reentrant (failing with `ErrTxAlreadyActive` if `ctx` already holds a `pgx.Tx`). When combining a single-aggregate event append with auxiliary SQL writes (such as outbox rows or key creation) inside one ACID transaction, mount `cqrspostgres.MustTxMiddleware(pool)` on `command.Bus` paired with `cqrspostgres.NewTxEventRepository` / `cqrspostgres.NewTxSnapshotAdapter`.
   - **State-Based:** Implement `persistence.StateRepository[S]` (`eventsalsa.dev/cqrs/persistence`) using `cqrspostgres.InReadTx` / `cqrspostgres.InTx` (or `cqrspostgres.RequireTx(ctx)` inside `MustTxMiddleware`) with optimistic concurrency (`WHERE version = $N`), or use `persistence.NewAdapter` inside one `pgx.Tx` when pairing state updates with a transactional SQL outbox.
2. **Inline projections & read migrations:** Attach `cqrspostgres.Projection`s (`1–2` same-DB read tables or strict-consistency lookup tables) inside the append transaction; keep SQL idempotent with `WHERE table.version < $N`. Ship production SQL DDL for all projection tables under `migrations/` rather than creating read tables solely inside test helpers, and pair bounded `cqrspostgres.IsConcurrencyConflict(err)` retries with `command.Reject` classification on exhaustion (`409 Conflict`).
3. **Codec execution timing:** Narrow-tx writes (`Append` and `NewSnapshotAdapter`) run `EventCodec.Encode(ctx, ...)` before `InTx` begins and without a `pgx.Tx` parameter. Hold `*pgxpool.Pool` on codecs that query key or metadata tables (using the active `tx` when `cqrspostgres.TxFromContext(ctx)` returns `true` in wide-tx mode, and falling back to `*pgxpool.Pool` when it returns `false` in narrow-tx mode), and inspect `ctx` in `Encode` when recording custom actor or audit metadata.
4. **PgBouncer & `LISTEN/NOTIFY`:** Behind PgBouncer transaction pooling, use `pgx.QueryExecModeSimpleProtocol`, `pgx.QueryExecModeExec`, `pgx.QueryExecModeDescribeExec`, or `pgx.QueryExecModeCacheDescribe` (never `pgx.QueryExecModeCacheStatement`). Route consumer `LISTEN` dispatchers via a session-level connection (`consumer.WithNotifyConnectionString`) or `consumer.DispatcherStrategyPoll` rather than transaction pooling.
