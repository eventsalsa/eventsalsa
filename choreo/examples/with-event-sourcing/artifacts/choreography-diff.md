## Choreography Diff Summary

**Comparison:** `main` -> `feat/choreo-actors`

- **Nodes:** +30 added / -0 removed / ~35 changed / 23 unchanged
- **Edges:** +27 added / -0 removed
- **Contracts:** 10 changed (0 removed)
- **Touched flows:** 11 of 11

### Touched Flows

| Flow | Context | Status | Outcome | + / - / ~ |
| :--- | :--- | :--- | :--- | :--- |
| `AddOrderItem (agent-assisted-order)` | `ordering` | **added** | `succeeded` | +3 / -0 / ~0 |
| `CreateOrder (agent-assisted-order)` | `ordering` | **added** | `succeeded` | +3 / -0 / ~0 |
| `PlaceOrder (agent-assisted-order)` | `ordering` | **added** | `succeeded` | +24 / -0 / ~0 |
| `AddOrderItem (declined-payment)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `CreateOrder (declined-payment)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `PlaceOrder (declined-payment)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~8 |
| `CreateOrder (empty-order-rejected)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `PlaceOrder (empty-order-rejected)` | `ordering` | **changed** | `rejected` | +0 / -0 / ~1 |
| `AddOrderItem (happy-order)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `CreateOrder (happy-order)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~3 |
| `PlaceOrder (happy-order)` | `ordering` | **changed** | `succeeded` | +0 / -0 / ~11 |

### Contract & Node Changes

- **Changed** `ordering` command `AddOrderItem`: `actor`: `` -> `Customer`, `metadata`: `{"commandId":"c6839e31-7d77-4246-b563-cff71932ed62"}` -> `{"commandId":"37ad08da-4fe5-4036-b838-2a154263c41f"}`
- **Changed** `ordering` event `OrderItemAdded`: `metadata`: `{"eventVersion":1,"streamID":"ord-3e5a3ae3","streamType":"Order","streamVersion":2}` -> `{"eventVersion":1,"streamID":"ord-e3519a75","streamType":"Order","streamVersion":2}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderItemAdded","streamID":"ord-3e5a3ae3","streamType":"Order"}` -> `{"eventType":"OrderItemAdded","streamID":"ord-e3519a75","streamType":"Order"}`
- **Changed** `ordering` command `AddOrderItem`: `actor`: `` -> `Customer`, `metadata`: `{"commandId":"3464f430-6c43-4f87-a1af-44b5a22e2854"}` -> `{"commandId":"2ba71f68-0163-4e5e-9aa5-c8dce8bc0edf"}`
- **Changed** `ordering` event `OrderItemAdded`: `metadata`: `{"eventVersion":1,"streamID":"ord-f481b89d","streamType":"Order","streamVersion":2}` -> `{"eventVersion":1,"streamID":"ord-43960b84","streamType":"Order","streamVersion":2}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderItemAdded","streamID":"ord-f481b89d","streamType":"Order"}` -> `{"eventType":"OrderItemAdded","streamID":"ord-43960b84","streamType":"Order"}`
- **Changed** `ordering` command `CreateOrder`: `actor`: `` -> `Customer`, `metadata`: `{"commandId":"ef76a907-2b08-4f16-b72c-4006baf6f6aa"}` -> `{"commandId":"d7aa1999-50e8-48c8-9045-7a5bb4ff1f61"}`
- **Changed** `ordering` event `OrderCreated`: `metadata`: `{"eventVersion":1,"streamID":"ord-3e5a3ae3","streamType":"Order","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-e3519a75","streamType":"Order","streamVersion":1}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderCreated","streamID":"ord-3e5a3ae3","streamType":"Order"}` -> `{"eventType":"OrderCreated","streamID":"ord-e3519a75","streamType":"Order"}`
- **Changed** `ordering` command `CreateOrder`: `actor`: `` -> `Customer`, `metadata`: `{"commandId":"329d970c-17e5-471c-9099-a081dfeaa8b1"}` -> `{"commandId":"12fa8b4f-7687-4b7f-8223-21041c7357f1"}`
- **Changed** `ordering` event `OrderCreated`: `metadata`: `{"eventVersion":1,"streamID":"ord-630830a5","streamType":"Order","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-422c097f","streamType":"Order","streamVersion":1}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderCreated","streamID":"ord-630830a5","streamType":"Order"}` -> `{"eventType":"OrderCreated","streamID":"ord-422c097f","streamType":"Order"}`
- **Changed** `ordering` command `CreateOrder`: `actor`: `` -> `Customer`, `metadata`: `{"commandId":"00316087-a0c9-44e4-9107-11ceadb1e74d"}` -> `{"commandId":"51c1048b-47fa-4c5c-ab07-bdd1469d3171"}`
- **Changed** `ordering` event `OrderCreated`: `metadata`: `{"eventVersion":1,"streamID":"ord-f481b89d","streamType":"Order","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-43960b84","streamType":"Order","streamVersion":1}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderCreated","streamID":"ord-f481b89d","streamType":"Order"}` -> `{"eventType":"OrderCreated","streamID":"ord-43960b84","streamType":"Order"}`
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
- **Changed** `ordering` command `PlaceOrder`: `actor`: `` -> `Customer`, `metadata`: `{"commandId":"88ca21ad-41ab-4085-9315-34f70fedc91c"}` -> `{"commandId":"f9281901-1732-46f6-9ad9-071078af690a"}`
- **Changed** `ordering` event `OrderPlaced`: `metadata`: `{"eventVersion":1,"streamID":"ord-3e5a3ae3","streamType":"Order","streamVersion":3}` -> `{"eventVersion":1,"streamID":"ord-e3519a75","streamType":"Order","streamVersion":3}`
- **Changed** `payments` command `CollectPayment`: `metadata`: `{"commandId":"20041b92-b614-4ab9-a286-d73a400c000f"}` -> `{"commandId":"2c314c26-251d-4ecd-ae11-b13f1460b245"}`
- **Changed** `payments` event `PaymentDeclined`: `metadata`: `{"eventVersion":1,"streamID":"ord-3e5a3ae3","streamType":"Payment","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-e3519a75","streamType":"Payment","streamVersion":1}`
- **Changed** `ordering` command `CancelOrder`: `metadata`: `{"commandId":"188875a7-ee6c-436c-a018-fd30e46f8b18"}` -> `{"commandId":"0c5083f6-c702-4a9b-b8bd-6de02a4e2960"}`
- **Changed** `ordering` event `OrderCanceled`: `metadata`: `{"eventVersion":1,"streamID":"ord-3e5a3ae3","streamType":"Order","streamVersion":4}` -> `{"eventVersion":1,"streamID":"ord-e3519a75","streamType":"Order","streamVersion":4}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderCanceled","streamID":"ord-3e5a3ae3","streamType":"Order"}` -> `{"eventType":"OrderCanceled","streamID":"ord-e3519a75","streamType":"Order"}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderPlaced","streamID":"ord-3e5a3ae3","streamType":"Order"}` -> `{"eventType":"OrderPlaced","streamID":"ord-e3519a75","streamType":"Order"}`
- **Changed** `ordering` command `PlaceOrder`: `actor`: `` -> `Customer`, `metadata`: `{"commandId":"541b07d3-964b-46b4-9e31-e028559e8c26"}` -> `{"commandId":"fd0ff2b6-2da4-4a7e-9eb6-9c895817ed0f"}`
- **Changed** `ordering` command `PlaceOrder`: `actor`: `` -> `Customer`, `metadata`: `{"commandId":"38e02aff-656a-435a-b2fa-6368a944f1d2"}` -> `{"commandId":"ce336942-3ec8-44bf-9c1f-8cc7d80bbe9b"}`
- **Changed** `ordering` event `OrderPlaced`: `metadata`: `{"eventVersion":1,"streamID":"ord-f481b89d","streamType":"Order","streamVersion":3}` -> `{"eventVersion":1,"streamID":"ord-43960b84","streamType":"Order","streamVersion":3}`
- **Changed** `payments` command `CollectPayment`: `metadata`: `{"commandId":"ff254887-294c-4495-b3fb-b76b8ce79301"}` -> `{"commandId":"a375a746-27bb-4231-ad0d-3c6fcb25ab06"}`
- **Changed** `payments` event `PaymentCaptured`: `metadata`: `{"eventVersion":1,"streamID":"ord-f481b89d","streamType":"Payment","streamVersion":1}` -> `{"eventVersion":1,"streamID":"ord-43960b84","streamType":"Payment","streamVersion":1}`
- **Changed** `ordering` command `ConfirmOrder`: `metadata`: `{"commandId":"431ee1f3-f5f1-42cf-8e4a-f6e7f89d8924"}` -> `{"commandId":"2db37e2f-6d81-4c83-8939-025f0f1aee76"}`
- **Changed** `ordering` event `OrderConfirmed`: `metadata`: `{"eventVersion":1,"streamID":"ord-f481b89d","streamType":"Order","streamVersion":4}` -> `{"eventVersion":1,"streamID":"ord-43960b84","streamType":"Order","streamVersion":4}`
- **Changed** `ordering` command `RequestFulfillment`: `metadata`: `{"commandId":"18623737-0041-4764-85cd-b74aeccfd2aa"}` -> `{"commandId":"c995528a-568e-4163-b090-d3421b030536"}`
- **Changed** `ordering` event `FulfillmentRequested`: `metadata`: `{"eventVersion":1,"streamID":"ord-f481b89d","streamType":"Order","streamVersion":5}` -> `{"eventVersion":1,"streamID":"ord-43960b84","streamType":"Order","streamVersion":5}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"FulfillmentRequested","streamID":"ord-f481b89d","streamType":"Order"}` -> `{"eventType":"FulfillmentRequested","streamID":"ord-43960b84","streamType":"Order"}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderConfirmed","streamID":"ord-f481b89d","streamType":"Order"}` -> `{"eventType":"OrderConfirmed","streamID":"ord-43960b84","streamType":"Order"}`
- **Changed** `ordering` projection `ordering_order_summaries`: `metadata`: `{"eventType":"OrderPlaced","streamID":"ord-f481b89d","streamType":"Order"}` -> `{"eventType":"OrderPlaced","streamID":"ord-43960b84","streamType":"Order"}`

### Diff Graph Preview

```mermaid
flowchart LR
    n1["ordering: AddOrderItem [+]"]
    n2["ordering: OrderItemAdded [+]"]
    n1 ==>|added| n2
    n3["ordering: ordering_order_summaries [+]"]
    n2 ==>|added| n3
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
    n10["ordering: CreateOrder [+]"]
    n11["ordering: OrderCreated [+]"]
    n10 ==>|added| n11
    n12["ordering: ordering_order_summaries [+]"]
    n11 ==>|added| n12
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
    n22["ordering: PlaceOrder [+]"]
    n23["ordering: OrderPlaced [+]"]
    n22 ==>|added| n23
    n24["ordering: OrderPlaced Outbound ACL [+]"]
    n23 ==>|added| n24
    n25["ordering: ordering_order_summaries [+]"]
    n23 ==>|added| n25
    n26["ordering: OrderPlaced v1 [+]"]
    n24 ==>|added| n26
    n27["payments: OrderPlaced Inbound ACL [+]"]
    n26 ==>|added| n27
    n28["payments: CollectionPolicy [+]"]
    n27 ==>|added| n28
    n29["payments: CollectPayment [+]"]
    n28 ==>|added| n29
    n30["payments: PaymentCaptured [+]"]
    n29 ==>|added| n30
    n31["payments: PaymentCaptured Outbound ACL [+]"]
    n30 ==>|added| n31
    n32["payments: PaymentCaptured v1 [+]"]
    n31 ==>|added| n32
    n33["ordering: PaymentCaptured Inbound ACL [+]"]
    n32 ==>|added| n33
```
