---
name: eventsalsa-state-based
description: Interpret aggregates as relational PostgreSQL state using eventsalsa.dev/cqrs/persistence, explicit pgx transactions, version-checked OCC, read-only queries, and transactional outboxes.
---

# State-Based PostgreSQL CQRS (`eventsalsa-state-based`)

Interprets tactical aggregates directly as relational PostgreSQL rows (`eventsalsa.dev/cqrs/persistence` + `pgx/v5`) without an append-only event store. Choose State-Based persistence when current state suffices and full event-stream history is unnecessary.

## 1. Zero Event-Store Coupling & Explicit Transactions

- **Keep State-Based pure:** Manage `pgx.Tx` directly with `pgx/v5`; do not import `eventsalsa.dev/cqrs/persistence/postgres` or `eventsalsa.dev/store` (which drag in event-store dependencies).
- **Optimistic concurrency (`StateRepository[S]`):** Map missing rows on `Load` to `persistence.ErrNotFound`. Handle initial inserts (`expectedVersion == 0`) and version-checked updates (`WHERE version = $N`) on `Save`, mapping 0-row conflicts or aggregate primary-key unique violations to `persistence.ErrConcurrencyConflict` (business-uniqueness constraints map to domain refusals, never blind retries).
- **Single-transaction composition:** Use `persistence.FromStateRepository(repo, decider)` for straightforward single-table persistence. Whenever a command also commits DB constraints, operational tables (such as `*_reservations`, `*_claims`, `*_refs`, or lookup tables), inline read models, encryption key operations, or transactional SQL outbox inserts (for published contracts per `eventsalsa-messaging`), compose `persistence.NewAdapter` inside one explicit `pgx.BeginFunc` transaction—passing `pgx.Tx` explicitly rather than via `context.Context` (use `eventsalsa-query-builder` when conditional `UPDATE` or multi-row child `INSERT` queries outgrow static SQL). Prefer keeping inline read models lightweight and disposable (`timba` favors `<name>_view_vN`), discouraging write-side invariants (such as business `UNIQUE` constraints) on view tables in favor of the aggregate state table or dedicated write-side operational tables owned by `<ctx>/infra/persistence/`.
- **Explicit read-only queries:** Execute `query.Bus` handlers inside explicit read-only transactions (`pgx.ReadOnly`) or direct `*pgxpool.Pool` reads (use `eventsalsa-query-builder` for dynamic filters, sorting, or pagination).

## 2. Published Contracts, Confidentiality & Operations

- **Contract event schemas:** When publishing integration contracts via a transactional outbox, still declare emitted domain events under `domain/events/vN/` so `eventsalsa check-events` verifies immutability and `.choreo` parity (`EVENT001`–`EVENT005`).
- **Field encryption without `eventmap-gen`:** Handle `@encrypt(...)` fields directly inside the repository layer (do not generate unused `event_mapping.gen.go` files). Because `EVENT006` applies deterministically only when `eventmap-gen` is used, verify real confidentiality across DB tables, outboxes, broker messages, and logs via runtime canary checks (see `eventsalsa-encryption`).
- **PgBouncer & pool sizing:** Avoid prepared-statement caching behind transaction pooling (`pgx.QueryExecModeExec` or `SimpleProtocol`; see `eventsalsa-schema-isolation` for role isolation and transaction-pooling safety). Size pools with headroom for concurrent API requests, outbox forwarders, and workers, configure `idle_in_transaction_session_timeout`, and honor any `specs/**/infra.md` overrides.
- **Reference example:** Read [`references/state-based.md`](references/state-based.md) for verified `StateRepository[S]`, `FromStateRepository`, `NewAdapter` + `pgx.BeginFunc`, and read-only query wiring.
