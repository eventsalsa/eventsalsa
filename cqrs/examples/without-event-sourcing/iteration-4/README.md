# Iteration 4: Modular PostgreSQL CQRS (Ordering + Payments) With Watermill Outbox

Extends [`iteration-3`](../iteration-3/) into a two-module (`ordering` and `payments`) PostgreSQL application communicating over [Watermill](https://watermill.io/) (`watermill-sql/v4` + `forwarder`) with dedicated schema-isolated outbox tables, pure domain policies, topic-per-event routing, and direct SQL queries.

## Architecture

- **`protos/`:** Contains `.proto` schema definitions only under `ordering/{commands,events,queries}` and `payments/{commands,events}`. `go generate` compiles them directly into `internal/{ordering,payments}/public/`.
- **`internal/ordering/` & `internal/payments/`:** Vertical bounded-context modules with no horizontal shared `internal/messaging` package:
  - `public/`: Generated `*.pb.go` contracts (`--go_opt=module=...`).
  - `domain/`: Pure `Decider` logic (`Order`, `Payment`) and pure policies (`PaymentPolicy`, `FulfillmentPolicy`, `CollectionPolicy`) with zero database/broker/Protobuf imports.
  - `application/policies/`: Single-purpose application policy handlers (`ConfirmOnPaymentCaptured`, `CancelOnPaymentDeclined`, `RequestFulfillmentOnConfirmation`, `CollectOnOrderPlaced`) orchestrating domain policy decisions and dispatching native module commands on `command.Bus`.
  - `infra/cqrs/`: Separate command handler files per Protobuf contract plus `GetOrderSummaryHandler` querying `ordering.orders` JOIN `ordering.customers` directly in PostgreSQL.
  - `infra/persistence/`: Module schema DDL (`ordering.*` and `payments.*`), transactional `pgx` state repositories writing outbox rows via `watermill-sql/v4` `TxFromPgx` + `forwarder.NewPublisher` inside the same `pgx.Tx`, and topic-per-event `event_encoder.go`.
  - `infra/subscribers/`: One thin typed decoder file per subscribed event topic, validating wire contracts and restoring `cqrs.Observability` headers (`TraceID`, `CausationID = event_id`, empty `CommandID`) before calling `func(context.Context, domain.<Event>) error`.
  - `infra/messaging/routes.go`: Attaches each module's `forwarder.NewForwarder` (`*.outbox_messages` + `*.outbox_offsets`) and single-event subscribers onto the shared Watermill `Router`.

## Flow

1. Client dispatches `PlaceOrder` onto Ordering's `command.Bus`.
2. `ordering.OrderRepository` saves `ordering.orders` and inserts `OrderPlaced` onto dedicated internal JSON topic `ordering.domain.order_placed` and dedicated public Protobuf topic `ordering.order_placed.v1` inside `ordering.outbox_messages` in the same PostgreSQL transaction.
3. Watermill's SQL forwarder relays `ordering.order_placed.v1` -> Payments' `OrderPlacedSubscriber` -> `CollectOnOrderPlaced` (`domain.CollectionPolicy`) -> `CollectPayment`, writing `PaymentCaptured` or `PaymentDeclined` to `payments.outbox_messages`.
4. Watermill's SQL forwarder relays `payments.payment_captured.v1` / `payments.payment_declined.v1` -> Ordering's `PaymentCapturedSubscriber` / `PaymentDeclinedSubscriber` -> `ConfirmOnPaymentCaptured` / `CancelOnPaymentDeclined` (`domain.PaymentPolicy`) -> `ConfirmOrder` or `CancelOrder`.
5. `OrderConfirmed` on `ordering.domain.order_confirmed` triggers `RequestFulfillmentOnConfirmation` (`domain.FulfillmentPolicy`) -> `RequestFulfillment`, advancing the order to `FULFILLMENT_REQUESTED`.

## Running

```bash
cd cqrs/examples

# Unit tests & module boundary checks (PostgreSQL not required)
go test -race -count=1 ./without-event-sourcing/iteration-4/...

# Full PostgreSQL end-to-end run
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run ./without-event-sourcing/iteration-4
```
