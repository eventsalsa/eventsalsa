---
name: eventsalsa-consumer
addon: consumer
summary: Async Projectors vs WithStartFromHead Reactors, failure policies, pool sizing, PgBouncer leases
description: Run async Projectors and Reactors reliably behind pg_snapshot_xmin with eventsalsa/consumer.
---

# Async Consumer Projectors & Reactors (`eventsalsa/consumer`)

Enable when running asynchronous projections or side-effecting reactors tailing `eventsalsa/store`.

1. **Projectors vs. Reactors:** Implement `TxProjection`/`TxBatchProjection` (same-DB SQL atomic with checkpoints) or `DetachedProjection`/`DetachedBatchProjection` (external stores; only `DetachedProjection` supports opt-in `WithPartialBatchCommit`), both defaulting to `WithStartFromBeginning()`. Implement `Reactor` (`React(ctx, pe)`) for single-event side effects, which enables partial commit and defaults to **`WithStartFromHead()`** so new reactors skip history; await `Daemon.WaitReady(ctx)` before seeding tests/traffic.
2. **Failure policies & DLQ:** Classify errors with `failure.Retryable` / `failure.Permanent` and configure `WithFailurePolicy(FailurePolicyRetry)` + `WithMaxRetries` + `WithPoisonHandler` (default retry policy for `Reactor` and detached projections) so permanent or exhausted failures dead-letter before checkpoint advance. Update `consumer.OnEventTypes(...)` filters whenever new domain events are added.
3. **Pools, PgBouncer & visibility horizon:** Keep `consumer/migrations` table names matched with `consumer.Config`. Size shared `*pgxpool.Pool` across concurrent daemons (`>= NumDaemons * (1 + MaxConcurrentHandlers) + Headroom`), pair `LeaderStrategyLease` with `DispatcherStrategyPoll` (default) behind PgBouncer tx pooling (`LeaderStrategyAdvisory` otherwise), and set `idle_in_transaction_session_timeout` so short transactions never pin `pg_snapshot_xmin`.
