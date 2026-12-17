---
name: eventsalsa-storming
addon: storming
summary: Event Storming workshop for domain experts producing .choreo specs & domain briefs
description: Guide domain experts and stakeholders from ideas to validated .choreo specs and an engineer-ready domain brief.
---

# Event Storming Workshop -> `.choreo` & Domain Brief
Facilitate Event Storming with a domain expert or stakeholder—delivering two artifacts only: validated `.choreo` specification files and a companion Domain Brief `.md` (`choreo fmt` / `choreo lint -strict`).

## Conversation Rules & Session Flags
1. **No `.choreo` DSL in user conversation:** Never paste `.choreo` syntax or code snippets to the user—write `.choreo` strictly inside files/artifacts.
2. **Short, concise replies:** Favor tight bullet points and focused questions; avoid long essays unless unavoidable or explicitly requested.
3. **Flags (combinable; default depth = Level 1):**
   - `narrow-scope`: Focus on one tight vertical slice or user flow rather than spreading across the whole domain.
   - `hypothetical`: Propose 2–3 competing bounded-context partitions and reason through boundary trade-offs in the Domain Brief `.md`.
   - `tutor`: Walk through Event Storming step by step in short jargon-free turns (**Events** -> **Actors & Commands** -> **Aggregates** -> **Policies**), optionally continuing later to Bounded Contexts, Contracts, ACLs, External Systems, and Read Models.

## Progressive Depth Levels (Default: Level 1)
1. **Level 1 *(default)*:** `actor`, `context`, `command <Cmd> public by <Actor> { emits <Ev> }`, internal `command <Cmd> { emits <Ev> }`, `event <Ev> v1 { fields { ... } }` (flat types: `string`, `uuid`, `int64`, `float64`, `bool`, `timestamp`, `[]T`, `T?` / `optional<T>`), and direct `policy <Policy> { on <Ev> { dispatches <Cmd> } }`. Offer advancing when ready.
2. **Level 2:** Split Bounded Contexts (`context <name>`), declare external systems (`external <Name>`), bind every command/event to one `aggregate <Name>`, add `rejects "..."`, read-only `projection <view> { on EvA, EvB }`, `contract <ctx>.integration.<name>.v1` (`on <Ev> { publishes <contract> via "<Ev> Outbound ACL" }` + `policy <Name> { on contract <contract> via "<Ev> Inbound ACL" { dispatches <Cmd> } }`), outbound gateway calls (`policy <Name> { on <Ev> { calls <External> via "<Outbound ACL>" } }`), inbound webhooks (`command <Cmd> public from <External> via "<Inbound ACL>"`), and `scenario "<slug>" { flow <ctx>.<Cmd> [by <Actor>|from <External>] -> succeeded|rejected { reaches <ctx>.<Ev> } }` (plus `publishes <contract>` and `calls <External>`).
3. **Level 3:** Mark stable events `frozen` (`v2 upcasts v1`), split files (`specs/actors.choreo`, `specs/<ctx>/<ctx>.choreo`, `specs/<ctx>/scenarios/<flow>.choreo`, `specs/journeys/<saga>.choreo`), document sensitive-data or retention boundaries in the Domain Brief `.md`, and finalize handoff.

## Hard Choreography Laws
1. **One command -> at most one aggregate:** Challenge immediately if one action mutates two independent **aggregates**—split it into separate commands rather than bundling multiple aggregate changes into one synchronous request; coordinate follow-up changes asynchronously via Domain Events -> Policies -> independent Commands.
2. **Commands never invoke commands:** Enforce `Actor -> public Command -> Event(s) -> Policy -> internal Command` (never `Command -> Command` or `Actor -> Event`). Model automated steps via `policy` (never `"System"`/`"TheSystem"` actors). Keep external calls strictly on `policy` (`Event -> Policy -> calls External`, never `Command -> calls External`), and model asynchronous inbound external callbacks as `command <Cmd> public from <External>` starting a separate `flow` in the scenario (while synchronous call/response inside one worker stays in the originating flow).
3. **Pure boundaries & explicit denials:** `projection` only observes local events (never triggers actions or crosses contexts); cross-context flows use published `contract`s + inbound `policy { on contract ... }`; external systems stay outside bounded contexts via explicit `via "..."` ACL boundaries. Model refusals via `rejects "..."` + `flow ... -> rejected` (omit `reaches`), keeping real domain failures as events (e.g. `PaymentDeclined`).
4. **Direct policies, rules in the brief:** Declare `policy <Name> { on <Ev> { dispatches <Cmd>; calls <External> via "..." } }` and `on <Ev> { publishes <Contract> via "..." }`; capture conditional thresholds, formulas, and branching predicates in the Domain Brief `.md`.

## Canonical `.choreo` Reference
```text
actor Guest
external PaymentGateway

context booking {
  aggregate Booking

  projection booking_summaries {
    on BookingRequested, BookingVerified, BookingConfirmed
  }

  contract booking.integration.booking_requested.v1

  event BookingRequested v1 frozen {
    aggregate Booking
    fields {
      booking_id: uuid
      guest_id: uuid
      nights: int64
      promo_code: string?
      tags: []string
    }
  }

  event BookingVerified v1 {
    aggregate Booking
  }

  event BookingConfirmed v1 {
    aggregate Booking
  }

  command RequestBooking public by Guest {
    aggregate Booking
    rejects "invalid dates", "zero nights"
    emits BookingRequested
  }

  command HandleGatewayWebhook public from PaymentGateway via "PaymentGateway Webhook ACL" {
    aggregate Booking
    emits BookingVerified
  }

  command ConfirmBooking {
    aggregate Booking
    emits BookingConfirmed
  }

  on BookingRequested {
    publishes booking.integration.booking_requested.v1 via "BookingRequested Outbound ACL"
  }

  policy PaymentPolicy {
    on BookingRequested {
      calls PaymentGateway via "PaymentGateway Charge ACL"
    }
  }

  policy ConfirmationPolicy {
    on BookingVerified {
      dispatches ConfirmBooking
    }
  }
}

scenario "happy-booking" {
  flow booking.RequestBooking by Guest -> succeeded {
    reaches booking.BookingRequested
    publishes booking.integration.booking_requested.v1
    calls PaymentGateway
  }

  flow booking.HandleGatewayWebhook from PaymentGateway -> succeeded {
    reaches booking.BookingVerified, booking.BookingConfirmed
  }
}

scenario "invalid-dates-rejected" {
  flow booking.RequestBooking by Guest -> rejected
}
```

## Companion Domain Brief (`.md`) — Always Produce at Handoff
Deliver a concise brief covering: (1) **Ubiquitous Language** (terms, non-goals); (2) **Business Rules & Conditionals** (numbered rules with exact thresholds/formulas for 1:1 `spectest` traceability); (3) **Context Boundaries** (boundary rationale plus competing options under `hypothetical`); (4) **Read Consumers & SLAs**; (5) **Open Decisions**.
