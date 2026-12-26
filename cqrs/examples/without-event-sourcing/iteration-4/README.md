# Iteration 4: Modular PostgreSQL CQRS (Ordering + Payments) With Watermill Outbox

Extends [`iteration-3`](../iteration-3/) into a two-module (`ordering` and `payments`) PostgreSQL application communicating over [Watermill](https://watermill.io/) (`watermill-sql/v4` + `forwarder`) with schema-isolated outbox tables, pure domain policies, topic-per-event routing, and direct SQL queries.

## Architecture

- **`cmd/app/` & `bootstrap/`:** Idiomatic Go entrypoint (`cmd/app/main.go`) paired with modular runtime composition (`bootstrap/app.go`, `cqrs.go`, `messaging.go`, `bootstrap_test.go`).
- **`protos/`:** Contains `.proto` schema definitions only under `ordering/{commands,events,queries}` and `payments/{commands,events}`. `go generate` compiles them directly into `internal/{ordering,payments}/public/`.
- **`internal/ordering/` & `internal/payments/`:** Vertical bounded-context modules with no horizontal `internal/messaging` package and no boilerplate `internal/application` layer (like `iteration-3`):
  - `public/`: Generated `*.pb.go` contracts (`--go_opt=module=...`) with owning `generate.go` directives and exported `OrderSummary` status constants in `public/queries/status.go`.
  - `domain/`: Pure `Decider` logic (`Order`, `Payment`), versioned `domain/events/v1/<event>.go` structs, and pure stateless policies (`PaymentPolicy`, `FulfillmentPolicy`, `CollectionPolicy`) with zero database/broker/Protobuf/CQRS imports.
  - `infra/cqrs/`: Sync command/query adapters — one file per Protobuf command (`PlaceOrder`, `ConfirmOrder`, `CancelOrder`, `RequestFulfillment`, `CollectPayment`) plus `GetOrderSummaryHandler` querying `ordering.orders` JOIN `ordering.customers` directly in PostgreSQL.
  - `infra/persistence/`: Module schema DDL (`ordering.*` and `payments.*` including SQL-owned `BYTEA` `outbox_messages` + `outbox_offsets`, `InitializeSchema: false`, `QueryExecModeExec`-safe `TextMetadataSchema`), and transactional `pgx` state repositories accepting an injected `OutboxWriter`.
  - `infra/subscribers/`: Async Watermill adapters — one file per subscribed event topic, decoding and validating the concrete wire contract, restoring `cqrs.Observability` from canonical `eventsalsa.dev/cqrs/messaging` headers (`MetaTraceID`, `MetaEventID`, empty `CommandID`), asking the module's domain policy for the follow-up command, and forwarding to `dispatch`.
  - `infra/messaging/`: Topic-per-event `event_encoder.go` (stamping canonical `eventsalsa.dev/cqrs/messaging` `Envelope` headers), `OutboxWriter` (`watermill-sql/v4` `TxFromPgx` + `forwarder.NewPublisher`), and `routes.go` mounting `forwarder.NewForwarder` alongside per-handler middleware subscribers (keeping poison/retry off forwarders).

## Flow

1. Client dispatches `PlaceOrder` onto Ordering's `command.Bus`.
2. `ordering.OrderRepository` saves `ordering.orders` and inserts `OrderPlaced` onto integration topic `ordering.integration.order_placed.v1` inside `ordering.outbox_messages` in the same PostgreSQL transaction.
3. Watermill's SQL forwarder relays `ordering.integration.order_placed.v1` -> Payments' `OrderPlacedSubscriber` -> `domain.CollectionPolicy` -> `CollectPayment`, writing `PaymentCaptured` or `PaymentDeclined` to `payments.outbox_messages`.
4. Watermill's SQL forwarder relays `payments.integration.payment_captured.v1` / `payments.integration.payment_declined.v1` -> Ordering's `PaymentCapturedSubscriber` / `PaymentDeclinedSubscriber` -> `domain.PaymentPolicy` -> `ConfirmOrder{OrderID, PaidAmountCents}` (verified atomically inside `DecideConfirmOrder`) or `CancelOrder`.
5. `OrderConfirmed` on `ordering.internal.order_confirmed` triggers `OrderConfirmedSubscriber` -> `domain.FulfillmentPolicy` -> `RequestFulfillment`, advancing the order to `FULFILLMENT_REQUESTED`.

## Running

```bash
cd cqrs/examples

# Unit tests & module boundary checks (PostgreSQL not required)
go test -race -count=1 ./without-event-sourcing/iteration-4/...

# Full PostgreSQL end-to-end run
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run ./without-event-sourcing/iteration-4/cmd/app
```
