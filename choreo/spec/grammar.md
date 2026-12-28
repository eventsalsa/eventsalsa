# `.choreo` DSL Syntax & Grammar Reference

A `.choreo` workspace consists of one or more `.choreo` files merged by bounded context name. Repeated `actor <Name>` and `external <Name>` blocks within the same bounded context merge across capability files (e.g., `specs/<ctx>/<capability>.choreo`). Comments use `// line` or `/* block */`. Semicolons are optional statement separators.

Transport/edge exposure (HTTP, CLI, gRPC, and auth termination) belongs in `infra.md`, not in `.choreo`.

## Top-Level Declarations

```choreo
context ordering {
  // aggregate, projection, contract, event, command, actor, external, on, policy
}

scenario "happy-order" {
  // step entries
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
  publishes ordering.integration.legacy_order.v0 via "Legacy Order Outbound ACL" when "order is not a reversal"
}

on OrderCreated {
  projects order_summaries
}
```
Every `publishes` statement requires an explicit non-empty `via "<ACL Name>"` and accepts an optional declarative guard `when "<condition>"` (whitespace is trimmed; empty/missing strings fail with `CHOREO001`; `when` is a contextual keyword).
- **Unguarded publishes** always fire when the event is emitted.
- **Guarded publishes (`publishes <contract> via "<ACL>" [when "<condition>"]`)** are **explicit opt-in**: in strict scenario compilation (`CompileSnapshot`), a guarded publish fires only when a scenario step activates it via `<ctx>.<Event> when "<condition>"`. In preview synthesis (`CompilePreviewSnapshot`), all guarded and unguarded publishes expand.
- In `choreo verify`, traces that legitimately omit a guarded publish do not report missing-contract or missing-edge mismatches, while traces that emit it are accepted and validated.
- Compiled outbound ACL boundary nodes attach `metadata["when"] = "<condition>"` when guarded (omitted when unguarded). Structural spec-vs-trace diffs ignore `metadata`; non-structural spec-vs-spec diffs report guard additions, edits, and removals.
- Duplicate `(contract, when)` publishes on the same event fail `CHOREO002` (distinct `when` guards for the same contract are valid).
Keep `projects` separate from `publishes` / `triggers` and avoid duplicating `projection P { on E }` with `on E { projects P }` to avoid `CHOREO104`.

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
- **Guarded rules (`on <Event> [when "<condition>"]` / `on contract <ID> via "<ACL>" [when "<condition>"]`)** declare a non-empty declarative guard label (not an executable expression; whitespace is trimmed and empty/missing strings fail with `CHOREO001`). `when` is a contextual keyword in policy rule headers and scenario step rules.
- Every `calls <External> via "<ACL>"` and `on contract <ID> via "<ACL>"` requires an explicit non-empty `via "<ACL Name>"` (omitted or blank strings fail with `CHOREO001`).
- Guards are **explicit opt-in**: in strict scenario compilation (`CompileSnapshot` and `Verify`), a guarded policy rule fires only when a scenario step activates it via `<ctx>.<Policy> when "<condition>"`. In preview synthesis (`CompilePreviewSnapshot`), all guarded and unguarded rules expand so uncovered topology is visible.
- **Atomic rule actions:** every `calls` and `dispatches` statement inside a single `on` rule runs together under that rule's guard. To model conditional branches within one policy, declare separate `on <Event> when "..."` or `on contract <ID> via "..." when "..."` blocks.
- **Duplicate rule keys (`CHOREO002`):** a single policy may not declare two event rules with the same `(eventName, when)` or two contract rules with the same `(contractID, when)` (including duplicate unguarded rules where `when` is empty). Distinct `when` guards for the same event or contract are valid.
- Compiled policy nodes attach `metadata["when"] = "<condition>"` when guarded (omitted when unguarded). Structural spec-vs-trace diffs ignore `metadata`; non-structural spec-vs-spec diffs report guard additions, edits, and removals.

## Scenarios

```ebnf
scenario_decl := "scenario" STRING "{" step_decl* "}"
step_decl     := "step" QUALIFIED_IDENT initiator [ "->" step_outcome ] [ "{" step_rule* "}" ]
initiator     := "by" IDENT | "from" IDENT
step_outcome  := "rejected" | "noop" | ident_list
ident_list    := IDENT ( "," IDENT )*
step_rule     := QUALIFIED_IDENT ( "->" rule_outcome | "when" STRING )
rule_outcome  := "rejected" | "noop" | ident_list
```

```choreo
scenario "happy-order" {
  step ordering.CreateOrder by Customer
  step ordering.PlaceOrder by Customer {
    payments.CollectPayment -> PaymentCaptured
  }
  step ordering.PlaceOrder by Customer -> rejected
  step ordering.CancelOrder by Customer -> noop
}

scenario "vip-stripe-compensation" {
  step ordering.PlaceOrder by Customer -> OrderPlaced {
    payments.FraudPolicy when "vip review"
    payments.Stripe -> rejected
  }
}

scenario "external-webhook" {
  step payments.RecordPaymentNotification from Stripe
}
```

### Initiators & Entry Outcomes
- Every `step` requires **exactly one** initiator: `by <Actor>` or `from <External>`. It must match a declared `dispatches` entry in the step command's bounded context.
- Omitted `-> ...`: entry command succeeds. When the command emits zero or one event, compilation expands deterministically without annotation. When the command emits multiple events (`len(emits) > 1`), omitting `-> Ev1[, Ev2]` is an error (`CHOREO004` / compile error).
- `-> Ev1[, Ev2]`: explicit emitted event selection for the entry command (each event must appear in the command's `emits` list with no duplicates). May be followed by `{ step_rule* }`.
- `-> rejected`: command refused with zero emitted events or downstream nodes (forbids `{ ... }`).
- `-> noop`: command accepted idempotently with zero emitted events or downstream nodes (forbids `{ ... }`; maps to live `outcome: "succeeded"`).

### Downstream Step Rules
Rules inside `{ ... }` configure downstream behavior for one step (empty `{}` fails `CHOREO004`; duplicate rules fail `CHOREO002`; repeating the entry command fails `CHOREO004`; every declared rule must be exercised during compilation):
- `<ctx>.<Cmd> -> Ev1[, Ev2]`: selects emitted event(s) for a downstream command (mandatory when `len(cmd.emits) > 1`).
- `<ctx>.<Cmd> -> rejected` / `-> noop`: downstream command rejects (`OutcomeRejected`, zero children) or no-ops (`OutcomeSucceeded`, zero children).
- `<ctx>.<Policy> when "<label>"`: activates a guarded policy rule matching `<label>` (unknown labels fail `CHOREO003` / compile error; blank labels fail `CHOREO001`).
- `<ctx>.<Event> when "<label>"`: activates a guarded `on <Event> { publishes ... when "<label>" }` rule matching `<label>` (unknown labels fail `CHOREO003` / compile error; blank labels fail `CHOREO001`). Events accept only `when "<label>"`.
- `<ctx>.<External> -> rejected`: outbound external call fails, recording `OutcomeRejected` on both the outbound ACL boundary and the external node. When the calling policy is not also marked `-> rejected`, the policy finishes `OutcomeSucceeded` and continues sibling `calls` and `dispatches` (compensating pattern).
- `<ctx>.<Policy> -> rejected`: policy finishes `OutcomeRejected` and skips non-rejected sibling `calls` and `dispatches`. A specific `call` or `dispatch` on that policy also marked `-> rejected` is emitted as a rejected child.
- Externals accept only `-> rejected`. Policies accept only `-> rejected` and `when "<label>"`.

## Diagnostic Codes

| Code | Severity | Meaning |
| :--- | :--- | :--- |
| `CHOREO001` | error | Lexer or parser syntax error (including missing/dual step initiator, blank `when` guard, and invalid keywords inside scenarios) |
| `CHOREO002` | error | Duplicate declaration (duplicate `dispatches` target, policy rule key `(event/contract, when)`, reaction publish key `(contract, when)`, step rule, emitted event in outcome list, scenario, aggregate, projection, command, event, policy, or contract) |
| `CHOREO003` | error | Unresolved reference (aggregate, event, command, contract, actor, external, policy, or policy/event `when` guard label) |
| `CHOREO004` | error | Boundary/coupling violation (e.g., scenario initiator mismatch, unresolved multi-emit command, empty step body, body on `rejected`/`noop`, invalid step rule target kind, direct `command { calls }`, or cross-context coupling) |
| `CHOREO005` | error | Invalid event version or missing/invalid `upcasts` chain |
| `CHOREO006` | error | Baseline compatibility violation (removed/mutated frozen event or removed contract without deprecation) |
| `CHOREO007` | error | Unbounded causal cycle across commands, events, policies, and contracts |
| `CHOREO102` | warning | Unused/incomplete declaration (unreachable command with zero actor/external/policy dispatches, empty actor, unused external with zero dispatches and no policy calls, unpublished contract, empty policy/command) |
| `CHOREO103` | warning | Policy subscribes to a deprecated contract |
| `CHOREO104` | warning | Reaction mixes `projects` with `publishes`/`triggers`, or redundantly projects a read model already subscribed via `projection ... { on <Event> }` |
| `CHOREO105` | warning | Integration contract field uses `@encrypt(erasable)` (prefer data minimization or explicit erasure coordination) |
| `CHOREO106` | warning | Declared actor or external command dispatch has no covering scenario step |
