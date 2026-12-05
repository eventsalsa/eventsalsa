## Choreography Diff Summary

**Comparison:** `main` -> `feat/fulfillment`

- **Nodes:** +9 added / -0 removed / ~0 changed / 42 unchanged
- **Edges:** +7 added / -0 removed
- **Contracts:** 1 changed (0 removed)
- **Touched flows:** 3 of 8

### Touched Flows

| Flow | Context | Status | Outcome | + / - / ~ |
| :--- | :--- | :--- | :--- | :--- |
| `CreateOrder (empty-order-rejected)` | `ordering` | **added** | `succeeded` | +3 / -0 / ~0 |
| `PlaceOrder (empty-order-rejected)` | `ordering` | **added** | `rejected` | +1 / -0 / ~0 |
| `PlaceOrder (happy-order)` | `ordering` | **changed** | `succeeded` | +5 / -0 / ~0 |

### Contract & Node Changes

- **Added** `ordering` boundary `FulfillmentRequested v1` (`ordering.integration.fulfillment_requested.v1`)

### Diff Graph Preview

```mermaid
flowchart LR
    n1["ordering: CreateOrder [+]"]
    n2["ordering: OrderCreated [+]"]
    n1 ==>|added| n2
    n3["ordering: ordering_order_summaries [+]"]
    n2 ==>|added| n3
    n4["ordering: OrderConfirmed"]
    n5["ordering: FulfillmentPolicy [+]"]
    n4 ==>|added| n5
    n6["ordering: RequestFulfillment [+]"]
    n5 ==>|added| n6
    n7["ordering: FulfillmentRequested [+]"]
    n6 ==>|added| n7
    n8["ordering: FulfillmentRequested v1 [+]"]
    n7 ==>|added| n8
    n9["ordering: ordering_order_summaries [+]"]
    n7 ==>|added| n9
```
