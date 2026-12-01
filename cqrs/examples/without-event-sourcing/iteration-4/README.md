# Iteration 4: Modular CQRS (Ordering + Payments) Without Event Sourcing

Extends [`iteration-3`](../iteration-3/) from a single in-memory Ordering write model into a two-module (**Ordering** and **Payments**) modular monolith integrating asynchronously over [Watermill](https://watermill.io/) via **dual-append transactional outboxes**, unified per-module **ACLs**, and an async **CQRS read-model projection**.

## Key Patterns Demonstrated

1. **Bounded-context module boundaries (`internal/ordering` & `internal/payments`):**
   - Public Protobuf contracts live at top level under `ordering/{commands,events,queries}` and `payments/{commands,events}`.
   - Private domain logic (`domain/`), persistence (`infra/persistence/`), read models (`infra/queries/`), transport wiring (`infra/messaging/`), and ALL boundary translations (`infra/acl/`) live strictly inside each module under `internal/`.
   - Neither module imports internal packages of the other (`TestModuleIsolationBoundaries` enforces this statically via `go/parser`).
2. **Cohesive per-module ACLs (`internal/<module>/infra/acl/`):**
   - Translates public command Protobufs into domain commands (`place_order_acl.go`, `confirm_order_acl.go`, `cancel_order_acl.go`, `process_payment_acl.go`).
   - Serializes internal domain facts into public Protobuf integration events (`order_events.go`, `payment_events.go`).
   - Decodes foreign integration events into native commands (`ordering/infra/acl/payment_events.go`, `payments/infra/acl/order_events.go`).
3. **Dual-append transactional outbox & async read-model projection:**
   - [`NewOrderAdapter`](internal/ordering/infra/persistence/outbox_adapter.go) commits folded `Order` state alongside both the internal domain event (`ordering.domain.events`) and the ACL-mapped Protobuf integration event (`ordering.events.v1`) under one atomic lock.
   - [`SummaryProjector`](internal/ordering/infra/queries/summary_projector.go) subscribes to `ordering.domain.events` on the shared Watermill [`Router`](internal/messaging/router.go) to maintain `SummaryStore` asynchronously for [`GetOrderSummaryHandler`](internal/ordering/infra/queries/get_order_summary_handler.go).
4. **Cross-module choreography + unified DLQ (`eventsalsa.poison`):**
   - `ordering` -> `OrderPlaced` -> `payments` `ProcessPayment` -> `PaymentCaptured` or `PaymentFailed` -> `ordering` `ConfirmOrder` or `CancelOrder`.
   - `Router` mounts `PoisonQueueWithFilter`, `Retry.ShouldRetry` (skipping `command.IsRejected` and `messaging.IsPermanent`), and `Recoverer`.

## Running

```bash
cd cqrs/examples
go test -race -count=1 ./without-event-sourcing/iteration-4/...
go run ./without-event-sourcing/iteration-4
```
