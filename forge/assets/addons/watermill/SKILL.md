---
name: eventsalsa-watermill
addon: watermill
summary: Outbox-free Reactor relays vs SQL outboxes, shared Router, topic-per-event ACLs, and causation
description: Connect eventsalsa modules or external brokers cleanly via Watermill relays, outboxes, and typed inbound subscribers.
---

# Watermill Relays, Outboxes & Inbound ACLs

Applies when integrating bounded modules or external brokers using ThreeDotsLabs Watermill.

1. **Outbox-free relay vs. SQL outbox:** Under Event Sourcing + `consumer`, publish integration contracts via sequential `consumer.Reactor` relays tailing the event store instead of maintaining a separate SQL outbox table. Without Event Sourcing, persist state + `watermill-sql/v4` `TxFromPgx` + `forwarder.NewPublisher` inside the exact same `pgx.Tx`.
2. **Shared router & DLQ filtering:** Mount one shared Watermill `Router` with `middleware.PoisonQueueWithFilter`, bounded `Retry` (`ShouldRetry` skipping `command.IsRejected(err)` and permanent decode/contract errors), and `Recoverer`. Route private reactions onto internal topics and public contracts onto versioned `topic-per-event` topics (`public/events`) translated by inbound ACL subscribers -> domain policy -> `command.Bus`.
3. **Causation propagation:** Copy `event_id` and `trace_id` onto `Message.Metadata` when publishing (use `cqrspostgres.ContextWithEventCausation` when reacting directly to `store.PersistedEvent` inside `consumer.Reactor`). In Watermill subscribers, restore `TraceID` and `CausationID = event_id` via `cqrs.WithObservability`, leaving `CommandID` empty so `command.ObservabilityMiddleware` mints a fresh `CommandID`.
