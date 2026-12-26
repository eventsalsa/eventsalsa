# Ordering Domain

Behavioral rules for the Ordering bounded context (`specs/ordering/ordering.choreo`).

## Aggregate Rules (`Order`)

1. An order stream starts uncreated (`Status == ""`) and initializes in `DRAFT` when `CreateOrder` emits `OrderCreated`.
2. `CreateOrder` requires a non-blank `customer_id` and rejects already-created orders (`ErrAlreadyCreated`, `ErrEmptyCustomerID`).
3. `AddOrderItem` is permitted only while an order is in `DRAFT`; it rejects uncreated, placed, confirmed, fulfillment-requested, and canceled orders, requires a non-blank `sku`, and requires positive `unit_cents` and `quantity`.
4. `PlaceOrder` is permitted only while an order is in `DRAFT` with at least one item and a positive total (`item_count > 0` and `total_cents > 0`), transitioning the order to `PLACED` and emitting `OrderPlaced`.
5. `ConfirmOrder` is permitted only while an order is in `PLACED`; it requires a positive `paid_amount_cents` that is at least `total_cents`, transitioning the order to `CONFIRMED` and emitting `OrderConfirmed`.
6. `CancelOrder` is permitted only while an order is in `PLACED`; it requires a non-blank `reason`, transitioning the order to `CANCELED` and emitting `OrderCanceled`.
7. `RequestFulfillment` is permitted only while an order is in `CONFIRMED`; it requires a non-blank `carrier`, transitioning the order to `FULFILLMENT_REQUESTED` and emitting `FulfillmentRequested`.

## Policies & Contracts

1. `PaymentPolicy` reacts to `payments.integration.payment_captured.v1` by dispatching `ConfirmOrder` with the captured amount, and to `payments.integration.payment_declined.v1` by dispatching `CancelOrder` with the decline reason (defaulting to `"payment declined"` when blank).
2. `FulfillmentPolicy` reacts to internal `OrderConfirmed` events by dispatching `RequestFulfillment` with carrier `"express-courier"`.
3. `OrderPlaced`, `OrderConfirmed`, `OrderCanceled`, and `FulfillmentRequested` are published as versioned Protobuf integration contracts; `OrderCreated` and `OrderItemAdded` stay private to Ordering.

## Read Model Freshness (`order_summaries`)

1. `order_summaries` is maintained **inline** inside the Order write transaction (read-your-writes consistency).
2. `GetOrderSummary` reads `ordering.order_summaries` joined with `ordering.customers` and formats `display_total` from `total_cents`.
