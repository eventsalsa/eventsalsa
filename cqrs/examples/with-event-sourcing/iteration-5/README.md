# Iteration 5 — Outbox-Free `consumer.Reactor` Relay & Watermill Reactive Policy

In Iteration 5 of `with-event-sourcing`, write commands, compressed `eventsalsa/snapshot` state folding, and the inline `OrderOverviewProjection` stay identical to [`../iteration-4/`](../iteration-4/), and are joined by an asynchronous reactive choreography loop powered by **`eventsalsa.dev/consumer`** and **ThreeDotsLabs Watermill**:

1. **Outbox-free `consumer.Reactor` relay ([`internal/infra/messaging/relay_reactor.go`](./internal/infra/messaging/relay_reactor.go)):**
   - `OrderEventRelayReactor` implements `consumer.Reactor` and is registered on `consumer.Daemon` with `consumer.WithStartFromHead()`, `consumer.WithMaxRetries(2)`, and `consumer.WithPoisonHandler(...)`.
   - Each settled `store.PersistedEvent` is translated into a Watermill `*message.Message` with stream partitioning metadata (`eventsalsa_partition_key = ev.StreamID`) and causal trace headers (`eventsalsa_event_id`, `eventsalsa_trace_id`, `eventsalsa_causation_id`).
   - Failures marked `failure.Permanent` or exhausting `WithMaxRetries` isolate the single failing event into the same Watermill poison topic (`events.orders.poison`) used by downstream Watermill routers.
2. **Non-blocking Watermill policy worker ([`internal/infra/messaging/policy_worker.go`](./internal/infra/messaging/policy_worker.go)):**
   - Consumes relayed events from `events.orders`, filtering for `OrderConfirmed`.
   - `ContextWithMessageEventCausation` rebuilds `cqrs.Observability` with `TraceID` and `CausationID = OrderConfirmed.EventID` (leaving `CommandID` empty so downstream `command.ObservabilityMiddleware` stamps a fresh `CommandID` without breaking event causality).
   - Dispatches `RequestOrderFulfillment` onto an internal passthrough command bus wrapped in Watermill's `middleware.PoisonQueueWithFilter` + `middleware.Retry.ShouldRetry` (skipping retries on `command.IsRejected(err)`).

## Run

```bash
# Run pure Decider specs, Watermill relay/DLQ tests, ACL/OCC tests, and mapping tests without PostgreSQL
go test -race -count=1 ./with-event-sourcing/iteration-5/...

# Regenerate .pb.go contracts and eventmap-gen bindings
go generate ./with-event-sourcing/iteration-5/...

# Run full PostgreSQL + snapshots + consumer.Daemon + Watermill pipeline
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run ./with-event-sourcing/iteration-5
```
