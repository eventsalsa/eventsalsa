## Choreography Diff Summary

**Comparison:** `main` -> `feat/distinguish-projectors-reactors`

- **Nodes:** +68 added / -57 removed / ~31 changed / 0 unchanged
- **Edges:** +68 added / -57 removed
- **Contracts:** 56 changed (28 removed)
- **Touched flows:** 11 of 11

### Touched Flows

| Flow | Context | Status | Outcome | + / - / ~ |
| :--- | :--- | :--- | :--- | :--- |
| `AddOrderItem (agent-assisted-order)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `CreateOrder (agent-assisted-order)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `PlaceOrder (agent-assisted-order)` | `ordering` | **changed** | `succeeded` | +25 / -21 / ~3 |
| `AddOrderItem (declined-payment)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `CreateOrder (declined-payment)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `PlaceOrder (declined-payment)` | `ordering` | **changed** | `succeeded` | +18 / -15 / ~3 |
| `CreateOrder (empty-order-rejected)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `PlaceOrder (empty-order-rejected)` | `ordering` | **changed** | `rejected` | +0 / -0 / ~1 |
| `AddOrderItem (happy-order)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `CreateOrder (happy-order)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `PlaceOrder (happy-order)` | `ordering` | **changed** | `succeeded` | +25 / -21 / ~3 |

### Contract & Node Changes

- **Changed** `ordering` command `AddOrderItem`: `metadata`: `{"commandId":"6fb1ba22-5c40-45ec-8b2d-aeca579c3374"}` -> `{"commandId":"c6b4e8d7-83bd-49b4-8e57-af359fb9f48e"}`
- **Changed** `ordering` event `OrderItemAdded`: `metadata`: `{"eventVersion":1,"streamID":"ord-2222ec9e","streamType":"Order","streamVersion":2}` -> `{"eventVersion":1,"streamID":"ord-5e3c6bb7","streamType":"Order","streamVersion":2}`
- **Changed** `ordering` projection `ordering_order_summaries`: `delivery`: `` -> `inline`, `metadata`: `{"eventType":"OrderItemAdded","streamID":"ord-2222ec9e","streamType":"Order"}` -> `{"eventType":"OrderItemAdded","streamID":"ord-5e3c6bb7","streamType":"Order"}`
- **Changed** `ordering` command `AddOrderItem`: `metadata`: `{"commandId":"37ad08da-4fe5-4036-b838-2a154263c41f"}` -> `{"commandId":"ce829ef1-eca1-483a-8744-b9d00825cd73"}`
- **Changed** `ordering` event `OrderItemAdded`: `metadata`: `{"eventVersion":1,"streamID":"ord-e3519a75","streamType":"Order","streamVersion":2}` -> `{"eventVersion":1,"streamID":"ord-bda7422f","streamType":"Order","streamVersion":2}`
- **Changed** `ordering` projection `ordering_order_summaries`: `delivery`: `` -> `inline`, `metadata`: `{"eventType":"OrderItemAdded","streamID":"ord-e3519a75","streamType":"Order"}` -> `{"eventType":"OrderItemAdded","streamID":"ord-bda7422f","streamType":"Order"}`
- **Changed** `ordering` command `AddOrderItem`: `metadata`: `{"commandId":"2ba71f68-0163-4e5e-9aa5-c8dce8bc0edf"}` -> `{"commandId":"7461a2cb-2ec0-4dbf-94d3-2ce908219bb4"}`
- **Changed** `ordering` event `OrderItemAdded`: `metadata`: `{"eventVersion":1,"streamID":"ord-43960b84","streamType":"Order","streamVersion":2}` -> `{"eventVersion":1,"streamID":"ord-9b5a53b0","streamType":"Order","streamVersion":2}`
- **Changed** `ordering` projection `ordering_order_summaries`: `delivery`: `` -> `inline`, `metadata`: `{"eventType":"OrderItemAdded","streamID":"ord-43960b84","streamType":"Order"}` -> `{"eventType":"OrderItemAdded","streamID":"ord-9b5a53b0","streamType":"Order"}`
- **Changed** `ordering` command `CreateOrder`: `metadata`: `{"commandId":"803a42f8-8ee9-4da4-8870-fedf6067c6d7"}` -> `{"commandId":"d2529f2e-aa23-4448-9d09-5278c93db179"}`
- **Changed** `ordering` event `OrderCreated`: `metadata`: `{"eventVersion":1,"streamID":"ord-2222ec9e","streamType":"Order","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-5e3c6bb7","streamType":"Order","streamVersion":1}`
- **Changed** `ordering` projection `ordering_order_summaries`: `delivery`: `` -> `inline`, `metadata`: `{"eventType":"OrderCreated","streamID":"ord-2222ec9e","streamType":"Order"}` -> `{"eventType":"OrderCreated","streamID":"ord-5e3c6bb7","streamType":"Order"}`
- **Changed** `ordering` command `CreateOrder`: `metadata`: `{"commandId":"d7aa1999-50e8-48c8-9045-7a5bb4ff1f61"}` -> `{"commandId":"24d35ce5-f8d8-409e-a40d-54177f8ff4d3"}`
- **Changed** `ordering` event `OrderCreated`: `metadata`: `{"eventVersion":1,"streamID":"ord-e3519a75","streamType":"Order","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-bda7422f","streamType":"Order","streamVersion":1}`
- **Changed** `ordering` projection `ordering_order_summaries`: `delivery`: `` -> `inline`, `metadata`: `{"eventType":"OrderCreated","streamID":"ord-e3519a75","streamType":"Order"}` -> `{"eventType":"OrderCreated","streamID":"ord-bda7422f","streamType":"Order"}`
- **Changed** `ordering` command `CreateOrder`: `metadata`: `{"commandId":"12fa8b4f-7687-4b7f-8223-21041c7357f1"}` -> `{"commandId":"08a7d821-1185-48d5-9851-20095ef5afa0"}`
- **Changed** `ordering` event `OrderCreated`: `metadata`: `{"eventVersion":1,"streamID":"ord-422c097f","streamType":"Order","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-3d57dbd9","streamType":"Order","streamVersion":1}`
- **Changed** `ordering` projection `ordering_order_summaries`: `delivery`: `` -> `inline`, `metadata`: `{"eventType":"OrderCreated","streamID":"ord-422c097f","streamType":"Order"}` -> `{"eventType":"OrderCreated","streamID":"ord-3d57dbd9","streamType":"Order"}`
- **Changed** `ordering` command `CreateOrder`: `metadata`: `{"commandId":"51c1048b-47fa-4c5c-ab07-bdd1469d3171"}` -> `{"commandId":"7956ca03-9ecc-4a57-a0b7-17c6be894179"}`
- **Changed** `ordering` event `OrderCreated`: `metadata`: `{"eventVersion":1,"streamID":"ord-43960b84","streamType":"Order","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-9b5a53b0","streamType":"Order","streamVersion":1}`
- **Changed** `ordering` projection `ordering_order_summaries`: `delivery`: `` -> `inline`, `metadata`: `{"eventType":"OrderCreated","streamID":"ord-43960b84","streamType":"Order"}` -> `{"eventType":"OrderCreated","streamID":"ord-9b5a53b0","streamType":"Order"}`
- **Changed** `ordering` command `PlaceOrder`: `metadata`: `{"commandId":"4166dd00-e759-4162-a896-34cc824e2b0a"}` -> `{"commandId":"93d177b3-147c-4658-93eb-515ad887d7f5"}`
- **Changed** `ordering` event `OrderPlaced`: `metadata`: `{"eventVersion":1,"streamID":"ord-2222ec9e","streamType":"Order","streamVersion":3}` -> `{"eventVersion":1,"streamID":"ord-5e3c6bb7","streamType":"Order","streamVersion":3}`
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
- **Changed** `ordering` projection `ordering_order_summaries`: `delivery`: `` -> `inline`, `metadata`: `{"eventType":"OrderPlaced","streamID":"ord-2222ec9e","streamType":"Order"}` -> `{"eventType":"OrderPlaced","streamID":"ord-5e3c6bb7","streamType":"Order"}`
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
- **Changed** `ordering` command `PlaceOrder`: `metadata`: `{"commandId":"f9281901-1732-46f6-9ad9-071078af690a"}` -> `{"commandId":"1131d953-a085-44ec-a591-16438af7ad58"}`
- **Changed** `ordering` event `OrderPlaced`: `metadata`: `{"eventVersion":1,"streamID":"ord-e3519a75","streamType":"Order","streamVersion":3}` -> `{"eventVersion":1,"streamID":"ord-bda7422f","streamType":"Order","streamVersion":3}`
- **Removed** `ordering` boundary `OrderPlaced Outbound ACL` (`ordering.integration.order_placed.v1`)
- **Removed** `ordering` boundary `OrderPlaced v1` (`ordering.integration.order_placed.v1`)
- **Removed** `payments` boundary `OrderPlaced Inbound ACL` (`ordering.integration.order_placed.v1`)
- **Removed** `payments` boundary `PaymentDeclined Outbound ACL` (`payments.integration.payment_declined.v1`)
- **Removed** `payments` boundary `PaymentDeclined v1` (`payments.integration.payment_declined.v1`)
- **Removed** `ordering` boundary `PaymentDeclined Inbound ACL` (`payments.integration.payment_declined.v1`)
- **Removed** `ordering` boundary `OrderCanceled Outbound ACL` (`ordering.integration.order_canceled.v1`)
- **Removed** `ordering` boundary `OrderCanceled v1` (`ordering.integration.order_canceled.v1`)
- **Changed** `ordering` projection `ordering_order_summaries`: `delivery`: `` -> `inline`, `metadata`: `{"eventType":"OrderPlaced","streamID":"ord-e3519a75","streamType":"Order"}` -> `{"eventType":"OrderPlaced","streamID":"ord-bda7422f","streamType":"Order"}`
- **Added** `ordering` boundary `OrderPlaced Outbound ACL` (`ordering.integration.order_placed.v1`)
- **Added** `ordering` boundary `OrderPlaced v1` (`ordering.integration.order_placed.v1`)
- **Added** `payments` boundary `OrderPlaced Inbound ACL` (`ordering.integration.order_placed.v1`)
- **Added** `payments` boundary `PaymentDeclined Outbound ACL` (`payments.integration.payment_declined.v1`)
- **Added** `payments` boundary `PaymentDeclined v1` (`payments.integration.payment_declined.v1`)
- **Added** `ordering` boundary `PaymentDeclined Inbound ACL` (`payments.integration.payment_declined.v1`)
- **Added** `ordering` boundary `OrderCanceled Outbound ACL` (`ordering.integration.order_canceled.v1`)
- **Added** `ordering` boundary `OrderCanceled v1` (`ordering.integration.order_canceled.v1`)
- **Changed** `ordering` command `PlaceOrder`: `metadata`: `{"commandId":"fd0ff2b6-2da4-4a7e-9eb6-9c895817ed0f"}` -> `{"commandId":"ba9116c3-a0a7-4ce8-ae1e-2e31cb18b0fa"}`
- **Changed** `ordering` command `PlaceOrder`: `metadata`: `{"commandId":"ce336942-3ec8-44bf-9c1f-8cc7d80bbe9b"}` -> `{"commandId":"c093c8f3-82e6-4c0d-9e45-4deb253eabff"}`
- **Changed** `ordering` event `OrderPlaced`: `metadata`: `{"eventVersion":1,"streamID":"ord-43960b84","streamType":"Order","streamVersion":3}` -> `{"eventVersion":1,"streamID":"ord-9b5a53b0","streamType":"Order","streamVersion":3}`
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
- **Changed** `ordering` projection `ordering_order_summaries`: `delivery`: `` -> `inline`, `metadata`: `{"eventType":"OrderPlaced","streamID":"ord-43960b84","streamType":"Order"}` -> `{"eventType":"OrderPlaced","streamID":"ord-9b5a53b0","streamType":"Order"}`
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
    n24["ordering: OrderPlaced Outbound ACL [-]"]
    n23 -.->|removed| n24
    n25["ordering: ordering_order_summaries [~]"]
    n23 --> n25
    n26["ordering: ordering_event_relay [+]"]
    n23 ==>|added| n26
    n27["ordering: OrderPlaced v1 [-]"]
    n24 -.->|removed| n27
    n28["payments: OrderPlaced Inbound ACL [-]"]
    n27 -.->|removed| n28
    n29["payments: CollectionPolicy [-]"]
    n28 -.->|removed| n29
    n30["payments: CollectPayment [-]"]
    n29 -.->|removed| n30
    n31["payments: PaymentCaptured [-]"]
    n30 -.->|removed| n31
    n32["payments: PaymentCaptured Outbound ACL [-]"]
    n31 -.->|removed| n32
    n33["payments: PaymentCaptured v1 [-]"]
    n32 -.->|removed| n33
```
