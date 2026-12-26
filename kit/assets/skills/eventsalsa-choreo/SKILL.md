---
name: eventsalsa-choreo
description: .choreo specification grammar, context-scoped specs/ bundle layout (<ctx>/<ctx>.choreo, domain.md, optional infra.md, scenarios, journeys), choreo CLI (fmt/lint/verify/diff/check), and eventsalsa check-specs/check-events gates.
---

# Choreography Specs & `specs/` Bundle (`eventsalsa-choreo`)

Defines the `.choreo` behavioral specification language, the living `specs/` directory structure, and deterministic `choreo` / `eventsalsa` CLI gates.

## 1. `specs/` Bundle Structure

- **Behavioral `.choreo`:** Bounded contexts in `specs/<context>/<context>.choreo` (with optional capability slices `specs/<context>/<capability>.choreo`), declaring context-scoped `actor` and `external` triggers directly inside `context { ... }` blocks (repeated blocks merge across capability slices in the same context), flows under `specs/<context>/scenarios/*.choreo`, and multi-context sagas under `specs/journeys/*.choreo`.
- **Living `domain.md`:** Present-tense behavioral source of truth owned per bounded context (`specs/<context>/domain.md`, never a root `specs/domain.md`), plus optional `specs/journeys/<journey>.md` solely for cross-context SLA or compensation notes. Use **plain Markdown numbered lists (`1.`, `2.`, `3.`)** for business rules, thresholds, formulas, and refusals (plus read freshness SLAs)—never PR changelogs, SQL/Go dumps, or unresolved open decisions at build handoff. Split large contexts by **vertical capability** (`specs/<context>/<capability>.md` alongside `<capability>.choreo` slices) linked from `specs/<context>/domain.md`; never pair `.md` files 1:1 with `scenarios/*.choreo`.
- **Optional `infra.md`:** Add `specs/infra.md` or `specs/<context>/infra.md` only when overriding runtime defaults or pinning non-traceable operational parameters (Event-Sourced vs. State-Based persistence per context, broker-routed intra-context policies vs. direct `consumer.Reactor`, broker/DLQ/partitioning profiles, partitioning/snapshot retention, `pgxpool`/PgBouncer sizing, detached read stores, or KMS/KEK profiles).

## 2. Tactical Specification Grammar (`.choreo`)

- **Behavioral oracle, not code generation:** Keep runtime predicates, nested value-object structs, HTTP/gRPC route shapes, SQL codecs, and transaction boundaries in Go, contract schemas (such as Protobuf), and SQL; express branching in `.choreo` via distinct domain events, policy `when` guards, command `rejects`, and scenarios.
- **Grammar hygiene (`CHOREO002` / `CHOREO003` / `CHOREO004` / `CHOREO102` / `CHOREO104`):** Keep read-only `projection <Name> { delivery inline|async; on ... }` distinct from side-effecting `policy <Name> { on <Event> [when "<condition>"] { dispatches ...; calls <External> via "<Outbound ACL>" } }`, outbound context contracts `on <Event> { publishes <contract> via "<Outbound ACL>" }`, and inbound contract rules `policy <Name> { on contract <ID> via "<Inbound ACL>" [when "<condition>"] { dispatches ... } }`. Policy rules accept `on <Event> when "<condition>"` and `on contract <ID> via "<ACL>" when "<condition>"` as declarative, human-readable guard labels (not executable expressions), keeping predicates in Go and `domain.md`. Unguarded rules represent unconditional fan-out and always run when their event or contract fires; `when "..."` marks conditional activation whose guards may be independent or overlapping. Use multiple `on <Event> when "..."` blocks inside a single policy to express distinct branches—actions within a single `on` rule are atomic under that rule's guard (`CHOREO002` flags duplicate `(event/contract, when)` keys in the same policy). Prefer distinct domain events when the *aggregate* owns the outcome fact; use `when "..."` when a policy decides based on event payload, contract data, or local policy checks. A projection's `on` clause has no `when` guard, so emit distinct events when downstream update semantics genuinely differ. A `command` block declares only `aggregate`, `rejects`, and `emits` (never `public`, `by`, or `from`). Declare triggers inside `context { ... }` with forward `dispatches` symmetric with `policy`: `actor <Name> { dispatches <Cmd>, ... }` for human or partner roles (splitting commands when actor intentions diverge) and model internal automation with `policy` (never `"System"` actors). Repeated `actor <Name>` / `external <Name>` blocks merge across capability slices in the same context; `CHOREO002` fires only on duplicate `dispatches <Cmd>` within the same `(bc, actor)` or `(bc, external)`. The same command supports dual/tri initiation (`actor`, `external`, and/or `policy` all dispatching it). Transport protocols, authentication, signature verification, status codes, retry schedules, polling intervals, and wire formats live in delivery/infrastructure adapters (and optionally `infra.md`), never in `.choreo`. `CHOREO003` catches unresolved references; `CHOREO004` requires scenario `by <Actor>` / `from <External>` to match a declared `dispatches` in that context (protecting policy-only commands from accidental edge exposure); `CHOREO102` flags unreachable commands (zero `actor`, `external`, or `policy` `dispatches`), empty `actor` blocks, and unused `external` declarations.
- **External systems (`external`):** Distinguish **actors** (human or partner roles initiating public commands), **peer bounded contexts** (owned contexts exchanging versioned `contract ...` definitions), and **external systems** (third-party systems outside our ownership and control). Declare external systems inside bounded contexts using `external <Name>` (`KindExternal`): use bare `external <Name>` for outbound-only integrations and `external <Name> { dispatches <Cmd>, ... via "<Inbound ACL>" }` for inbound signals translated into commands (or rejected or dropped before any command executes). Every boundary crossing declares an explicit `via "<ACL Name>"`: `external <Name> { dispatches <Cmd>, ... via "<Inbound ACL>" }`, `policy { calls <External> via "<Outbound ACL>" }`, `on <Event> { publishes <contract> via "<Outbound ACL>" }`, and `policy { on contract <ID> via "<Inbound ACL>" }`. Model outbound calls solely on policies (direct `command -> external` calls fail `CHOREO004`). `.choreo` records only the causal boundary crossing (external system, ACL name, resulting command or call, and outcome). Each inbound external signal starts a `step <ctx>.<Cmd> from <External>` grouped inside the scenario.
- **Scenarios (`step`), outcomes, guards & external failures:** Define scenarios as `scenario "<slug>" { step <ctx>.<Cmd> by <Actor>|from <External> [-> rejected|noop|Ev1[, Ev2]] [{ <step_rule>* }] }`. Every `step` requires exactly one explicit initiator (`by <Actor>` or `from <External>`) matching a declared `dispatches` entry in that bounded context (never policy-only commands). Omitting `-> ...` means the entry command succeeds; deterministic single-event or zero-event commands require no outcome or `{ ... }` body block. Commands declaring multiple `emits` require explicit event selection (`-> Ev1[, Ev2]`). Entry `-> rejected` and `-> noop` carry no `{ ... }` body (`rejects` is documentation only; exact sentinels are verified via `spectest`). Inside `{ ... }`, downstream rules use `<ctx>.<Cmd> -> Ev1[, Ev2]` (multi-emit selection), `<ctx>.<Cmd> -> rejected|noop`, `<ctx>.<Policy> when "<label>"` (opt-in activation of guarded policy rules; unguarded rules always run), `<ctx>.<External> -> rejected` (failing outbound external call where both ACL and external record `OutcomeRejected`, and the policy continues compensating siblings unless also marked `-> rejected`), and `<ctx>.<Policy> -> rejected`. Empty bodies, duplicate rules, unused rules, and unrequested branches fail loudly. Keep real domain failures as events (for example `PaymentDeclined`). Uncovered preview maps synthesize one distinct dashed path per uncovered declared actor and per uncovered declared external system.

```text
context booking {
  aggregate Booking { snapshot every 3 }
  projection booking_summaries { delivery inline; on BookingRequested, BookingVerified }
  contract booking.integration.booking_requested.v1

  event BookingRequested v1 frozen {
    aggregate Booking
    fields { booking_id: uuid; guest_id: uuid; nights: int64; promo_code: string? }
  }
  event BookingVerified v1 { aggregate Booking }

  command RequestBooking {
    aggregate Booking
    rejects "invalid dates"
    emits BookingRequested
  }
  command RecordPaymentNotification {
    aggregate Booking
    emits BookingVerified
  }

  actor Guest { dispatches RequestBooking }
  external PaymentGateway { dispatches RecordPaymentNotification via "PaymentGateway Inbound ACL" }
  external BankGateway // outbound-only

  on BookingRequested { publishes booking.integration.booking_requested.v1 via "BookingRequested Outbound ACL" }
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
  step booking.RecordPaymentNotification from PaymentGateway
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

## 3. CLI Verification & Linting Gates

- **Format & lint specs:** `choreo fmt -w ./specs` and `choreo lint -strict [-base <base-specs>] ./specs` (use non-strict `choreo lint` only during active Event Storming discovery).
- **Bundle hygiene (`eventsalsa check-specs`):** Run `eventsalsa check-specs -dir .` (default `-level strict`, enforcing `SPEC001`–`SPEC004`: path allowlist rejecting root `.choreo` files outside `<ctx>/` and `journeys/`, zero `Open Decisions` headings, link validity / orphan splits / matching `journeys/<name>.md` and `.choreo` basenames, and directory-to-`context` declaration symmetry across `specs/<ctx>/` and `<ctx>/*.choreo`; `actor`/`external` placement inside `context { ... }` is enforced by `choreo lint` as `CHOREO001`). Pass `-level loose` only during discovery or `.choreo`-only prototypes.
- **Event compatibility & parity (`eventsalsa check-events`):** Run `eventsalsa check-events -dir . [-against main] [-discovery auto|eventmap-gen] [-skip-encryption-parity]` enforcing `EVENT001`–`EVENT006`: deleted/renamed events (`EVENT001`), removed/renamed wire keys (`EVENT002`), incompatible field types (`EVENT003`), committed `vN` immutability (`EVENT004`), `.choreo` `fields` wire parity (`EVENT005`), and `@encrypt` `eventmap-gen -custom` parity (`EVENT006`, automatically skipped per context for confirmed State-Based contexts importing `eventsalsa.dev/cqrs/persistence` with zero `eventsalsa.dev/store` or `eventsalsa.dev/cqrs/persistence/postgres` imports or `eventmap-gen` directives; keep `-skip-encryption-parity` only as a manual escape hatch for custom non-eventsalsa persistence).
- **Conformance & diffs:** Run `choreo verify -spec ./specs -trace <trace.json>`, `choreo render`, and the two-step diff gate `choreo diff -base <base> -head <head> -json-out <diff.json>` → `choreo check -diff <diff.json> [-spec ./specs] [-fail-on-removed-contracts] [-fail-on-removed-nodes]` (`choreo check` does **not** accept `-base` or `-head`; `choreo diff` accepts both `.choreo` spec paths and compiled trace JSONs, and when comparing a `.choreo` spec against a trace JSON it automatically ignores runtime-only `metadata`, `mapping`, and `error` text; `choreo verify` enforces zero structural diff unless `-allow-unexercised` is set). For in-host interactive visualization, prefer MCP `choreo_render` (`ui://choreo/viewer`, passing inline `files` if `-root` is unset) over CLI `choreo render -output` (standalone browser HTML).
