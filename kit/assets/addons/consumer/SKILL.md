---
name: eventsalsa-consumer
addon: consumer
summary: Implementation interpretation for async projections (WithStartFromBeginning) and Reactors (WithStartFromHead), DLQs, pools, and PgBouncer
description: Implement async read-model Projectors and reactive side-effect/policy Reactors reliably behind pg_snapshot_xmin with eventsalsa/consumer.
---

# Async Consumer Projectors & Reactors (`eventsalsa/consumer`)

## Implementation Interpretation

1. **Async read models (`projection ... { delivery async }`):** Implement `TxProjection`/`TxBatchProjection` (checkpoint committed atomically in same PostgreSQL tx) or `DetachedProjection`/`DetachedBatchProjection` (external read stores; opt-in `WithPartialBatchCommit`). Projections default to **`WithStartFromBeginning()`** `(0, 0)` so read models rebuild deterministically from history.
2. **Reactive handlers & event relays (`Reactor`):** Implement `Reactor` (`React(ctx, pe)`) for single-event execution with per-event partial commit and **`WithStartFromHead()`** by default (skipping historical events when newly attached). Always await `Daemon.WaitReady(ctx)` before seeding tests or live traffic. A `Reactor` fulfills two distinct infrastructure roles while tactical policy decisions remain pure inside `<ctx>/domain`:
   - **Direct same-context policy driver or external caller (Event-Sourced default):** Calls a pure `domain` policy, restores causation via `cqrspostgres.ContextWithEventCausation` (`eventsalsa.dev/cqrs/persistence/postgres`), and dispatches follow-up commands via `command.Bus` (`eventsalsa.dev/choreo/trace`: `trace.WithPolicyName(...)`), or invokes injected `<ctx>/infra` external gateway adapters (`trace.WrapHTTPClient` / `trace.RunExternalCall` in integration tests).
   - **Outbox-free broker relay (`EventRelay`):** Publishes settled domain events onto broker topics (`trace.WithReactorAsRelay()` in tests) for cross-context integration contracts or when `specs/**/infra.md` routes intra-context reactions via a broker topic.

## Operational Guardrails

1. **Failure classification & poison DLQ:** Wrap errors with `failure.Retryable` / `failure.Permanent` (`eventsalsa.dev/consumer/failure`). `FailurePolicyRetry` is default on `Reactor` and detached projections; explicitly register `WithMaxRetries` + `WithPoisonHandler` (alongside `WithFailurePolicy(FailurePolicyRetry)` where desired, honoring any retry/DLQ limits declared in `specs/**/infra.md`) so permanent or exhausted failures dead-letter before checkpoint advance. Keep `consumer.OnStreamTypes(...)` and `consumer.OnEventTypes(...)` filters aligned when adding aggregates or domain events.
2. **Pool sizing & PostgreSQL visibility horizon:** Match `consumer/migrations` schema/table names using `consumer.WithInstancesTable`, `WithAssignmentsTable`, `WithCheckpointsTable`, and `WithLeaderLeasesTable`. Size shared `*pgxpool.Pool` within Postgres/PgBouncer budgets (`>= NumDaemons * (1 + max concurrent handlers) + Headroom`), pair `LeaderStrategyLease` with `DispatcherStrategyPoll` (default) behind PgBouncer transaction pooling (`LeaderStrategyAdvisory` otherwise), configure `idle_in_transaction_session_timeout` so idle transactions never pin `pg_snapshot_xmin`, and apply any explicit pool, leader, or dispatcher overrides declared in `specs/**/infra.md`.
