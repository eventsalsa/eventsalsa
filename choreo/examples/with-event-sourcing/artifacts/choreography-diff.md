## Choreography Diff Summary

**Comparison:** `main` -> `refactor/choreo-policies-direct`

- **Nodes:** +57 added / -68 removed / ~31 changed / 0 unchanged
- **Edges:** +57 added / -68 removed
- **Contracts:** 56 changed (28 removed)
- **Touched flows:** 11 of 11

### Touched Flows

| Flow | Context | Status | Outcome | + / - / ~ |
| :--- | :--- | :--- | :--- | :--- |
| `AddOrderItem (agent-assisted-order)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `CreateOrder (agent-assisted-order)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `PlaceOrder (agent-assisted-order)` | `ordering` | **changed** | `succeeded` | +21 / -25 / ~3 |
| `AddOrderItem (declined-payment)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `CreateOrder (declined-payment)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `PlaceOrder (declined-payment)` | `ordering` | **changed** | `succeeded` | +15 / -18 / ~3 |
| `CreateOrder (empty-order-rejected)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `PlaceOrder (empty-order-rejected)` | `ordering` | **changed** | `rejected` | +0 / -0 / ~1 |
| `AddOrderItem (happy-order)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `CreateOrder (happy-order)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `PlaceOrder (happy-order)` | `ordering` | **changed** | `succeeded` | +21 / -25 / ~3 |

### Contract & Node Changes

- **Changed** `ordering` command `AddOrderItem`: `metadata`: `{"commandId":"c6b4e8d7-83bd-49b4-8e57-af359fb9f48e"}` -> `{"commandId":"18f51985-52a6-40ef-9bb0-41856c50024a"}`
- **Changed** `ordering` event `OrderItemAdded`: `metadata`: `{"eventVersion":1,"streamID":"ord-5e3c6bb7","streamType":"Order","streamVersion":2}` -> `{"eventVersion":1,"streamID":"ord-44f07aa7","streamType":"Order","streamVersion":2}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderItemAdded","streamID":"ord-5e3c6bb7","streamType":"Order"}` -> `{"eventType":"OrderItemAdded","streamID":"ord-44f07aa7","streamType":"Order"}`
- **Changed** `ordering` command `AddOrderItem`: `metadata`: `{"commandId":"ce829ef1-eca1-483a-8744-b9d00825cd73"}` -> `{"commandId":"3213e0af-abec-4696-9965-541442c92578"}`
- **Changed** `ordering` event `OrderItemAdded`: `metadata`: `{"eventVersion":1,"streamID":"ord-bda7422f","streamType":"Order","streamVersion":2}` -> `{"eventVersion":1,"streamID":"ord-68b64b42","streamType":"Order","streamVersion":2}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderItemAdded","streamID":"ord-bda7422f","streamType":"Order"}` -> `{"eventType":"OrderItemAdded","streamID":"ord-68b64b42","streamType":"Order"}`
- **Changed** `ordering` command `AddOrderItem`: `metadata`: `{"commandId":"7461a2cb-2ec0-4dbf-94d3-2ce908219bb4"}` -> `{"commandId":"995758da-234f-49d1-9e8b-bc7a69970a18"}`
- **Changed** `ordering` event `OrderItemAdded`: `metadata`: `{"eventVersion":1,"streamID":"ord-9b5a53b0","streamType":"Order","streamVersion":2}` -> `{"eventVersion":1,"streamID":"ord-f6922b03","streamType":"Order","streamVersion":2}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderItemAdded","streamID":"ord-9b5a53b0","streamType":"Order"}` -> `{"eventType":"OrderItemAdded","streamID":"ord-f6922b03","streamType":"Order"}`
- **Changed** `ordering` command `CreateOrder`: `metadata`: `{"commandId":"d2529f2e-aa23-4448-9d09-5278c93db179"}` -> `{"commandId":"47f93321-d67a-429e-a826-df9fa4dbf6b6"}`
- **Changed** `ordering` event `OrderCreated`: `metadata`: `{"eventVersion":1,"streamID":"ord-5e3c6bb7","streamType":"Order","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-44f07aa7","streamType":"Order","streamVersion":1}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderCreated","streamID":"ord-5e3c6bb7","streamType":"Order"}` -> `{"eventType":"OrderCreated","streamID":"ord-44f07aa7","streamType":"Order"}`
- **Changed** `ordering` command `CreateOrder`: `metadata`: `{"commandId":"24d35ce5-f8d8-409e-a40d-54177f8ff4d3"}` -> `{"commandId":"8f1fba79-b208-4f9f-a004-f275008719b1"}`
- **Changed** `ordering` event `OrderCreated`: `metadata`: `{"eventVersion":1,"streamID":"ord-bda7422f","streamType":"Order","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-68b64b42","streamType":"Order","streamVersion":1}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderCreated","streamID":"ord-bda7422f","streamType":"Order"}` -> `{"eventType":"OrderCreated","streamID":"ord-68b64b42","streamType":"Order"}`
- **Changed** `ordering` command `CreateOrder`: `metadata`: `{"commandId":"08a7d821-1185-48d5-9851-20095ef5afa0"}` -> `{"commandId":"38c4d198-40a4-4566-8896-4a03a02fd573"}`
- **Changed** `ordering` event `OrderCreated`: `metadata`: `{"eventVersion":1,"streamID":"ord-3d57dbd9","streamType":"Order","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-9f63ab00","streamType":"Order","streamVersion":1}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderCreated","streamID":"ord-3d57dbd9","streamType":"Order"}` -> `{"eventType":"OrderCreated","streamID":"ord-9f63ab00","streamType":"Order"}`
- **Changed** `ordering` command `CreateOrder`: `metadata`: `{"commandId":"7956ca03-9ecc-4a57-a0b7-17c6be894179"}` -> `{"commandId":"4c9525b2-118c-41c1-8095-c5a5646b22a6"}`
- **Changed** `ordering` event `OrderCreated`: `metadata`: `{"eventVersion":1,"streamID":"ord-9b5a53b0","streamType":"Order","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-f6922b03","streamType":"Order","streamVersion":1}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderCreated","streamID":"ord-9b5a53b0","streamType":"Order"}` -> `{"eventType":"OrderCreated","streamID":"ord-f6922b03","streamType":"Order"}`
- **Changed** `ordering` command `PlaceOrder`: `metadata`: `{"commandId":"93d177b3-147c-4658-93eb-515ad887d7f5"}` -> `{"commandId":"286ab5d9-bd0c-449a-8f26-c936502c6017"}`
- **Changed** `ordering` event `OrderPlaced`: `metadata`: `{"eventVersion":1,"streamID":"ord-5e3c6bb7","streamType":"Order","streamVersion":3}` -> `{"eventVersion":1,"streamID":"ord-44f07aa7","streamType":"Order","streamVersion":3}`
- **Added** `ordering` boundary `OrderPlaced Outbound ACL` (`ordering.integration.order_placed.v1`)
- **Added** `ordering` boundary `OrderPlaced v1` (`ordering.integration.order_placed.v1`)
- **Added** `payments` boundary `OrderPlaced Inbound ACL` (`ordering.integration.order_placed.v1`)
- **Added** `payments` boundary `PaymentCaptured Outbound ACL` (`payments.integration.payment_captured.v1`)
- **Added** `payments` boundary `PaymentCaptured v1` (`payments.integration.payment_captured.v1`)
- **Added** `ordering` boundary `PaymentCaptured Inbound ACL` (`payments.integration.payment_captured.v1`)
- **Added** `ordering` boundary `OrderConfirmed Outbound ACL` (`ordering.integration.order_confirmed.v1`)
- **Added** `ordering` boundary `OrderConfirmed v1` (`ordering.integration.order_confirmed.v1`)
- **Added** `ordering` boundary `FulfillmentRequested Outbound ACL` (`ordering.integration.fulfillment_requested.v1`)
- **Added** `ordering` boundary `FulfillmentRequested v1` (`ordering.integration.fulfillment_requested.v1`)
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderPlaced","streamID":"ord-5e3c6bb7","streamType":"Order"}` -> `{"eventType":"OrderPlaced","streamID":"ord-44f07aa7","streamType":"Order"}`
- **Removed** `ordering` boundary `OrderPlaced Outbound ACL` (`ordering.integration.order_placed.v1`)
- **Removed** `ordering` boundary `OrderPlaced v1` (`ordering.integration.order_placed.v1`)
- **Removed** `payments` boundary `OrderPlaced Inbound ACL` (`ordering.integration.order_placed.v1`)
- **Removed** `payments` boundary `PaymentCaptured Outbound ACL` (`payments.integration.payment_captured.v1`)
- **Removed** `payments` boundary `PaymentCaptured v1` (`payments.integration.payment_captured.v1`)
- **Removed** `ordering` boundary `PaymentCaptured Inbound ACL` (`payments.integration.payment_captured.v1`)
- **Removed** `ordering` boundary `OrderConfirmed Outbound ACL` (`ordering.integration.order_confirmed.v1`)
- **Removed** `ordering` boundary `OrderConfirmed v1` (`ordering.integration.order_confirmed.v1`)
- **Removed** `ordering` boundary `FulfillmentRequested Outbound ACL` (`ordering.integration.fulfillment_requested.v1`)
- **Removed** `ordering` boundary `FulfillmentRequested v1` (`ordering.integration.fulfillment_requested.v1`)
- **Changed** `ordering` command `PlaceOrder`: `metadata`: `{"commandId":"1131d953-a085-44ec-a591-16438af7ad58"}` -> `{"commandId":"5d88e7c6-f7f9-4132-8d3d-8b02183b7811"}`
- **Changed** `ordering` event `OrderPlaced`: `metadata`: `{"eventVersion":1,"streamID":"ord-bda7422f","streamType":"Order","streamVersion":3}` -> `{"eventVersion":1,"streamID":"ord-68b64b42","streamType":"Order","streamVersion":3}`
- **Added** `ordering` boundary `OrderPlaced Outbound ACL` (`ordering.integration.order_placed.v1`)
- **Added** `ordering` boundary `OrderPlaced v1` (`ordering.integration.order_placed.v1`)
- **Added** `payments` boundary `OrderPlaced Inbound ACL` (`ordering.integration.order_placed.v1`)
- **Added** `payments` boundary `PaymentDeclined Outbound ACL` (`payments.integration.payment_declined.v1`)
- **Added** `payments` boundary `PaymentDeclined v1` (`payments.integration.payment_declined.v1`)
- **Added** `ordering` boundary `PaymentDeclined Inbound ACL` (`payments.integration.payment_declined.v1`)
- **Added** `ordering` boundary `OrderCanceled Outbound ACL` (`ordering.integration.order_canceled.v1`)
- **Added** `ordering` boundary `OrderCanceled v1` (`ordering.integration.order_canceled.v1`)
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderPlaced","streamID":"ord-bda7422f","streamType":"Order"}` -> `{"eventType":"OrderPlaced","streamID":"ord-68b64b42","streamType":"Order"}`
- **Removed** `ordering` boundary `OrderPlaced Outbound ACL` (`ordering.integration.order_placed.v1`)
- **Removed** `ordering` boundary `OrderPlaced v1` (`ordering.integration.order_placed.v1`)
- **Removed** `payments` boundary `OrderPlaced Inbound ACL` (`ordering.integration.order_placed.v1`)
- **Removed** `payments` boundary `PaymentDeclined Outbound ACL` (`payments.integration.payment_declined.v1`)
- **Removed** `payments` boundary `PaymentDeclined v1` (`payments.integration.payment_declined.v1`)
- **Removed** `ordering` boundary `PaymentDeclined Inbound ACL` (`payments.integration.payment_declined.v1`)
- **Removed** `ordering` boundary `OrderCanceled Outbound ACL` (`ordering.integration.order_canceled.v1`)
- **Removed** `ordering` boundary `OrderCanceled v1` (`ordering.integration.order_canceled.v1`)
- **Changed** `ordering` command `PlaceOrder`: `metadata`: `{"commandId":"ba9116c3-a0a7-4ce8-ae1e-2e31cb18b0fa"}` -> `{"commandId":"524b55ae-06bd-42be-b07f-cf546958c01a"}`
- **Changed** `ordering` command `PlaceOrder`: `metadata`: `{"commandId":"c093c8f3-82e6-4c0d-9e45-4deb253eabff"}` -> `{"commandId":"7e9c5ebd-c405-4abb-b033-8b6a45ef492c"}`
- **Changed** `ordering` event `OrderPlaced`: `metadata`: `{"eventVersion":1,"streamID":"ord-9b5a53b0","streamType":"Order","streamVersion":3}` -> `{"eventVersion":1,"streamID":"ord-f6922b03","streamType":"Order","streamVersion":3}`
- **Added** `ordering` boundary `OrderPlaced Outbound ACL` (`ordering.integration.order_placed.v1`)
- **Added** `ordering` boundary `OrderPlaced v1` (`ordering.integration.order_placed.v1`)
- **Added** `payments` boundary `OrderPlaced Inbound ACL` (`ordering.integration.order_placed.v1`)
- **Added** `payments` boundary `PaymentCaptured Outbound ACL` (`payments.integration.payment_captured.v1`)
- **Added** `payments` boundary `PaymentCaptured v1` (`payments.integration.payment_captured.v1`)
- **Added** `ordering` boundary `PaymentCaptured Inbound ACL` (`payments.integration.payment_captured.v1`)
- **Added** `ordering` boundary `OrderConfirmed Outbound ACL` (`ordering.integration.order_confirmed.v1`)
- **Added** `ordering` boundary `OrderConfirmed v1` (`ordering.integration.order_confirmed.v1`)
- **Added** `ordering` boundary `FulfillmentRequested Outbound ACL` (`ordering.integration.fulfillment_requested.v1`)
- **Added** `ordering` boundary `FulfillmentRequested v1` (`ordering.integration.fulfillment_requested.v1`)
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderPlaced","streamID":"ord-9b5a53b0","streamType":"Order"}` -> `{"eventType":"OrderPlaced","streamID":"ord-f6922b03","streamType":"Order"}`
- **Removed** `ordering` boundary `OrderPlaced Outbound ACL` (`ordering.integration.order_placed.v1`)
- **Removed** `ordering` boundary `OrderPlaced v1` (`ordering.integration.order_placed.v1`)
- **Removed** `payments` boundary `OrderPlaced Inbound ACL` (`ordering.integration.order_placed.v1`)
- **Removed** `payments` boundary `PaymentCaptured Outbound ACL` (`payments.integration.payment_captured.v1`)
- **Removed** `payments` boundary `PaymentCaptured v1` (`payments.integration.payment_captured.v1`)
- **Removed** `ordering` boundary `PaymentCaptured Inbound ACL` (`payments.integration.payment_captured.v1`)
- **Removed** `ordering` boundary `OrderConfirmed Outbound ACL` (`ordering.integration.order_confirmed.v1`)
- **Removed** `ordering` boundary `OrderConfirmed v1` (`ordering.integration.order_confirmed.v1`)
- **Removed** `ordering` boundary `FulfillmentRequested Outbound ACL` (`ordering.integration.fulfillment_requested.v1`)
- **Removed** `ordering` boundary `FulfillmentRequested v1` (`ordering.integration.fulfillment_requested.v1`)

### Diff Graph Preview

```mermaid
flowchart LR
    n1["ordering: AddOrderItem [~]"]
    n2["ordering: OrderItemAdded [~]"]
    n1 --> n2
    n3["ordering: ordering_order_summaries [~]"]
    n2 --> n3
    n4["ordering: AddOrderItem [~]"]
    n5["ordering: OrderItemAdded [~]"]
    n4 --> n5
    n6["ordering: ordering_order_summaries [~]"]
    n5 --> n6
    n7["ordering: AddOrderItem [~]"]
    n8["ordering: OrderItemAdded [~]"]
    n7 --> n8
    n9["ordering: ordering_order_summaries [~]"]
    n8 --> n9
    n10["ordering: CreateOrder [~]"]
    n11["ordering: OrderCreated [~]"]
    n10 --> n11
    n12["ordering: ordering_order_summaries [~]"]
    n11 --> n12
    n13["ordering: CreateOrder [~]"]
    n14["ordering: OrderCreated [~]"]
    n13 --> n14
    n15["ordering: ordering_order_summaries [~]"]
    n14 --> n15
    n16["ordering: CreateOrder [~]"]
    n17["ordering: OrderCreated [~]"]
    n16 --> n17
    n18["ordering: ordering_order_summaries [~]"]
    n17 --> n18
    n19["ordering: CreateOrder [~]"]
    n20["ordering: OrderCreated [~]"]
    n19 --> n20
    n21["ordering: ordering_order_summaries [~]"]
    n20 --> n21
    n22["ordering: PlaceOrder [~]"]
    n23["ordering: OrderPlaced [~]"]
    n22 --> n23
    n24["ordering: OrderPlaced Outbound ACL [+]"]
    n23 ==>|added| n24
    n25["ordering: ordering_order_summaries [~]"]
    n23 --> n25
    n26["ordering: ordering_event_relay [-]"]
    n23 -.->|removed| n26
    n27["ordering: OrderPlaced v1 [+]"]
    n24 ==>|added| n27
    n28["payments: OrderPlaced Inbound ACL [+]"]
    n27 ==>|added| n28
    n29["payments: CollectionPolicy [+]"]
    n28 ==>|added| n29
    n30["payments: CollectPayment [+]"]
    n29 ==>|added| n30
    n31["payments: PaymentCaptured [+]"]
    n30 ==>|added| n31
    n32["payments: PaymentCaptured Outbound ACL [+]"]
    n31 ==>|added| n32
    n33["payments: PaymentCaptured v1 [+]"]
    n32 ==>|added| n33
```
