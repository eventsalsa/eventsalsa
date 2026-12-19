---
name: eventsalsa-storming
addon: storming
summary: Event Storming workshop for domain experts producing .choreo specs & living domain.md files
description: Guide domain experts and stakeholders from ideas to validated .choreo specs and living domain.md specifications.
---

# Event Storming Workshop -> `.choreo` & `domain.md`
Facilitate Event Storming with a domain expert or stakeholder—delivering two domain artifacts only: validated `.choreo` specification files (`choreo fmt` / `choreo lint`) and living `domain.md` files, leaving infrastructure choices out of the workshop. During active discovery, keep validation non-blocking (`choreo lint` without `-strict`, and `eventsalsa check-specs -level loose` when CLI gates run in a repository) so unfinished declarations, inline actors, or unresolved questions never stall exploration; reserve `choreo lint -strict` and `eventsalsa check-specs` (`strict`) for build-ready specs.

## Conversation Rules & Session Flags
1. **No `.choreo` DSL in user conversation:** Never paste `.choreo` syntax or code snippets to the user—write `.choreo` strictly inside files/artifacts.
2. **Short, concise replies:** Favor tight bullet points and focused questions; avoid long essays unless unavoidable or explicitly requested.
3. **Flags (combinable; default depth = Level 1):**
   - `narrow-scope`: Focus on one tight vertical slice or user flow rather than spreading across the whole domain.
   - `hypothetical`: Propose 2–3 competing bounded-context partitions and reason through boundary trade-offs before locking `specs/<ctx>/domain.md` **Context Boundaries** notes.
   - `tutor`: Walk through Event Storming step by step in short jargon-free turns (**Events** -> **Actors & Commands** -> **Aggregates** -> **Policies**), optionally continuing later to Bounded Contexts, Contracts, ACLs, External Systems, and Read Models.

## Progressive Depth Levels (Default: Level 1)
1. **Level 1 *(default)*:** `actor`, `context`, `command <Cmd> public by <Actor> { emits <Ev> }`, internal `command <Cmd> { emits <Ev> }`, `event <Ev> v1 { fields { ... } }` (flat types: `string`, `uuid`, `int64`, `float64`, `bool`, `timestamp`, `[]T`, `T?` / `optional<T>`), and direct `policy <Policy> { on <Ev> { dispatches <Cmd> } }`. Offer advancing when ready.
2. **Level 2:** Split Bounded Contexts (`context <name>`), declare external systems (`external <Name>`), bind every command/event to one `aggregate <Name>`, add `rejects "..."`, mark sensitive event fields with `@encrypt(erasable [, by: <field>])` or `@encrypt(rotatable [, by: <field>])` (keeping blind indexes out of `.choreo`—blind indexes belong in `infra.md`), read-only `projection <view> { on EvA, EvB }`, `contract <ctx>.integration.<name>.v1` (`on <Ev> { publishes <contract> via "<Ev> Outbound ACL" }` + `policy <Name> { on contract <contract> via "<Ev> Inbound ACL" { dispatches <Cmd> } }`), outbound gateway calls (`policy <Name> { on <Ev> { calls <External> via "<Outbound ACL>" } }`), inbound webhooks (`command <Cmd> public from <External> via "<Inbound ACL>"`), and `scenario "<slug>" { flow <ctx>.<Cmd> [by <Actor>|from <External>] -> succeeded|rejected { reaches <ctx>.<Ev> } }` (plus `publishes <contract>` and `calls <External>`).
3. **Level 3:** Mark stable events `frozen` (`v2 upcasts v1`), finalize `@encrypt(erasable|rotatable [, by: <field>])` field annotations (keeping blind indexes in `infra.md` rather than `.choreo`), organize files (`specs/actors.choreo`, `specs/<ctx>/<ctx>.choreo`, `specs/<ctx>/scenarios/<flow>.choreo`, `specs/journeys/<saga>.choreo`, and `specs/<ctx>/domain.md`, splitting large contexts by vertical capability `specs/<ctx>/<capability>.md` linked from `specs/<ctx>/domain.md`), document sensitive-data or retention boundaries in `domain.md`, and finalize handoff.

## Hard Choreography Laws
1. **One command -> at most one aggregate:** Challenge immediately if one action mutates two independent **aggregates**—split it into separate commands rather than bundling multiple aggregate changes into one synchronous request; coordinate follow-up changes asynchronously via Domain Events -> Policies -> independent Commands.
2. **Commands never invoke commands:** Enforce `Actor -> public Command -> Event(s) -> Policy -> internal Command` (never `Command -> Command` or `Actor -> Event`). Model automated steps via `policy` (never `"System"`/`"TheSystem"` actors). Keep external calls strictly on `policy` (`Event -> Policy -> calls External`, never `Command -> calls External`), and model asynchronous inbound external callbacks as `command <Cmd> public from <External>` starting a separate `flow` in the scenario (while synchronous call/response inside one worker stays in the originating flow).
3. **Pure boundaries & explicit denials:** `projection` only observes local events (never triggers actions or crosses contexts); cross-context flows use published `contract`s + inbound `policy { on contract ... }`; external systems stay outside bounded contexts via explicit `via "..."` ACL boundaries. Model refusals via `rejects "..."` + `flow ... -> rejected` (omit `reaches`), keeping real domain failures as events (e.g. `PaymentDeclined`).
4. **Direct policies, rules in `domain.md`:** Declare `policy <Name> { on <Ev> { dispatches <Cmd>; calls <External> via "..." } }` and `on <Ev> { publishes <Contract> via "..." }`; capture conditional thresholds, formulas, and branching predicates as plain Markdown numbered lists in `domain.md`.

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
      guest_email: string @encrypt(erasable, by: guest_id)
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

## Living `domain.md` Specs — Always Produce at Handoff
Write concise present-tense `specs/<ctx>/domain.md` files (splitting large contexts by vertical capability `specs/<ctx>/<capability>.md` linked from `specs/<ctx>/domain.md` alongside capability `.choreo` slices, and adding `specs/journeys/<saga>.md` only for cross-context SLA/compensation notes—never pair `.md` files 1:1 with `scenarios/*.choreo`) covering: (1) **Ubiquitous Language** (terms, non-goals); (2) **Business Rules & Conditionals** (plain Markdown numbered lists `1.`, `2.`, `3.` with exact thresholds/formulas for 1:1 `spectest` traceability); (3) **Context Boundaries** (boundary rationale plus competing options under `hypothetical`); (4) **Read Consumers & SLAs**; (5) **Open Decisions** (optional when stakeholders pause discovery with unresolved questions; `eventsalsa-spec-workflow` Gate 1 and `eventsalsa check-specs -level strict` block entering implementation while any open decisions remain).
