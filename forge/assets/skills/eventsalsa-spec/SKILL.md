---
name: eventsalsa-spec
description: Author, format, lint, visualize, and verify .choreo Event Storming specifications against live choreography-trace.json traces.
---

# `.choreo` Event Storming Specifications

Use `.choreo` files as the living specification for commands, domain events, projections, integration contracts, policies, ACLs, and end-to-end scenarios.

## Flexible File Layout

Choose whichever layout fits the project—`choreo` loads single files, `specs/*.choreo`, or colocated `internal/<module>/*.choreo` files and merges contexts by name:

- Monolithic single file: `service.choreo`
- Dedicated specs folder: `specs/<module>.choreo` + `specs/scenarios.choreo`
- Colocated per module: `internal/<module>/<module>.choreo`

## Grammar Essentials

```text
context ordering {
  aggregate Order {
    snapshot every 3
    partition monthly
    crypto_shred customer_id
  }

  projection order_summaries {
    table "ordering.order_summaries"
    delivery inline
  }

  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
  }

  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      order_id: string
      customer_id: string @pii
    }
  }

  command PlaceOrder public {
    aggregate Order
    rejects "empty order", "already placed"
    emits OrderPlaced
  }

  on OrderPlaced {
    projects order_summaries
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }
}

scenario "happy-order" {
  flow ordering.PlaceOrder -> succeeded {
    reaches ordering.OrderPlaced, payments.PaymentCaptured
    publishes ordering.integration.order_placed.v1
  }
}
```

## Schema Evolution & Hygiene Rules

- Once an event version `v1` is `frozen`, never modify or remove its fields; introduce `event <Name> v2 upcasts v1`.
- Never remove a non-deprecated `contract`; mark old contracts `deprecated` while consumers migrate.
- Declare `crypto_shred <subject_field>` on any aggregate whose events contain `@pii` or `@blind_index` fields (`CHOREO101`).

## Commands

```bash
choreo fmt -w ./specs
choreo lint -strict -base ./specs-main ./specs
choreo render -input ./specs -output ./spec-map.html
choreo diff -base ./specs-main -head ./specs -html-out ./spec-diff.html
choreo verify -spec ./specs -trace ./artifacts/choreography-trace.json
```

Run `choreo lsp` inside Zed (`choreo/editors/zed`) or any LSP client for live diagnostics and cross-file navigation.
