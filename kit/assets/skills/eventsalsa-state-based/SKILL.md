---
name: eventsalsa-state-based
description: State-Based PostgreSQL CQRS with persistence.StateRepository[S], persistence.FromStateRepository, persistence.NewAdapter + pgx.BeginFunc, WHERE version = $N OCC, explicit read-only tx, PgBouncer/pool sizing, and testcontainers-go.
---

# State-Based PostgreSQL CQRS (`eventsalsa-state-based`)

Applies when persisting current aggregate state directly in relational PostgreSQL tables without an append-only event store (`eventsalsa.dev/cqrs/persistence` and `pgx/v5`). Note that `eventsalsa.dev/cqrs/persistence`, `eventsalsa.dev/cqrs/persistence/postgres`, and `eventsalsa.dev/choreo/trace` are standalone Go modules rather than packages inside `eventsalsa.dev/cqrs` or `eventsalsa.dev/choreo`—add them separately via `go get`. Follow `<ctx>/infra/` subpackage ownership in `eventsalsa-boundaries`: `persistence/` owns `StateRepository[S]`, `NewAdapter` transactions, and transactional outbox row inserts inside `pgx.Tx` (via an interface injected from `bootstrap`); forwarders and broker/schema adapters live in `messaging/` (when publishing integration contracts).

## 1. Repository & Explicit Transaction Ownership

- **Zero event-store dependency:** Because `eventsalsa.dev/cqrs/persistence/postgres` depends on `eventsalsa.dev/store`, pure State-Based services manage `pgx.Tx` directly with `pgx/v5` rather than importing `cqrspostgres`.
- **`persistence.StateRepository[S]`:** Implement `Load` mapping missing rows to `persistence.ErrNotFound`, and `Save` handling initial inserts (`expectedVersion == 0`) and version-checked updates (`WHERE version = $N`), mapping unique-key or 0-row version conflicts to `persistence.ErrConcurrencyConflict`.
- **Compile-time binding (`persistence.FromStateRepository`) vs. `persistence.NewAdapter`:** Use `persistence.FromStateRepository(repo, decider)` for compile-time binding of a `StateRepository[S]` and `Decider[S, E]` into `persistence.Adapter[S, E]` for `persistence.NewCommandHandler` (missing records start from `decider.Initial(id)` at version `0`; emitted events fold through `decider.Evolve` and save with `expectedVersion`). When committing a single-aggregate state update alongside DB constraints, reservation or inline lookup tables, inline read-model table updates, auxiliary SQL, or transactional SQL outbox inserts (when publishing integration contracts; if using Watermill SQL outbox, see `eventsalsa-watermill`), compose `persistence.NewAdapter` inside one explicit `pgx.BeginFunc` transaction—passing `pgx.Tx` explicitly rather than storing transactions in `context.Context`.
- **Explicit read-only queries:** Open explicit read-only transactions (`pgx.TxOptions{AccessMode: pgx.ReadOnly}`) or query `*pgxpool.Pool` directly inside `query.Bus` handlers; never store transactions in `context.Context`.
- **Outbox event schemas:** When publishing integration contracts via a transactional SQL outbox, define emitted domain events under `domain/events/vN/` so `eventsalsa check-events` verifies schema immutability and `.choreo` parity (`EVENT001`–`EVENT005`). Default to unpartitioned `outbox_messages` (`BYTEA` payload) and `outbox_offsets`, remind the user to decide partitioning/retention in `specs/**/infra.md`, and expose a runnable `cmd/` worker entrypoint (dedicated `cmd/worker` or unified `cmd/server`) starting the Watermill `forwarder` and `Router` (see `eventsalsa-watermill`).
- **Encrypted fields without `eventmap-gen`:** `eventsalsa check-events` `EVENT006` automatically skips confirmed State-Based contexts (importing `eventsalsa.dev/cqrs/persistence` with zero `eventsalsa.dev/store` or `eventsalsa.dev/cqrs/persistence/postgres` imports or `eventmap-gen` directives); keep `-skip-encryption-parity` only as a manual escape hatch for custom non-eventsalsa persistence. Handle `@encrypt(...)` fields directly in the repository field layer rather than generating unused `event_mapping.gen.go` files that import `eventsalsa.dev/store` (see `eventsalsa-encryption` §5).

## 2. PgBouncer & Pool Sizing

- Behind PgBouncer transaction pooling, use `pgx.QueryExecModeSimpleProtocol`, `pgx.QueryExecModeExec`, `pgx.QueryExecModeDescribeExec`, or `pgx.QueryExecModeCacheDescribe` (never `pgx.QueryExecModeCacheStatement`).
- Size `*pgxpool.Pool` within Postgres/PgBouncer budgets (leaving headroom for concurrent API requests, outbox forwarders, and test workers), configure `idle_in_transaction_session_timeout`, and honor any explicit pool or query-mode overrides declared in `specs/**/infra.md`.

## 3. PostgreSQL Integration Suites (`testcontainers-go`)

- Gate live DB suites behind `//go:build integration` in a single flat `integration_test/` package (`gopls` `"buildFlags": ["-tags=integration"]`) using `testcontainers-go/modules/postgres`.
- Start one PostgreSQL container in `TestMain` (isolating tests via truncated tables, schemas, or per-test databases) and terminate it after `m.Run()`.
- Size test `pgxpool` `MaxConns` with sufficient headroom for concurrent requests and background forwarders, and exercise real authenticated public entrypoints awaiting observable state rather than inspecting internal tables or queues directly.
