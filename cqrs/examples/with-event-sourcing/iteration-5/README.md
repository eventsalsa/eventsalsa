# Iteration 5 — Outbox-Free `consumer.Reactor` Relay & Watermill Inbound/Outbound ACLs

In Iteration 5 of `with-event-sourcing`, commands execute synchronously through `command.Bus` against `postgres.NewSnapshotAdapter` (`store` + `snapshot` + `OrderOverviewProjection`), while **eventsalsa/consumer** and **ThreeDotsLabs Watermill** handle asynchronous messaging without any extra SQL outbox table:

1. **Outbox-Free Domain Relay ([`internal/infra/messaging/domain_relay_reactor.go`](./internal/infra/messaging/domain_relay_reactor.go)) & Shared DLQ ([`poison.go`](./internal/infra/messaging/poison.go)):**
   - `OrderDomainRelayReactor` (`consumer.Reactor`) tails settled domain events behind PostgreSQL's `pg_snapshot_xmin` horizon (`consumer.WithStartFromHead()`, `consumer.WithMaxRetries(2)`) and publishes them to `orders.domain.events`.
   - `NewWatermillPoisonHandler` isolates permanently failing relay events onto the same `orders.poison` DLQ topic used by the Watermill router.
2. **One Shared Watermill Router ([`internal/infra/messaging/router.go`](./internal/infra/messaging/router.go)):**
   - Mounts shared `PoisonQueueWithFilter`, `Retry.ShouldRetry`, and `Recoverer` middlewares over three focused handlers:
     - **In-BC Reaction ([`fulfillment_reaction_handler.go`](./internal/infra/messaging/fulfillment_reaction_handler.go)):** Reacts to `OrderConfirmed` by restoring `TraceID` + `CausationID = EventID` (`ContextWithMessageEventCausation`) and dispatching `RequestOrderFulfillment` on `command.Bus`.
     - **Outbound Integration ACL ([`outbound_integration_handler.go`](./internal/infra/messaging/outbound_integration_handler.go) & [`acl/integration_outbound.go`](./internal/infra/acl/integration_outbound.go)):** Translates milestones (`OrderPlaced`, `OrderConfirmed`, `OrderFulfillmentRequested`) into public `events/*.proto` contracts on `orders.integration.events.v1` while filtering out internal-only events (`OrderItemAdded`).
     - **Inbound Integration ACL ([`inbound_payments_handler.go`](./internal/infra/messaging/inbound_payments_handler.go) & [`acl/integration_inbound_payments.go`](./internal/infra/acl/integration_inbound_payments.go)):** Subscribes to foreign `payments.PaymentCaptured` Protos on `payments.integration.events.v1` and translates them into native `ConfirmOrder` commands on `command.Bus`.

## Run

```bash
# Run pure Decider specs, ACL/Router/Reactor/Poison tests without PostgreSQL
go test -race -count=1 ./with-event-sourcing/iteration-5/...

# Regenerate .pb.go contracts and eventmap-gen bindings
go generate ./with-event-sourcing/iteration-5/...

# Run full PostgreSQL + snapshots + consumer.Daemon + Watermill pipeline
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run ./with-event-sourcing/iteration-5
```
