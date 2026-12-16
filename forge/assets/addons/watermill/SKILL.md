---
name: eventsalsa-watermill
addon: watermill
summary: Outbox-free relays vs SQL outboxes, Inbound ACL subscribers, broker routing, DLQs, and causation propagation
description: Implement cross-context contracts, non-ES SQL outboxes, and broker-routed policies cleanly with Watermill.
---

# Watermill Relays, Outboxes & Subscribers

## Implementation Interpretation

1. **Event-Sourced outbound relay vs. State-Based SQL outbox:**
   - **Event-Sourced (`store` + `consumer`):** Publish integration contracts onto versioned `topic-per-event` topics via sequential `consumer.Reactor` relays tailing the event store instead of maintaining a separate SQL outbox table.
   - **State-Based (mandatory SQL outbox):** Persist aggregate state alongside `watermillsql.NewPublisher(watermillsql.TxFromPgx(tx), ...)` wrapped by `forwarder.NewPublisher` inside the exact same `pgx.Tx`, and run `forwarder.NewForwarder` inside your messaging setup to relay pending outbox rows to the broker. Ensure custom SQL outbox migrations define `"metadata" JSON DEFAULT NULL` (required by `watermill-sql`'s PostgreSQL schema adapter, never `BYTEA`).
2. **Broker-routed policies & Inbound ACLs:**
   - **Cross-context contracts (`on contract ... via "<Inbound ACL>"`):** Subscribe via Watermill handlers in `<ctx>/infra` (contexts never tail another context's event store). Decode published contracts into local domain notices, call the pure `domain` policy, and dispatch onto `command.Bus`.
   - **Intra-context broker option:** Route same-context reactions through an internal Watermill topic when key-partitioned concurrency or worker backpressure isolation is required instead of direct `consumer.Reactor` execution.

## Router, DLQ & Causation Rules

1. **Shared router, handlers & filtering:** Register sink subscribers with `Router.AddConsumerHandler` (`watermill v1.5+`, avoiding deprecated `AddNoPublisherHandler`) ordered outermost-first: `middleware.PoisonQueueWithFilter` -> bounded `middleware.Retry` (`ShouldRetry` skipping `command.IsRejected(err)` and permanent decode/contract errors) -> `middleware.Recoverer`. Keep `gochannel.Config.PreserveContext` `false` (or publish with `context.WithoutCancel(ctx)`) when relaying from short-lived `consumer.Reactor` scopes so post-return cancellation never causes `middleware.Retry` to short-circuit messages to the poison queue with `context.Canceled`.
2. **Causation propagation:** Forward `event_id` and `trace_id` on `Message.Metadata` when publishing. In inbound Watermill subscribers, restore `TraceID` and `CausationID = event_id` with an empty `CommandID` via `cqrs.WithObservability` before calling `command.Bus.Dispatch` so `command.ObservabilityMiddleware` generates a fresh `CommandID`.
