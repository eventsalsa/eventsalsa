# Canonical `.choreo` Grammar Reference

Reference syntax for bounded contexts, `@encrypt`, versioned events, ACL crossings, guarded policies, external systems, and scenarios.

```text
context ordering {
  aggregate Order {
    snapshot every 3
  }

  projection order_summaries {
    delivery inline
    on OrderPlaced, OrderVerified, OrderCancelled
  }

  contract ordering.integration.order_placed.v1

  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      order_id: uuid
      customer_id: uuid
      customer_email: string @encrypt(erasable, by: customer_id)
      item_count: int64
      promo_code: string?
      tags: []string
    }
  }

  event OrderVerified v1 {
    aggregate Order
  }

  event OrderCancelled v1 {
    aggregate Order
  }

  command PlaceOrder {
    aggregate Order
    rejects "invalid order"
    emits OrderPlaced
  }

  command RecordPaymentNotification {
    aggregate Order
    emits OrderVerified, OrderCancelled
  }

  actor Customer {
    dispatches PlaceOrder
  }

  external PaymentGateway {
    dispatches RecordPaymentNotification via "PaymentGateway Inbound ACL"
  }

  external BankGateway

  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }

  policy PaymentPolicy {
    on OrderPlaced {
      calls PaymentGateway via "PaymentGateway Outbound ACL"
    }
    on OrderPlaced when "promo code applied" {
      calls BankGateway via "Bank Transfer ACL"
    }
  }
}

scenario "happy-order" {
  step ordering.PlaceOrder by Customer
  step ordering.RecordPaymentNotification from PaymentGateway -> OrderVerified
}

scenario "promo-order" {
  step ordering.PlaceOrder by Customer {
    ordering.PaymentPolicy when "promo code applied"
  }
}

scenario "payment-gateway-failure" {
  step ordering.PlaceOrder by Customer {
    ordering.PaymentGateway -> rejected
  }
}

scenario "invalid-order-rejected" {
  step ordering.PlaceOrder by Customer -> rejected
}
```

## Quick Syntax Rules

- **Flat field types:** `string`, `uuid`, `int64`, `float64`, `bool`, `timestamp`, `bytes`, `any`, `[]T`, `T?` (optional/nullable). Keep nested value objects in Go/Protobuf.
- **Event evolution:** Keep committed versions `frozen`, introduce `event <Name> v2 upcasts v1 { ... }` side-by-side.
- **Encryption annotation:** `@encrypt(erasable)` or `@encrypt(rotatable)`; add `by: <field>` when the encrypting key belongs to another entity or tenant rather than the aggregate stream ID.
- **Scenario steps:** Omit `-> ...` on deterministic single-event/zero-event success; specify `-> Ev1[, Ev2]` on multi-emit commands; `-> rejected` and `-> noop` carry no `{ ... }` body.
- **Downstream rules inside `{ ... }`:** `<ctx>.<Cmd> -> Ev1[, Ev2]`, `<ctx>.<Cmd> -> rejected|noop`, `<ctx>.<Policy> when "<label>"`, `<ctx>.<Event> when "<label>"` (activates a guarded `on <Event> { publishes ... when "<label>" }` rule; unguarded publishes always run), `<ctx>.<External> -> rejected` (records `OutcomeRejected` on both ACL and external while the policy continues compensating siblings unless also marked `-> rejected`), and `<ctx>.<Policy> -> rejected`.
- **Async vs. sync externals:** Model asynchronous inbound external callbacks as a separate scenario `step` via `external <Name> { dispatches <Cmd> via "<Inbound ACL>" }` (synchronous call/response stays inside the originating step).
- **Two-step diff gate:** `choreo diff -base <base> -head <head> -json-out diff.json` then `choreo check -diff diff.json [-fail-on-removed-contracts] [-fail-on-removed-nodes]` (`choreo check` does not accept `-base` or `-head`).
