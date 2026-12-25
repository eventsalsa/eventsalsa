---
name: eventsalsa-storming
addon: storming
summary: Event Storming workshop for domain experts producing session-scoped .choreo specs & domain.md files
description: Guide domain experts and stakeholders from ideas to validated .choreo specs and living domain.md specifications.
---

# Event Storming Workshop -> `event_storming/`
Facilitate Event Storming with a domain expert or stakeholder—delivering two domain artifacts only: validated `.choreo` specification files and `domain.md` files, leaving infrastructure choices out of the workshop. Always write Event Storming outputs inside a dedicated session folder under `event_storming/`—**never** inside canonical `specs/`.

## Session Folder & Naming Standard
Name every workshop session folder using ISO-8601 date + lowercase kebab-case topic slug:

`event_storming/YYYY-MM-DD-<topic-slug>/`

- Example: `event_storming/2026-12-20-checkout-flow/`
- When running another session on the same topic and date, append a numeric suffix: `event_storming/2026-12-20-checkout-flow-2/`, `-3`, etc.
- Use lowercase ASCII letters, digits, and single hyphens for `<topic-slug>`.
- Inside the session folder, organize files as `<ctx>/<ctx>.choreo` (with context-scoped `actor` and `external` blocks inside `context { ... }`), `<ctx>/scenarios/<flow>.choreo`, `journeys/<saga>.choreo`, and `<ctx>/domain.md` (splitting large contexts by vertical capability `<ctx>/<capability>.md` linked from `<ctx>/domain.md`).
- Scope all formatting, linting, and rendering checks to **one session directory** (`event_storming/<session>/`), never `event_storming/` as a whole, so separate sessions do not trigger duplicate-declaration (`CHOREO002`) collisions.

## Tooling (`eventsalsa-choreo` MCP & CLI Fallback)
During active discovery, keep warning-level validation non-blocking so unfinished declarations or unresolved questions never stall exploration; always place `actor` and `external` declarations inside `context { ... }` blocks, because top-level `actor`/`external` declarations are always `CHOREO001` parse errors that fail `choreo_fmt`, `choreo_lint`, and `choreo_render` regardless of `strict`:

- **If the `eventsalsa-choreo` MCP server is available**, prefer its tools:
  - `choreo_grammar` for `.choreo` syntax lookup instead of guessing grammar rules.
  - `choreo_fmt` to format draft `.choreo` files in memory (it does not write to disk; write back `structuredContent.files[].formatted` when updating files).
  - `choreo_lint` (with `strict: false`) targeting the session directory or inline session files.
  - `choreo_render` to visualize the session map or a focused slice (e.g., one bounded context or scenario). **Proactively offer** to visualize the Event Storming map or parts of it so stakeholders review stickies and flows rather than DSL text.
  - **Path access caveat:** MCP `path`, `base_path`, and `output_path` require the server to be started with `-root <dir>`; otherwise pass inline `files: [{path, content}]`.
  - **Rendering caveat:** `choreo_render` rejects specs with lint **errors** (warnings do not block rendering). When rendering a partial inline slice, include all declarations that slice references (actors, externals, events, commands, contracts, or policies).
- **Visualization vs. CLI checks:** CLI `choreo render` produces standalone browser HTML, whereas MCP `choreo_render` opens the cleaner interactive `ui://choreo/viewer` MCP App inside the host. Even when `choreo fmt -w`, `choreo lint`, and `eventsalsa check-specs` run in shell, always call MCP `choreo_render` whenever the `eventsalsa-choreo` MCP server is available (passing `path` if `-root` is configured, or inline `files: [{path, content}]` if `path` fails due to missing `-root`). Use CLI `choreo render -input event_storming/<session> -output <file>.html` (with optional `-bundle-assets`, `-theme`, `-title`) only for offline file export or environments without the `eventsalsa-choreo` MCP server.
- **If the `eventsalsa-choreo` MCP server is unavailable**, fall back to the `choreo` CLI (`choreo fmt -w event_storming/<session>`, `choreo lint event_storming/<session>` without `-strict`, `choreo render -input event_storming/<session> -output <file>.html`) if installed, and `eventsalsa check-specs -specs event_storming/<session> -level loose` when CLI gates run in a repository.

## Conversation Rules & Session Flags
1. **No `.choreo` DSL in user conversation:** Never paste `.choreo` syntax or code snippets to the user—write `.choreo` strictly inside files/artifacts and offer visual renders instead.
2. **Short, concise replies:** Favor tight bullet points and focused questions; avoid long essays unless unavoidable or explicitly requested.
3. **Flags (combinable; default depth = Level 1):**
   - `narrow-scope`: Focus on one tight vertical slice or user flow rather than spreading across the whole domain.
   - `tutor`: Walk through Event Storming step by step in short jargon-free turns (**Events** -> **Actors & Commands** -> **Aggregates** -> **Policies**), optionally continuing later to Bounded Contexts, Contracts, ACLs, External Systems, and Read Models.

## Progressive Depth Levels (Default: Level 1)
1. **Level 1 *(default)*:** `context`, `command <Cmd> { emits <Ev> }`, `actor <Actor> { dispatches <Cmd> }` (inside `context { ... }`), `event <Ev> v1 { fields { ... } }` (flat types: `string`, `uuid`, `int64`, `float64`, `bool`, `timestamp`, `[]T`, `T?` / `optional<T>`), and direct `policy <Policy> { on <Ev> { dispatches <Cmd> } }`. Offer advancing when ready.
2. **Level 2:** Split Bounded Contexts (`context <name>`), declare context-scoped external systems (`external <Name>` bare for outbound-only, or `external <Name> { dispatches <Cmd> via "<Inbound ACL>" }` for inbound signals), bind every command/event to one `aggregate <Name>`, add `rejects "..."`, mark sensitive event fields with `@encrypt(erasable [, by: <field>])` or `@encrypt(rotatable [, by: <field>])` (keeping blind indexes out of `.choreo`—blind indexes belong in `infra.md`), read-only `projection <view> { on EvA, EvB }`, `contract <ctx>.integration.<name>.v1` (`on <Ev> { publishes <contract> via "<Ev> Outbound ACL" }` + `policy <Name> { on contract <contract> via "<Ev> Inbound ACL" { dispatches <Cmd> } }`), outbound gateway calls (`policy <Name> { on <Ev> { calls <External> via "<Outbound ACL>" } }`), and `scenario "<slug>" { step <ctx>.<Cmd> by <Actor>|from <External> [-> rejected|noop|Ev1[, Ev2]] [{ <step_rule>* }] }`.
3. **Level 3:** Mark stable events `frozen` (`v2 upcasts v1`), finalize `@encrypt(erasable|rotatable [, by: <field>])` field annotations (keeping blind indexes in `infra.md` rather than `.choreo`), split files cleanly within `event_storming/YYYY-MM-DD-<topic-slug>/`, and document sensitive-data or retention boundaries in `<ctx>/domain.md`.

## Hard Choreography Laws
1. **One command -> at most one aggregate:** Challenge immediately if one action mutates two independent **aggregates**—split it into separate commands rather than bundling multiple aggregate changes into one synchronous request; coordinate follow-up changes asynchronously via Domain Events -> Policies -> independent Commands.
2. **Commands never invoke commands:** Enforce `Actor -> Command -> Event(s) -> Policy -> Command` (never `Command -> Command` or `Actor -> Event`; a command may be dispatched by `actor`, `external`, and/or `policy`). Model automated steps via `policy` (never `"System"`/`"TheSystem"` actors). Keep external calls strictly on `policy` (`Event -> Policy -> calls External`, never `Command -> calls External`), and model asynchronous inbound external callbacks via `external <External> { dispatches <Cmd> via "<Inbound ACL>" }` starting a separate `step` in the scenario (while synchronous call/response inside one worker stays in the originating step).
3. **Pure boundaries & explicit denials:** `projection` only observes local events (never triggers actions or crosses contexts); cross-context flows use published `contract`s + inbound `policy { on contract ... }`; external systems stay outside bounded contexts via explicit `via "..."` ACL boundaries. Every scenario `step` names exactly one explicit initiator (`by <Actor>` or `from <External>`) matching a declared `dispatches` entry. Omit `-> ...` for deterministic single-event or zero-event success, select events explicitly (`-> Ev1[, Ev2]`) for multi-emit commands, and model refusals via `rejects "..."` + `step ... -> rejected` (no `{ ... }` body) and idempotent zero-event acceptance via `step ... -> noop` (no `{ ... }` body), keeping real domain failures as events (e.g. `PaymentDeclined`). Inside `{ ... }`, downstream rules use `<ctx>.<Cmd> -> Ev1[, Ev2]`, `<ctx>.<Cmd> -> rejected|noop`, `<ctx>.<Policy> when "<label>"` (opt-in activation of guarded policy rules; unguarded rules always run), `<ctx>.<External> -> rejected` (both ACL and external record `OutcomeRejected`, and the policy continues compensating siblings unless also marked `-> rejected`), and `<ctx>.<Policy> -> rejected`. Empty bodies, duplicate rules, unused rules, and unrequested branches fail loudly, and uncovered preview maps synthesize one distinct dashed path per uncovered declared actor and per uncovered declared external system.
4. **Direct policies, rules in `domain.md`:** Declare `policy <Name> { on <Ev> { dispatches <Cmd>; calls <External> via "..." } }` and `on <Ev> { publishes <Contract> via "..." }`; capture conditional thresholds, formulas, and branching predicates as plain Markdown numbered lists in `domain.md`.

## Canonical `.choreo` Reference
```text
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

  command RequestBooking {
    aggregate Booking
    rejects "invalid dates", "zero nights"
    emits BookingRequested
  }

  command RecordPaymentNotification {
    aggregate Booking
    emits BookingVerified
  }

  command ConfirmBooking {
    aggregate Booking
    emits BookingConfirmed
  }

  actor Guest {
    dispatches RequestBooking
  }

  external PaymentGateway {
    dispatches RecordPaymentNotification via "PaymentGateway Inbound ACL"
  }

  on BookingRequested {
    publishes booking.integration.booking_requested.v1 via "BookingRequested Outbound ACL"
  }

  policy PaymentPolicy {
    on BookingRequested {
      calls PaymentGateway via "PaymentGateway Outbound ACL"
    }
  }

  policy ConfirmationPolicy {
    on BookingVerified {
      dispatches ConfirmBooking
    }
  }
}

scenario "happy-booking" {
  step booking.RequestBooking by Guest
  step booking.RecordPaymentNotification from PaymentGateway
}

scenario "invalid-dates-rejected" {
  step booking.RequestBooking by Guest -> rejected
}
```

## Session `domain.md` Specs
Write concise present-tense `<ctx>/domain.md` files inside the session folder (splitting large contexts by vertical capability `<ctx>/<capability>.md` linked from `<ctx>/domain.md` alongside capability `.choreo` slices, and adding `journeys/<saga>.md` only for cross-context SLA/compensation notes—never pair `.md` files 1:1 with `scenarios/*.choreo`) covering: (1) **Ubiquitous Language** (terms, non-goals); (2) **Business Rules & Conditionals** (plain Markdown numbered lists `1.`, `2.`, `3.` with exact thresholds/formulas); (3) **Context Boundaries** (boundary rationale); (4) **Read Consumers & SLAs**; (5) **Open Decisions** (optional when stakeholders pause discovery with unresolved questions).
