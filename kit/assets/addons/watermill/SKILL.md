---
name: eventsalsa-watermill
addon: watermill
summary: Outbox-free relays vs SQL outboxes, Inbound ACL subscribers, broker routing, DLQs, and causation propagation
description: Implement cross-context contracts, non-ES SQL outboxes, and broker-routed policies cleanly with Watermill.
---

# Watermill Relays, Outboxes & Subscribers

Per `eventsalsa-boundaries`, place inbound broker handlers (cross-BC Inbound ACLs and intra-BC broker-routed events) in `<ctx>/infra/subscribers/`, `Router`/retry/poison wiring plus State-Based SQL outbox forwarders and query-mode schema adapters in `<ctx>/infra/messaging/` (injecting the outbox writer into `persistence/` via `bootstrap` so `persistence/` never imports `messaging/`), and `domain/events` -> `*/public/events` relay encoding in `<ctx>/infra/reactors/` (never inside `persistence/`).

## Implementation Interpretation

1. **Event-Sourced outbound relay vs. State-Based SQL outbox:**
   - **Event-Sourced (`store` + `consumer`):** Publish integration contracts onto versioned `topic-per-event` topics via sequential `consumer.Reactor` relays tailing the event store instead of maintaining a separate SQL outbox table.
   - **State-Based (mandatory SQL outbox):** Persist aggregate state alongside `watermillsql.NewPublisher(watermillsql.TxFromPgx(tx), ...)` wrapped by `forwarder.NewPublisher` inside the exact same `pgx.Tx`, and run `forwarder.NewForwarder` inside your messaging setup to relay pending outbox rows to the broker. `DefaultPostgreSQLSchema` creates per-topic tables (`watermill_<topic>`), so single-table `watermill_outbox` designs must override `GenerateMessagesTableName` and manage migrations explicitly. When pairing `watermill-sql/v4`'s PostgreSQL `JSON` columns (`DefaultPostgreSQLSchema`) with `pgx.QueryExecModeExec`, adapt `[]byte` payload and metadata arguments to text (e.g., via a custom schema adapter) because `QueryExecModeExec` encodes `[]byte` as `bytea`, which PostgreSQL rejects on `JSON` columns.
2. **Broker-routed policies & Inbound ACLs:**
   - **Cross-context contracts (`on contract ... via "<Inbound ACL>"`):** Subscribe via Watermill handlers in `<ctx>/infra/subscribers/` (contexts never tail another context's event store). Decode published contracts into local domain notices, call the pure `domain` policy, and dispatch onto `command.Bus`.
   - **Intra-context broker option:** Route same-context reactions through an internal Watermill topic when `specs/**/infra.md` requires key-partitioned concurrency or worker backpressure isolation instead of direct `consumer.Reactor` execution, honoring any explicit topic, partition-key, or DLQ settings declared there.
3. **Integration fixture reset (`resetDB`):** When truncating Watermill PostgreSQL tables between tests against a running subscriber or forwarder, truncate `watermill_offsets_*` **before** the outbox table and re-seed the zero offset (`'0'`) to avoid lock-order deadlocks.

## Router, DLQ & Causation Rules

1. **Shared router & filtering:** Mount handlers onto a shared Watermill `Router` ordered outermost-first: `middleware.PoisonQueueWithFilter` -> bounded `middleware.Retry` (`ShouldRetry` skipping `command.IsRejected(err)` and permanent decode/contract errors) -> `middleware.Recoverer`. Note that `watermill v1.5.3` `AddNoPublisherHandler` expects `func(*message.Message) error` (`NoPublishHandlerFunc`).
2. **Causation propagation:** Forward `event_id` and `trace_id` on `Message.Metadata` when publishing. In inbound Watermill subscribers, restore `TraceID` and `CausationID = event_id` with an empty `CommandID` via `cqrs.WithObservability` before calling `command.Bus.Dispatch` so `command.ObservabilityMiddleware` generates a fresh `CommandID`.
