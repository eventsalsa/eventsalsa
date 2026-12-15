---
name: eventsalsa-postgres
addon: postgres
summary: cqrs/persistence/postgres tx ownership, inline projections, codec timing, and PgBouncer modes
description: Configure cqrs/persistence/postgres transactions, inline projections, EventCodec pool wiring, and PgBouncer compatibility.
---

# PostgreSQL Storage & Transaction Boundaries (`cqrs/persistence/postgres`)

Applies when backing CQRS repositories and inline projections with PostgreSQL via `pgx/v5`.

1. **Narrow vs. wide transaction ownership:** `NewEventRepository` and `NewSnapshotAdapter` manage isolated `InReadTx`/`InTx` calls and are strictly non-reentrant (failing with `ErrTxAlreadyActive` if `ctx` already holds a `pgx.Tx`). For multi-stream or multi-table atomic writes inside one ACID unit, mount `postgres.MustTxMiddleware(pool)` on `command.Bus` paired with `NewTxEventRepository` / `NewTxSnapshotAdapter`.
2. **Inline projections:** Attach `postgres.Projection`s (`1–2` same-DB read tables or strict consistency lookup tables) inside the append transaction; keep SQL idempotent with `WHERE table.version < $N`.
3. **Codec execution timing:** Narrow-tx writes (`Append` and `NewSnapshotAdapter`) run `EventCodec.Encode(ctx, ...)` before `InTx` begins and without a `pgx.Tx` parameter. Hold `*pgxpool.Pool` on narrow-tx codecs that query key/metadata tables (or read `TxFromContext` in wide-tx mode), and inspect `ctx` in `Encode` when recording audit metadata.
4. **PgBouncer & `LISTEN/NOTIFY`:** Use `pgx.QueryExecModeSimpleProtocol`, `Exec`, `DescribeExec`, or `CacheDescribe`—never `QueryExecModeCacheStatement`. Route consumer `LISTEN` dispatchers via a session-level connection (`consumer.WithNotifyConnectionString`) or `consumer.DispatcherStrategyPoll` rather than transaction pooling.
