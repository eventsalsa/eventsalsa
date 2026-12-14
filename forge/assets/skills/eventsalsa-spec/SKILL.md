---
name: eventsalsa-spec
description: Author, format, lint, visualize, and verify .choreo Event Storming specifications against live choreography-trace.json traces.
---

# `.choreo` Event Storming Specifications

Use `.choreo` files as the living specification for commands, domain events, projections, integration contracts, policies, ACLs, and end-to-end scenarios.

## Flexible File Layout

Choose whichever layout fits the project—`choreo` loads single files, `specs/*.choreo`, or colocated `internal/<module>/*.choreo` files and merges contexts by name:

- Monolithic single file: `service.choreo`
- Dedicated specs folder: `specs/actors.choreo` + `specs/<module>.choreo` + `specs/scenarios.choreo`
- Colocated per module: `internal/<module>/<module>.choreo` (with top-level `specs/actors.choreo`)

## Complete DSL Grammar Reference

```text
actor Customer
actor SupportAgent

context ordering {
  aggregate Order {
    snapshot every 3            // integer only (never write 'events')
    partition monthly
    crypto_shred customer_id
  }

  projection order_summaries {
    table "ordering.order_summaries"
    delivery inline             // inline | async
    on OrderPlaced
  }

  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
  }

  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      order_id: string
      customer_id: string @pii
      email_token: string @blind_index
    }
  }

  event OrderPlaced v2 frozen upcasts v1 {
    aggregate Order
    fields {
      order_id: string
      customer_id: string @pii
      email_token: string @blind_index
      seal_code: string
    }
  }

  command PlaceOrder public by Customer, SupportAgent { // omit 'public'/'by' for internal commands
    aggregate Order
    rejects "empty order", "already placed"
    emits OrderPlaced
  }

  reactor OrderPlacedRelay {
    on OrderPlaced {
      publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
      triggers InternalPolicy
    }
  }

  policy InternalPolicy {
    on contract payments.integration.declined.v1 via "PaymentDeclined Inbound ACL" {
      dispatches CancelOrder
    }
    dispatches FallbackCommand
  }
}

scenario "happy-order" {
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced, payments.PaymentCaptured
    publishes ordering.integration.order_placed.v1
  }
}

scenario "rejected-order" {
  flow ordering.PlaceOrder by Customer -> rejected
}
```

## Actor Modeling & Schema Evolution Rules

- **Projector vs. Reactor separation:** Subscribe deterministic read models directly inside `projection <Name> { delivery inline|async; on <Event> ... }` and isolate side-effecting outbound relays, policy triggers, and command dispatches in `reactor <Name> { on <Event> { ... } }`. Never mix `projects` with `publishes`/`triggers` inside legacy `on` blocks (`CHOREO104`), never perform side effects or cross-context refs in `projection` (`CHOREO004`), and never call `projects` from `reactor` (`CHOREO004`). Keep `event` schemas self-contained for the projections and `contract`s that module emits so relays and projectors derive cleanly from settled events alone.
- **Top-level actors & `by` clauses:** Declare external roles/partner integrations as top-level `actor <Name>` statements and bind them on public entrypoints (`command <Name> public by <Actor>`). Never attach `by ...` to internal policy-dispatched commands (`CHOREO004`), and keep automated reactions as `policy` or `reactor` blocks rather than inventing a `"TheSystem"` actor.
- **Dogmatic DDD multi-actor rule:** List multiple actors (`by ActorA, ActorB`) on a single `public` command **only** when business intention, invariants, and emitted event semantics are identical across those roles. Split distinct intentions or permission-specific invariants into separate commands.
- **Verify requirement:** Once a command declares `by ...`, `choreo verify` requires every live root execution to record an allowed actor (extracted in tests via `trace.WithActorExtractor`); missing or unauthorized actors fail verification immediately.

- Once an event version `v1` is `frozen`, never modify or remove its fields; introduce `event <Name> v2 frozen upcasts v1`.
- Never remove a non-deprecated `contract`; mark old contracts `deprecated` while consumers migrate.
- Declare `crypto_shred <subject_field>` on any aggregate whose events contain `@pii` or `@blind_index` fields (`CHOREO101`).
- Keep non-scenario persistence/upcasting integration tests untraced (without attaching `choreo/trace` recorders) so `choreography-trace.json` stays scenario-pure for `choreo verify`.

## Commands

```bash
choreo fmt -w ./specs
choreo lint -strict -base ./.baseline/specs ./specs
choreo render -input ./specs -output ./spec-map.html
choreo diff -base ./.baseline/specs -head ./specs -html-out ./spec-diff.html
choreo verify -spec ./specs -base ./.baseline/specs -trace ./artifacts/choreography-trace.json
```

Run `choreo lsp` inside Zed (`choreo/editors/zed`) or any LSP client for live diagnostics, go-to-definition, completion, formatting, and semantic tokens.
