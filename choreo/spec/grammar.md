# `.choreo` DSL Syntax & Grammar Reference

A `.choreo` workspace consists of one or more `.choreo` files merged by bounded context name. Repeated `actor <Name>` and `external <Name>` blocks within the same bounded context merge across capability files (e.g., `specs/<ctx>/<capability>.choreo`). Comments use `// line` or `/* block */`. Semicolons are optional statement separators.

Transport/edge exposure (HTTP, CLI, gRPC, and auth termination) belongs in `infra.md`, not in `.choreo`.

## Top-Level Declarations

```choreo
context ordering {
  // aggregate, projection, contract, event, command, actor, external, on, policy
}

scenario "happy-order" {
  // flow entries
}
```

Top-level `actor` and `external` declarations outside `context { ... }` are rejected with `CHOREO001`.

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
command PlaceOrder {
  aggregate Order
  rejects "empty order", "already placed"
  emits OrderPlaced
}

command CancelOrder {
  aggregate Order
  rejects "already shipped"
  emits OrderCanceled
}

command ConfirmOrder {
  aggregate Order
  rejects "not placed"
  emits OrderConfirmed
}
```
A `command` declares only `aggregate`, `rejects`, and `emits`. Legacy `public`, `by`, and `from` modifiers/properties on `command` are rejected with `CHOREO001`.

### Actor & External (Context-Scoped Entry Triggers & Outbound Systems)
```choreo
actor Customer {
  dispatches PlaceOrder, CancelOrder
}

actor SupportAgent {
  dispatches CancelOrder
}

external Stripe {
  dispatches RecordPaymentNotification via "Stripe Inbound ACL"
}

external BankGateway // outbound-only (no body required)
```
- `actor <Name> { dispatches CmdA, CmdB }` declares human or partner roles that initiate entry commands inside that bounded context.
- `external <Name>` declares an external system (Event Storming pink sticky) scoped to that bounded context.
  - Inbound deliveries declare `dispatches Cmd via "<ACL>"` (or comma-separated `dispatches CmdA, CmdB via "<Shared ACL>"`). Every dispatched command requires an explicit non-empty `via "<ACL Name>"`.
  - Outbound-only external systems require no body and are referenced by `policy { calls <External> via "<ACL>" }`.
- A single command may be dispatched by an `actor`, an `external`, and/or a `policy` simultaneously (e.g., `CancelOrder` dispatched by both `Customer` and `TimeoutPolicy`). Entry vs. downstream execution is derived strictly from live causal topology.

### Reactions (`on <Event>`)
```choreo
on OrderPlaced {
  publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
}

on OrderCreated {
  projects order_summaries
}
```
Every `publishes` statement requires an explicit non-empty `via "<ACL Name>"`. Keep `projects` separate from `publishes` / `triggers` and avoid duplicating `projection P { on E }` with `on E { projects P }` to avoid `CHOREO104`.

### Policy (Event/Contract -> Command or External Call)
```choreo
policy TimeoutPolicy {
  on OrderTimedOut {
    dispatches CancelOrder
  }
}

policy PaymentPolicy {
  on contract payments.integration.payment_captured.v1 via "PaymentCaptured Inbound ACL" when "amount matches invoice" {
    dispatches ConfirmOrder
  }
  on OrderPlaced when "requires capture" {
    calls Stripe via "Stripe Charge ACL"
    dispatches ConfirmOrder
  }
  on OrderPlaced when "vip review" {
    calls FraudAPI via "Fraud Check ACL"
  }
}
```
- **Unguarded rules (`on <Event>` / `on contract <ID> via "<ACL>"`)** represent unconditional fan-out and are always included in compiled scenario snapshots.
- **Guarded rules (`on <Event> [when "<condition>"]` / `on contract <ID> via "<ACL>" [when "<condition>"]`)** declare a non-empty declarative guard label (not an executable expression; whitespace is trimmed and empty/missing strings fail with `CHOREO001`). `when` is a contextual keyword only in policy rule headers.
- Every `calls <External> via "<ACL>"` and `on contract <ID> via "<ACL>"` requires an explicit non-empty `via "<ACL Name>"` (omitted or blank strings fail with `CHOREO001`).
- Guards are **independent and may overlap**: if multiple guarded rules match a scenario's downstream targets, all matching guarded rules expand alongside all unguarded rules. If zero guarded rules match any target, all guarded and unguarded rules are retained as fallback.
- **Atomic rule actions:** every `calls` and `dispatches` statement inside a single `on` rule runs together under that rule's guard. To model conditional branches within one policy, declare separate `on <Event> when "..."` or `on contract <ID> via "..." when "..."` blocks.
- **Duplicate rule keys (`CHOREO002`):** a single policy may not declare two event rules with the same `(eventName, when)` or two contract rules with the same `(contractID, when)` (including duplicate unguarded rules where `when` is empty). Distinct `when` guards for the same event or contract are valid.
- Compiled policy nodes attach `metadata["when"] = "<condition>"` when guarded (omitted when unguarded). Structural spec-vs-trace diffs ignore `metadata`; non-structural spec-vs-spec diffs report guard additions, edits, and removals.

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

`from <External>` may replace `by <Actor>` for external-triggered flows. Every scenario `by <Actor>` / `from <External>` must match a declared `dispatches` entry in that flow's bounded context; bare `flow ctx.Cmd` requires at least one `actor` or `external` dispatcher in `ctx` (policy-only commands cannot anchor scenarios).

## Diagnostic Codes

| Code | Severity | Meaning |
| :--- | :--- | :--- |
| `CHOREO001` | error | Lexer or parser syntax error (including removed top-level `actor`/`external` and command `public`/`by`/`from`) |
| `CHOREO002` | error | Duplicate declaration (duplicate `dispatches` target within the same `(context, actor)` or `(context, external)`, duplicate policy rule key `(event/contract, when)`, scenario, aggregate, projection, command, event, policy, or contract) |
| `CHOREO003` | error | Unresolved reference (aggregate, event, command, contract, actor, external) |
| `CHOREO004` | error | Boundary/coupling violation (e.g., scenario `by`/`from` mismatch or policy-only scenario root, direct `command { calls }`, or cross-context coupling) |
| `CHOREO005` | error | Invalid event version or missing/invalid `upcasts` chain |
| `CHOREO006` | error | Baseline compatibility violation (removed/mutated frozen event or removed contract without deprecation) |
| `CHOREO007` | error | Unbounded causal cycle across commands, events, policies, and contracts |
| `CHOREO102` | warning | Unused/incomplete declaration (unreachable command with zero actor/external/policy dispatches, empty actor, unused external with zero dispatches and no policy calls, unpublished contract, empty policy/command) |
| `CHOREO103` | warning | Policy subscribes to a deprecated contract |
| `CHOREO104` | warning | Reaction mixes `projects` with `publishes`/`triggers`, or redundantly projects a read model already subscribed via `projection ... { on <Event> }` |
| `CHOREO105` | warning | Integration contract field uses `@encrypt(erasable)` (prefer data minimization or explicit erasure coordination) |
