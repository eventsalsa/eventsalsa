# Iteration 4 — Transactional Outbox Dual-Append & Inbound/Outbound ACLs with Watermill

In Iteration 4 of `without-event-sourcing`, commands still execute **synchronously** through `command.Bus`, while integration with **ThreeDotsLabs Watermill** demonstrates both messaging boundaries around a state-based repository:

1. **Transactional Outbox Dual-Append ([`internal/infra/persistence/outbox_adapter.go`](./internal/infra/persistence/outbox_adapter.go)):**
   - Because state-based persistence folds events and stores only current rows, `NewOutboxOrderAdapter` uses `persistence.NewAdapter` to save `domain.Order` AND atomically insert **two outbox rows** inside the same DB boundary:
     - the internal domain event (published to `orders.domain.events` for async in-BC handling), and
     - the mapped public integration Protobuf event (`events/order_placed.proto`, `events/order_canceled.proto`, mapped via [`acl/integration_outbound.go`](./internal/infra/acl/integration_outbound.go)) published to `orders.integration.events.v1`.
2. **Outbound Relay & Single Shared Router ([`internal/infra/messaging/`](./internal/infra/messaging/)):**
   - [`outbox_forwarder.go`](./internal/infra/messaging/outbox_forwarder.go) drains pending outbox rows onto Watermill topics (mirroring Watermill Forwarder).
   - [`router.go`](./internal/infra/messaging/router.go) creates **one shared `*message.Router`** with `PoisonQueueWithFilter` + `Retry.ShouldRetry` (`orders.poison`), hosting both:
     - [`domain_audit_handler.go`](./internal/infra/messaging/domain_audit_handler.go) (async in-BC consumption on `orders.domain.events`), and
     - [`payments_inbound_handler.go`](./internal/infra/messaging/payments_inbound_handler.go) (Inbound ACL in [`acl/integration_inbound_payments.go`](./internal/infra/acl/integration_inbound_payments.go) translating foreign `payments.PaymentFailed` Protos on `payments.integration.events.v1` into native `CancelOrder` commands on `command.Bus`).

## Run

```bash
go run ./without-event-sourcing/iteration-4
go test -race -count=1 ./without-event-sourcing/iteration-4/...
```
