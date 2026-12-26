# Payments Domain

Behavioral rules for the Payments bounded context (`specs/payments/payments.choreo`).

## Aggregate Rules (`Payment`)

1. Each order has at most one payment stream keyed by `order_id` (`payment_id` is `"pay-" + order_id`).
2. `CollectPayment` rejects already-processed streams (`ErrAlreadyProcessed`), blank `customer_id` (`ErrEmptyCustomerID`), and non-positive `amount_cents` (`ErrInvalidAmount`).
3. Payments for customer `"cust-declined"` emit `PaymentDeclined` with reason `"card declined"` and move the stream to `DECLINED`.
4. All other valid payment attempts emit `PaymentCaptured` for the full requested `amount_cents` and move the stream to `CAPTURED`.

## Policies & Contracts

1. `CollectionPolicy` reacts to `ordering.integration.order_placed.v1` and dispatches `CollectPayment` when `order_id` is non-empty and `total_cents` is positive.
2. `PaymentCaptured` and `PaymentDeclined` are published as versioned Protobuf integration contracts (`payments.integration.payment_captured.v1` and `payments.integration.payment_declined.v1`).
