## Choreography Diff Summary

**Comparison:** `main` -> `feat/fulfillment`

- **Nodes:** +7 added / -0 removed / ~0 changed / 51 unchanged
- **Edges:** +6 added / -0 removed
- **Contracts:** 2 changed (0 removed)
- **Touched flows:** 2 of 8

### Touched Flows

| Flow | Context | Status | Outcome | + / - / ~ |
| :--- | :--- | :--- | :--- | :--- |
| `PlaceOrder (empty-order-rejected)` | `ordering` | **added** | `rejected` | +1 / -0 / ~0 |
| `PlaceOrder (happy-order)` | `ordering` | **changed** | `succeeded` | +6 / -0 / ~0 |

### Contract & Node Changes

- **Added** `ordering` boundary `FulfillmentRequested Outbound ACL` (`ordering.integration.fulfillment_requested.v1`)
- **Added** `ordering` boundary `FulfillmentRequested v1` (`ordering.integration.fulfillment_requested.v1`)

### Diff Graph Preview

```mermaid
flowchart LR
    n1["ordering: OrderConfirmed"]
    n2["ordering: FulfillmentPolicy [+]"]
    n1 ==>|added| n2
    n3["ordering: RequestFulfillment [+]"]
    n2 ==>|added| n3
    n4["ordering: FulfillmentRequested [+]"]
    n3 ==>|added| n4
    n5["ordering: FulfillmentRequested Outbound ACL [+]"]
    n4 ==>|added| n5
    n6["ordering: ordering_order_summaries [+]"]
    n4 ==>|added| n6
    n7["ordering: FulfillmentRequested v1 [+]"]
    n5 ==>|added| n7
```
