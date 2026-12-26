# Iteration 5: Modular PostgreSQL Event Sourcing (`store` + `snapshot` + `consumer` + Watermill)

Extends [`iteration-4`](../iteration-4/) into two schema-isolated event-sourced bounded contexts (`ordering` and `payments`) running on PostgreSQL with outbox-free `eventsalsa/consumer` relays, compacted snapshots (`eventsalsa/snapshot`), pure domain policies, topic-per-event Watermill routing, and direct SQL read views.

## Architecture

- **`cmd/app/` & `bootstrap/`:** Idiomatic Go entrypoint (`cmd/app/main.go`, using `daemon.WaitReady(ctx)`) paired with modular runtime composition (`bootstrap/app.go`, `cqrs.go`, `messaging.go`, `consumers.go`, `bootstrap_test.go`).
- **`protos/`:** Contains `.proto` contracts only under `ordering/{commands,events,queries}` and `payments/{commands,events}`. `go generate` compiles them directly into `internal/{ordering,payments}/public/`.
- **`internal/ordering/` & `internal/payments/`:** Vertical modules sharing zero `internal/messaging` or boilerplate `internal/application` layers:
  - `public/`: Generated `*.pb.go` contracts (`--go_opt=module=...`) with owning `generate.go` directives, exported `OrderSummary` status constants in `public/queries/status.go`, and immutable integration topic constants in `public/events/topics.go`.
  - `domain/`: Pure `Decider`s (`Order`, `Payment`), pure stateless policies (`PaymentPolicy`, `FulfillmentPolicy`, `CollectionPolicy`), and pure `events/` structs for `eventmap-gen` (zero `store`, `snapshot`, `consumer`, Watermill, `pgx`, Protobuf, or `cqrs/command` imports).
  - `infra/cqrs/`: Split command adapters (one file per Protobuf command) plus `GetOrderSummaryHandler` querying `ordering.order_summaries` JOIN `ordering.customers`.
  - `infra/persistence/`: Schema-isolated DDL (`ordering.*` and `payments.*` for `events`, `stream_heads`, `snapshots`, `consumer_instances`, `consumer_assignments`, `consumer_checkpoints`, `order_summaries`), `eventmap-gen` codecs, `NewOrderAdapter` (`EveryNEvents(3)`, `Gzip`, `Version` check, accepting injected inline projections), and `NewPaymentAdapter`.
  - `infra/projections/`: Read-model projections (`OrderSummaryProjection` in Ordering, maintaining `ordering.order_summaries` inline inside the write transaction).
  - `infra/reactors/`: Outbox-free `EventRelay` (`consumer.Reactor` with `OnEventTypes`, `WithStartFromHead`, `WithMaxRetries(3)`, `NewPoisonHandler` -> `eventsalsa.poison`) and `event_encoder.go` translating settled `store.PersistedEvent` rows via `persistence.FromESEvent` onto `.internal.` and `.integration.*.v1` topics with canonical `eventsalsa.dev/cqrs/messaging` `Envelope` headers, hosted by consumer daemons wired in `bootstrap/consumers.go` with `consumer.WithLeaderStrategy(consumer.LeaderStrategyAdvisory)`.
  - `infra/subscribers/`: Async Watermill handlers decoding one topic/event per file, restoring `cqrs.Observability` from canonical `eventsalsa.dev/cqrs/messaging` headers (`MetaTraceID`, `MetaEventID`, empty `CommandID`), invoking the pure domain policy, and dispatching onto `*command.Bus`.
  - `infra/messaging/`: Watermill route registration (`RegisterRoutes`) mounting each bounded context's typed subscribers onto the shared router.

## Flow

1. Client dispatches `CreateOrder` -> `AddOrderItem` x2 (triggers `ordering.snapshots` at `v3`) -> `PlaceOrder` (`v4`, freezes draft items and appends `events.OrderPlaced`).
2. Ordering's `consumer.Daemon` relays settled `events.OrderPlaced` onto `ordering.integration.order_placed.v1` (`OrderCreated` and `OrderItemAdded` stay private).
3. Payments' Watermill subscriber runs `CollectionPolicy` -> dispatches `CollectPayment` -> persists `events.PaymentCaptured` or `events.PaymentDeclined` into `payments.events`.
4. Payments' `consumer.Daemon` relays onto `payments.integration.payment_captured.v1` or `payments.integration.payment_declined.v1`.
5. Ordering's subscribers run `PaymentPolicy` -> `ConfirmOrder{OrderID, PaidAmountCents}` (`v5`, checking coverage atomically) or `CancelOrder`.
6. Ordering's `EventRelay` forwards `events.OrderConfirmed` onto `ordering.internal.order_confirmed` -> `FulfillmentPolicy` -> `RequestFulfillment` (`v6`, triggers second `EveryNEvents(3)` snapshot) -> `FULFILLMENT_REQUESTED`.

## Running

```bash
cd cqrs/examples

# Pure Decider, encoder, relay, subscriber, and boundary tests (PostgreSQL not required)
go test -race -count=1 ./with-event-sourcing/iteration-5/...

# Full PostgreSQL end-to-end run
DATABASE_URL="postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" \
  go run ./with-event-sourcing/iteration-5/cmd/app
```
