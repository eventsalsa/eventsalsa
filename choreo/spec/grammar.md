# `.choreo` DSL Syntax & Grammar Reference

A `.choreo` workspace consists of one or more `.choreo` files merged by bounded context name. Comments use `// line` or `/* block */`. Semicolons are optional statement separators.

## Top-Level Declarations

```choreo
actor Customer
external Stripe

context ordering {
  // aggregate, projection, contract, event, command, on, policy
}

scenario "happy-order" {
  // flow entries
}
```

## Context Members

### Aggregate
```choreo
aggregate Order {
  snapshot every 3
  partition customer_id
}
```
(`crypto_shred` was removed; use field-level `@encrypt(...)` instead.)

### Projection (Read Model)
```choreo
projection order_summaries {
  table "ordering.order_summaries"
  delivery inline        // or async
  operation "upsert"
  on OrderCreated, OrderPlaced
}
```
Keep projections free of side effects (`publishes` belongs in `on <Event>` or a `policy`).

### Contract (Cross-Context Integration Boundary)
```choreo
contract ordering.integration.order_placed.v1 {
  name "Order Placed v1"
  fields {
    order_id: string
    email: string @encrypt(rotatable)
    coupon: string? @optional
  }
}

contract "ordering.integration.legacy_order.v0" deprecated {
  fields {
    order_id: string
  }
}
```
Field attributes: `@encrypt(erasable|rotatable [, by: <field>])`, `@optional`, `@nullable`.
Field types support scalars (`string`, `bool`, etc.), slices/lists (`[]string`, `list<T>`, `array<T>`), and optional forms (`T?`, `optional<T>`).

### Event
```choreo
event OrderCreated v1 frozen {
  aggregate Order
  fields {
    order_id: string
    customer_id: string
    customer_email: string @encrypt(erasable, by: customer_id)
  }
}

event OrderPlaced v2 frozen upcasts v1 {
  aggregate Order
  fields {
    order_id: string
    items: []string
  }
}
```
Higher event versions must declare `upcasts v<n>` when earlier versions exist.

### Command
```choreo
command PlaceOrder public by Customer, SupportAgent {
  aggregate Order
  rejects "empty order", "already placed"
  emits OrderPlaced
}

command ConfirmOrder {
  aggregate Order
  rejects "not placed"
  emits OrderConfirmed
}

command HandleStripeWebhook public from Stripe via "Stripe Webhook ACL" {
  aggregate Order
  emits OrderPlaced
}
```
Use `public` for commands initiated by an `actor` (`by <Actor>`) or `external` (`from <External> [via "<ACL>"]`). Commands without `public` are internal and dispatched by policies.

### Reactions (`on <Event>`)
```choreo
on OrderPlaced {
  publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
}

on OrderCreated {
  projects order_summaries
}
```
Keep `projects` separate from `publishes` / `triggers` and avoid duplicating `projection P { on E }` with `on E { projects P }` to avoid `CHOREO104`.

### Policy (Event/Contract -> Command or External Call)
```choreo
policy PaymentPolicy {
  on contract payments.integration.payment_captured.v1 via "PaymentCaptured Inbound ACL" {
    dispatches ConfirmOrder
  }
  on OrderPlaced {
    calls Stripe via "Stripe Charge ACL"
    dispatches ConfirmOrder
  }
}
```

## Scenarios

```choreo
scenario "happy-order" {
  flow ordering.CreateOrder by Customer -> succeeded {
    reaches ordering.OrderCreated
  }
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced, ordering.OrderConfirmed
    publishes ordering.integration.order_placed.v1
    calls Stripe
  }
  flow ordering.PlaceOrder by Customer -> rejected
  flow ordering.CancelOrder by Customer -> noop
}
```
Outcomes:
- `succeeded { ... }` (default if omitted): must declare at least one `reaches`, `publishes`, or `calls` checkpoint. `context` fills in the intermediate projections, policies, and outbound publishes automatically.
- `noop`: command accepted idempotently with zero emitted events or downstream nodes (forbids `reaches`/`publishes`/`calls`; maps to live `outcome: "succeeded"`).
- `rejected`: command refused with zero downstream nodes (forbids `reaches`/`publishes`/`calls`).

`from <External>` may replace `by <Actor>` for external-triggered flows.

## Diagnostic Codes

| Code | Severity | Meaning |
| :--- | :--- | :--- |
| `CHOREO001` | error | Lexer or parser syntax error |
| `CHOREO002` | error | Duplicate actor, external, scenario, aggregate, projection, command, event, policy, or contract |
| `CHOREO003` | error | Unresolved reference (aggregate, event, command, contract, actor, external) |
| `CHOREO004` | error | Boundary/coupling violation (e.g., invalid actor/external usage or cross-context coupling) |
| `CHOREO005` | error | Invalid event version or missing/invalid `upcasts` chain |
| `CHOREO006` | error | Baseline compatibility violation (removed/mutated frozen event or removed contract without deprecation) |
| `CHOREO007` | error | Unbounded causal cycle across commands, events, policies, and contracts |
| `CHOREO102` | warning | Unused/incomplete declaration (unreferenced external, unpublished contract, empty policy/command, un-dispatched internal command, public command missing `by`/`from`) |
| `CHOREO103` | warning | Policy subscribes to a deprecated contract |
| `CHOREO104` | warning | Reaction mixes `projects` with `publishes`/`triggers`, or redundantly projects a read model already subscribed via `projection ... { on <Event> }` |
| `CHOREO105` | warning | Integration contract field uses `@encrypt(erasable)` (prefer data minimization or explicit erasure coordination) |
