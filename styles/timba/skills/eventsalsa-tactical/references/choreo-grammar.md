# Canonical `.choreo` Grammar Reference

Reference syntax for bounded contexts, `@encrypt`, versioned events, ACL crossings, guarded policies, external systems, and scenarios.

```text
context booking {
  aggregate Booking {
    snapshot every 3
  }

  projection booking_summaries {
    delivery inline
    on BookingRequested, BookingVerified, BookingCancelled
  }

  contract booking.integration.booking_requested.v1

  event BookingRequested v1 frozen {
    aggregate Booking
    fields {
      booking_id: uuid
      guest_id: uuid
      guest_email: string @encrypt(erasable, by: guest_id)
      nights: int64
      promo_code: string?
      tags: []string
    }
  }

  event BookingVerified v1 {
    aggregate Booking
  }

  event BookingCancelled v1 {
    aggregate Booking
  }

  command RequestBooking {
    aggregate Booking
    rejects "invalid dates"
    emits BookingRequested
  }

  command RecordPaymentNotification {
    aggregate Booking
    emits BookingVerified, BookingCancelled
  }

  actor Guest {
    dispatches RequestBooking
  }

  external PaymentGateway {
    dispatches RecordPaymentNotification via "PaymentGateway Inbound ACL"
  }

  external BankGateway

  on BookingRequested {
    publishes booking.integration.booking_requested.v1 via "BookingRequested Outbound ACL"
  }

  policy PaymentPolicy {
    on BookingRequested {
      calls PaymentGateway via "PaymentGateway Outbound ACL"
    }
    on BookingRequested when "promo code applied" {
      calls BankGateway via "Bank Transfer ACL"
    }
  }
}

scenario "happy-booking" {
  step booking.RequestBooking by Guest
  step booking.RecordPaymentNotification from PaymentGateway -> BookingVerified
}

scenario "promo-booking" {
  step booking.RequestBooking by Guest {
    booking.PaymentPolicy when "promo code applied"
  }
}

scenario "payment-gateway-failure" {
  step booking.RequestBooking by Guest {
    booking.PaymentGateway -> rejected
  }
}

scenario "invalid-dates-rejected" {
  step booking.RequestBooking by Guest -> rejected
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
