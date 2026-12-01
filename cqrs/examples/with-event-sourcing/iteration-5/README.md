# Iteration 5: Modular Event Sourcing (`Ordering` + `Payments`) with `consumer` & Watermill

Extends [`iteration-4`](../iteration-4/) into a two-module (`internal/ordering` and `internal/payments`) PostgreSQL event-sourced system using `eventsalsa/consumer` relays and a shared [Watermill](https://watermill.io/) `Router` with zero extra SQL outbox tables.

## Module Architecture

- **Public module contracts:** `ordering/{commands,events,queries}` and `payments/{commands,events}`.
- **Private module internals (`internal/ordering` & `internal/payments`):** Each module owns its own `domain/` (`Decider` + `spectest`), `infra/persistence/` (`eventmap-gen` + PostgreSQL store/snapshots), `infra/acl/` (command ACLs, domain-to-integration Protobuf translation, and foreign-event translation in one cohesive package), and `infra/messaging/` route registration. `TestModuleIsolationBoundaries` enforces that modules never import each other's internal packages.
- **Shared transport (`internal/messaging/`):**
  - [`DomainRelayReactor`](internal/messaging/domain_relay_reactor.go): reusable outbox-free `consumer.Reactor` publishing settled store events (`ordering_domain_relay` on `"Order"` and `payments_domain_relay` on `"Payment"`) with `consumer.WithStartFromHead()` and [`NewWatermillPoisonHandler`](internal/messaging/poison.go).
  - [`NewRouter`](internal/messaging/router.go): mounts Ordering and Payments handlers on **one shared Watermill `Router`** with unified `Recoverer`, `Retry` (`ShouldRetry` skipping `command.IsRejected` + `messaging.IsPermanent`), and `PoisonQueueWithFilter` (`eventsalsa.poison`).

## Closed-Loop Workflow

1. Dispatch `PlaceOrder` and `AddOrderItem` on `OrderingCommands`.
2. Dispatch `CapturePayment` on `PaymentsCommands`; `payments_domain_relay` + `payments_integration_events` emit public `PaymentCaptured` Protobuf onto `payments.events.v1`.
3. Ordering's `ordering/infra/acl/payment_events.go` translates `PaymentCaptured` -> synchronous `ConfirmOrder` with preserved `TraceID` and `CausationID = EventID`.
4. `ordering_domain_relay` publishes `OrderConfirmed` -> `NewFulfillmentReactionHandler` dispatches `RequestOrderFulfillment`, while `MarshalOrderIntegrationEvent` emits `OrderPlaced`, `OrderConfirmed`, and `OrderFulfillmentRequested` onto `ordering.events.v1` (keeping internal `OrderItemAdded` encapsulated).

## Running

```bash
cd cqrs/examples

# Unit tests (no PostgreSQL required)
go test -race -count=1 ./with-event-sourcing/iteration-5/...

# Full PostgreSQL end-to-end run
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run ./with-event-sourcing/iteration-5
```
