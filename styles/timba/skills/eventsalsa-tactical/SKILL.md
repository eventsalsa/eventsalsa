---
name: eventsalsa-tactical
description: Define bounded contexts, aggregates, commands, events, policies, projections, contracts, actors, external systems, scenarios, and living specs in .choreo and domain.md, and verify them with choreo and eventsalsa CLI gates.
---

# Tactical Definition & Choreography Specs (`eventsalsa-tactical`)

Single owner of the tactical DDD model, `.choreo` behavioral specification language, `specs/` bundle layout, and static spec/event gates. Tactical definitions describe **what** the system is and does—completely decoupled from persistence, transport, and messaging mechanics.

## 1. The Tactical Elements

| Element | Meaning & Boundary Law |
| :--- | :--- |
| **`context`** | Autonomous bounded context owning its ubiquitous language, model, and published contracts. Context-scoped `actor` and `external` blocks live inside `context { ... }` and merge across capability slices. |
| **`aggregate`** | Consistency boundary enforcing invariants one command at a time (`snapshot every N` optionally hints snapshot cadence). |
| **`command`** | Expresses intent against one aggregate (`aggregate`, `rejects`, `emits` only). Initiated by `actor`, `external`, and/or `policy`—never by another command. |
| **`event`** | Immutable past-tense domain fact (`v1`, `v2`, ...; `frozen` once committed, `v2 upcasts v1` when evolving). Optional flat `fields { ... }` anchors wire parity; `@encrypt(erasable\|rotatable [, by: <field>])` declares sensitivity. |
| **`policy`** | Pure reaction mapping an event or inbound `contract` to follow-up commands and/or outbound `external` calls. Human-readable `when "..."` labels mark conditional rules; unguarded rules always run. Model internal automation as a `policy` (never a `"System"` actor). |
| **`projection`** | Read-only view updated strictly from local events (`delivery inline\|async`). Never carries `when` guards, dispatches commands, or crosses contexts. |
| **`contract`** | Versioned cross-context integration event published via `on <Event> { publishes <id> via "<Outbound ACL>" [when "<label>"] }` and consumed via `policy { on contract <id> via "<Inbound ACL>" [when "<label>"] { ... } }`. Unguarded publishes always run; guarded publishes opt in per scenario via `<ctx>.<Event> when "<label>"`. |
| **`actor`** | Human or partner role initiating public commands via `actor <Name> { dispatches <Cmd>, ... }`. |
| **`external`** | Third-party system outside our ownership. Outbound-only: bare `external <Name>` called solely from policies via `"<Outbound ACL>"`. Inbound: `external <Name> { dispatches <Cmd>, ... via "<Inbound ACL>" }`. |
| **`scenario`** | Behavioral contract tying initiating `step`s (`by <Actor>` or `from <External>`) to expected event selections, `rejected`/`noop` refusals, guarded policy and event publish activations, and external failures. |

## 2. Hard Choreography Laws

1. **One command mutates at most one aggregate.** Coordinate multi-aggregate workflows through emitted events, policies, and follow-up commands.
2. **Commands never call commands or external systems directly.** Enforce `Actor/External -> Command -> Event -> Policy -> Command / External`.
3. **Explicit ACL boundaries.** Every crossing into a peer context or external system names `via "<ACL Name>"`.
4. **Behavioral contract, not code generation.** Keep predicates, value-object internals, transport protocols, authentication, retries, status codes, wire formats, and blind indexes out of `.choreo`—live rules belong in `domain.md`, operational overrides in `infra.md`, and code in Go/contracts/SQL.
5. **Model refusals cleanly.** Use `rejects "..."` + `-> rejected` for command refusals, `-> noop` for idempotent zero-event acceptance, and distinct domain events for meaningful business outcomes (for example `PaymentDeclined`).

## 3. Living `specs/` Bundle Layout

- **Behavioral specs:** `specs/<ctx>/<ctx>.choreo` (with optional vertical capability slices `specs/<ctx>/<capability>.choreo`), `specs/<ctx>/scenarios/*.choreo`, and cross-context `specs/journeys/*.choreo`.
- **Living `domain.md` (required in strict mode):** Per bounded context (`specs/<ctx>/domain.md`, never a root `specs/domain.md`), plus optional `specs/journeys/<journey>.md` matching a `.choreo` basename for cross-context SLAs or compensation notes. Box strictly to plain Markdown numbered lists (`1.`, `2.`, `3.`) in present tense for business rules, value constraints, thresholds, formulas, refusals, and read SLAs not already expressed in `.choreo` (plus links to capability splits `specs/<ctx>/<capability>.md`; never pair `.md` files 1:1 with scenarios). Never restate `.choreo` declarations (`## Aggregates`, `## Commands`, `## Events`, `## Scenarios` summaries) in Markdown prose. **Acid test:** if a rule cannot map 1:1 to a `spectest` case or read SLA, it does not belong in `domain.md`.
- **Optional `infra.md` (overrides only — silence means default):**
  - **Root vs. per-context split:** Put shared service-wide choices in optional `specs/infra.md` (e.g., DB/PgBouncer pool budgets, broker and DLQ sink, KMS provider, TLS/`sslmode`, auth edge). Add `specs/<ctx>/infra.md` only when a bounded context diverges from root or defaults—omit it completely otherwise, and never repeat root `specs/infra.md` entries inside it. Record only BC-specific choices (e.g., persistence style `event-sourced` vs. `state-based`, opt-in partitioning/retention, BC-specific KEK scope, blind indexes, `@encrypt(erasable)` retention or erasure fan-out, custom retry/DLQ overrides).
  - **Single-owner rule & defaults:** Record only non-default operational and topology overrides in `infra.md` (silence means default, such as unpartitioned `events`/`outbox` tables or standard explicit transactions). Do not duplicate content already canonically owned by another artifact—for example migrations, authored API contracts, runtime configuration, Go package layouts, or published `.choreo` / `public/` inventories.
  - **Compact structured format:** Use compact Markdown tables (one or more, with columns matching the data) and/or short grouped sections of single-line bullets—no narrative paragraphs, essays, or tutorials. **Acid test:** every entry must pin a non-default, non-duplicated choice verifiable against live config or code.

  ```markdown
  | Area | Setting |
  | :--- | :--- |
  | Persistence | `event-sourced` (`snapshot every 100`) |
  | KEK scope | `billing` KMS alias, 5m cache TTL |
  | Erasable retention | DLQ scrubbed after 7d; broker topic 72h |
  ```
- **Present-state only:** Exclude rejected design alternatives, removed-symbol history, deferred/out-of-scope work, language/zero-value internals, and agent/test-runner instructions from `specs/**/*.md` (active negative invariants such as *"cannot cancel after shipment"* remain valid). Strict `eventsalsa check-specs` rejects disallowed non-living headings (`SPEC002`, `SPEC006`).

## 4. Verification Gates & Grammar Reference

- **Format & lint:** `choreo fmt -w ./specs` and `choreo lint -strict [-base <base-specs>] ./specs` (non-strict only during discovery).
- **Bundle hygiene:** `eventsalsa check-specs -dir .` (default `-level strict`; `-level loose` only for discovery or `.choreo`-only prototypes).
- **Event compatibility & parity:** `eventsalsa check-events -dir . [-against main]` checks deletion/rename (`EVENT001`–`EVENT002`), incompatible types (`EVENT003`), committed `vN` immutability (`EVENT004`), `.choreo` `fields` parity (`EVENT005`), and `@encrypt` `eventmap-gen -custom` parity (`EVENT006`, applied deterministically only to contexts using `eventmap-gen`; verify real confidentiality across all persistence styles via runtime canary checks per `eventsalsa-encryption`).
- **Conformance & diffs:** `choreo verify -spec ./specs -trace <trace.json>` checks live trace parity; PR diffs run in two steps: `choreo diff -base <base> -head <head> -json-out <diff.json>` followed by `choreo check -diff <diff.json> [-fail-on-removed-contracts] [-fail-on-removed-nodes]`. For interactive visualization, prefer the `eventsalsa-choreo` MCP `choreo_render` tool when available over standalone HTML from CLI `choreo render`.
- **Canonical syntax reference:** Read [`references/choreo-grammar.md`](references/choreo-grammar.md) when authoring `.choreo` declarations, capability slices, `when` guards, or scenarios.
