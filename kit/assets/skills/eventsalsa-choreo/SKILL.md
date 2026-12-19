---
name: eventsalsa-choreo
description: .choreo specification grammar, specs/ bundle layout (actors.choreo, domain.md, optional infra.md, scenarios, journeys), choreo CLI (fmt/lint/verify/diff/check), and eventsalsa check-specs/check-events gates.
---

# Choreography Specs & `specs/` Bundle (`eventsalsa-choreo`)

Defines the `.choreo` behavioral specification language, the living `specs/` directory structure, and deterministic `choreo` / `eventsalsa` CLI gates.

## 1. `specs/` Bundle Structure

- **Behavioral `.choreo`:** Shared `actor` and `external` declarations in `specs/actors.choreo`, bounded contexts in `specs/<context>/<context>.choreo` (with optional capability slices `specs/<context>/<capability>.choreo`), flows under `specs/<context>/scenarios/*.choreo`, and multi-context sagas under `specs/journeys/*.choreo`.
- **Living `domain.md`:** Present-tense behavioral source of truth owned per bounded context (`specs/<context>/domain.md`, never a root `specs/domain.md`), plus optional `specs/journeys/<journey>.md` solely for cross-context SLA or compensation notes. Use **plain Markdown numbered lists (`1.`, `2.`, `3.`)** for business rules, thresholds, formulas, and refusals (documenting read freshness expectations separately for projection delivery and integration tests)—never PR changelogs, SQL/Go dumps, or unresolved open decisions at build handoff. Split large contexts by **vertical capability** (`specs/<context>/<capability>.md` alongside `<capability>.choreo` slices) linked from `specs/<context>/domain.md`; never pair `.md` files 1:1 with `scenarios/*.choreo`.
- **Optional `infra.md`:** Add `specs/infra.md` or `specs/<context>/infra.md` only when overriding runtime defaults or pinning non-traceable operational parameters (Event-Sourced vs. State-Based persistence per context, broker-routed intra-context policies vs. direct `consumer.Reactor`, broker/DLQ/partitioning profiles, `pg_partman`/snapshot retention, `pgxpool`/PgBouncer sizing, detached read stores, or KMS/KEK profiles).

## 2. Tactical Specification Grammar (`.choreo`)

- **Behavioral oracle, not code generation:** Keep runtime predicates, nested value-object structs, HTTP/gRPC route shapes, SQL codecs, and transaction boundaries in Go, contract schemas (such as Protobuf), and SQL; express branching in `.choreo` via distinct domain events, command `rejects`, and scenarios.
- **Grammar hygiene (`CHOREO004` / `CHOREO104`):** Keep read-only `projection <Name> { delivery inline|async; on ... }` distinct from side-effecting `policy <Name> { on <Event> { dispatches ...; calls ... } }`, outbound context contracts `on <Event> { publishes <contract> via "<Outbound ACL>" }`, and inbound contract rules `policy <Name> { on contract <contract> via "<Inbound ACL>" { dispatches ... } }`. Bind `public by <Actor>` strictly to external human or partner system roles (splitting commands when actor intentions diverge), and model internal automation with `policy`.
- **External systems (`external`):** Declare third-party APIs, gateways, and webhook senders strictly outside bounded contexts using `external <Name>` (`KindExternal`). Model outbound calls solely on policies (`policy <Name> { on <Event> { calls <External> [via "<Outbound ACL>"] } }`—direct `command -> external` calls fail `CHOREO004`), and model asynchronous inbound callbacks/webhooks as `command <Cmd> public from <External> [via "<Inbound ACL>"]`. Synchronous request/response calls inside a worker belong to the originating flow, while asynchronous webhooks start a separate `flow <ctx>.<Cmd> from <External>` grouped inside the scenario.
- **Rejections & `reaches`:** Model refusals with `rejects "..."` on commands and `flow <ctx>.<Cmd> by <Actor> -> rejected` (omitting `reaches`) in scenarios. Keep real domain failures as events (for example `PaymentDeclined`). Keep `reaches` declarations rooted on initiating public flows rather than synthetic internal command roots.

```text
actor Guest
external PaymentGateway

context booking {
  aggregate Booking { snapshot every 3 }
  projection booking_summaries { delivery inline; on BookingRequested, BookingVerified }
  contract booking.integration.booking_requested.v1

  event BookingRequested v1 frozen {
    aggregate Booking
    fields { booking_id: uuid; guest_id: uuid; nights: int64; promo_code: string? }
  }
  event BookingVerified v1 { aggregate Booking }

  command RequestBooking public by Guest {
    aggregate Booking
    rejects "invalid dates"
    emits BookingRequested
  }
  command RecordGatewayWebhook public from PaymentGateway via "PaymentGateway Webhook ACL" {
    aggregate Booking
    emits BookingVerified
  }

  on BookingRequested { publishes booking.integration.booking_requested.v1 via "BookingRequested Outbound ACL" }
  policy PaymentPolicy {
    on BookingRequested { calls PaymentGateway via "PaymentGateway Charge ACL" }
  }
}

scenario "happy-booking" {
  flow booking.RequestBooking by Guest -> succeeded {
    reaches booking.BookingRequested
    publishes booking.integration.booking_requested.v1
    calls PaymentGateway
  }
  flow booking.RecordGatewayWebhook from PaymentGateway -> succeeded {
    reaches booking.BookingVerified
  }
}

scenario "invalid-dates-rejected" {
  flow booking.RequestBooking by Guest -> rejected
}
```

## 3. CLI Verification & Linting Gates

- **Format & lint specs:** `choreo fmt -w ./specs` and `choreo lint -strict [-base <base-specs>] ./specs` (use non-strict `choreo lint` only during active Event Storming discovery).
- **Bundle hygiene (`eventsalsa check-specs`):** Run `eventsalsa check-specs -dir .` (default `-level strict`, enforcing `SPEC001`–`SPEC005`: path allowlist, zero `Open Decisions` headings, link validity / orphan splits / matching `journeys/<name>.md` and `.choreo` basenames, context symmetry, and `actors.choreo` placement). Pass `-level loose` only during discovery or `.choreo`-only prototypes.
- **Event compatibility & parity (`eventsalsa check-events`):** Run `eventsalsa check-events -dir . [-against main] [-discovery auto|eventmap-gen]` enforcing `EVENT001`–`EVENT006`: deleted/renamed events (`EVENT001`), removed/renamed wire keys (`EVENT002`), incompatible field types (`EVENT003`), committed `vN` immutability (`EVENT004`), `.choreo` `fields` wire parity (`EVENT005`), and `@encrypt` `eventmap-gen -custom` parity (`EVENT006`).
- **Conformance & diffs:** Run `choreo verify -spec ./specs -trace <trace.json>`, `choreo render`, `choreo diff -base <base> -head <head>`, and `choreo check -diff <diff.json> -fail-on-removed-contracts` (`choreo diff` accepts both `.choreo` spec paths and compiled trace JSONs).
