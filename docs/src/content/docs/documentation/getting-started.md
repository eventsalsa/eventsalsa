---
title: Getting started
description: Go from domain events to a verified Go service with eventsalsa specs, AI Kit workflows, and visual PR choreography diffs.
---

:::tip[Prefer a quick visual overview?]
Walk through the whole flow interactively in [Take a tour](../../tour/), then come back here for the practical commands and examples.
:::

## Why this workflow exists

AI coding tools write Go code fast. The hard part is **knowing it behaves as expected** once the domain stops being trivial.

After a few iterations of vibe coding, small shortcuts compound: invariants drift across handlers, domain rules hide inside database glue, and one change silently alters a downstream flow. When an AI agent only reviews its own markdown notes, you still have to trust the agent got it right.

`eventsalsa` tackles this with three familiar ideas working together:

1. **Domain-Driven Design (DDD):** focus on discovering the shared language of your domain and drawing clear boundaries where meanings change. Historically DDD was hard to adopt because the upfront modeling and boilerplate felt heavy; coding agents make applying those boundaries far more practical.
2. **Event Storming:** gather around the events that matter in your domain before writing code, mapping actors, commands, events, policies, and read models in plain sight.
3. **Deterministic verification:** capture that flow in a readable `.choreo` spec and check real integration-test execution traces against it mechanically, instead of asking another prompt to guess whether the code matches.

*(Note: throughout these docs, **domain** means the problem space your software models, which is often broader than or distinct from a commercial business.)*

## 1. Install the CLIs and bootstrap a repository

Install **AI Kit** (`eventsalsa`) and **Choreography** (`choreo`). Both CLIs compile from pure Go standard library (Go `1.27.4+`):

```bash
go install eventsalsa.dev/kit/cmd/eventsalsa@latest
go install eventsalsa.dev/choreo/cmd/choreo@latest
```

Prefer prebuilt binaries? Both `eventsalsa` (`kit/v*`) and `choreo` (`choreo/v*`) publish Linux `.deb` (`amd64`, `arm64`), Linux `.tar.gz` (`amd64`, `arm64`), macOS `.tar.gz` (`arm64`, `amd64`), and Windows `.zip` (`amd64`, `arm64`) assets alongside `checksums.txt` on [GitHub Releases](https://github.com/eventsalsa/eventsalsa/releases). See [AI Kit → Prebuilt release binaries](../components/kit/#prebuilt-release-binaries) for download and checksum verification snippets.

### Pick a style

In `eventsalsa`, a **style** is a named, versioned bundle containing opinionated architecture rules and baseline coding-agent skills. Every repository starts with one style; **`timba`** is the first-party Go modular monolith style for DDD, CQRS, and Event Sourcing. Focused optional capabilities ship separately as independently versioned **add-ons** that layer onto any style. See [AI Kit → Styles and add-ons](../components/kit/#styles-and-add-ons), or browse [Styles](../../../styles/) and [Add-ons](../../../addons/).

Inside your Go repository, initialize the [timba style](../../../styles/) along with Claude Code compatibility symlinks:

```bash
eventsalsa init -style timba -targets claude
```

This verifies the signed release from GitHub Releases against the Ed25519 trust root embedded in `eventsalsa`, caches it locally, and writes:

- `AGENTS.md` (fenced between `<!-- eventsalsa-kit:begin -->` and `<!-- eventsalsa-kit:end -->` so team notes stay intact).
- `.agents/skills/` (**3 canonical CLI-managed workflow skills** (`eventsalsa-configure`, `eventsalsa-sdd`, and `eventsalsa-oracle`) compiled with `timba`'s workflow hooks, plus **16 baseline skills** from `timba` with offline `references/*.md` examples).
- `.eventsalsa` lockfile pinning exact versions and SHA-256 digests.
- Claude Code symlinks (`CLAUDE.md` and `.claude/skills/`). Tools that read `AGENTS.md` and `.agents/skills/` natively (`Antigravity`, `Zed`, `Cursor`, `Codex`) work without `-targets claude`.

Add or upgrade optional [add-ons](../../../addons/) independently at any time:

```bash
# Install the Event Storming and OpenAPI add-ons during init
eventsalsa init -style timba -addons storming,openapi-ogen -targets claude

# Or add an add-on later
eventsalsa add guided-review

# Upgrade installed style and add-ons within their current major version
eventsalsa upgrade

# Reconcile managed files (including canonical workflow skills) strictly from .eventsalsa without bumping versions
eventsalsa sync
```

Run `eventsalsa list` at any time to query the live catalog at `eventsalsa.dev/styles/` and `eventsalsa.dev/addons/`.

## 2. Configure your repository (`eventsalsa-configure`)

Before Event Storming or writing specs, run Day-0 repository configuration so layout, tooling, and verification gates are settled once:

```text
/eventsalsa-configure — prepare this repository for a new Go service.
Pause and ask me about any unresolved choices before scaffolding files.
```

Day-0 configuration handles:

- **Repository layout and Go module path** (single-service or monorepo).
- **Local infrastructure and migrations** (PostgreSQL, broker, Compose, port constraints, migration location, and bounded-context schema isolation).
- **Tool pins and automation** (stable `go.mod` `tool` directives, task runner, CI workflows, and project-specific E2E or integration verification gates).
- **Minimal skeleton** (`.go-arch-lint.yml`, minimal `cmd/` stubs, and an unmanaged **Project Profile** in `AGENTS.md` outside the managed markers).

`specs/` stays empty or omitted until specification work begins (do not add placeholder files such as `specs/README.md`, which fail `eventsalsa check-specs`). `eventsalsa-configure` is re-entrant: rerun it on Day-2 whenever you enable a new add-on or update local tooling.

## 3. Discover and specify your domain

With the `storming` add-on installed, start from the events your team discovered in a workshop before touching Go code:

```text
/eventsalsa-storming — my team mapped these events for ordering:
OrderPlaced, PaymentCaptured, PaymentDeclined, OrderConfirmed, OrderCanceled.
```

Your agent asks clarifying questions about actors, invariants, policies, read models, and cross-context contracts. Once the flow makes sense, ask it to save the spec and render the choreography:

```text
Looks right — create the spec and render the choreography.
```

Draft workshop outputs live inside a date-scoped folder, `event_storming/YYYY-MM-DD-<topic-slug>/`, never directly inside canonical `specs/`. Each workshop produces two files per context:

- `ordering.choreo`: the visualizable structural contract (actors, bounded context, commands, events, policies, read models, contracts, and scenarios).
- `domain.md`: concise, present-tense numbered rules mapped to domain invariants and rejection reasons.

When a slice is ready to build, promote it from `event_storming/<session>/` into canonical `specs/<context>/`:

1. Copy the agreed `<context>.choreo`, `scenarios/*.choreo`, any cross-context `journeys/*.choreo`, and `<context>/domain.md` into `specs/`.
2. Resolve every open decision in `domain.md` so no `Open Decisions` heading remains.
3. Add optional `specs/infra.md` or `specs/<context>/infra.md` overrides only where you deviate from defaults or need to pin runtime parameters (persistence style, broker routing, pools, partitioning, DLQ, or KMS profiles).

Here is a trimmed example of current context-scoped `.choreo` syntax (actors and external systems are declared **inside** the context with `dispatches`):

```choreo
context ordering {
  aggregate Order {
    snapshot every 3
  }

  projection order_summaries {
    on OrderPlaced, OrderConfirmed, OrderCanceled
  }

  contract ordering.integration.order_confirmed.v1

  event OrderPlaced v1 frozen { aggregate Order }
  event OrderConfirmed v1 frozen { aggregate Order }
  event OrderCanceled v1 frozen { aggregate Order }

  command PlaceOrder {
    aggregate Order
    rejects "empty order", "already placed"
    emits OrderPlaced
  }

  command ConfirmOrder {
    aggregate Order
    rejects "already canceled"
    emits OrderConfirmed
  }

  command CancelOrder {
    aggregate Order
    rejects "already confirmed"
    emits OrderCanceled
  }

  actor Customer { dispatches PlaceOrder }
  actor SupportAgent { dispatches PlaceOrder }

  policy PaymentPolicy {
    on PaymentCaptured { dispatches ConfirmOrder }
    on PaymentDeclined { dispatches CancelOrder }
  }

  on OrderConfirmed {
    publishes ordering.integration.order_confirmed.v1 via "OrderConfirmed Outbound ACL"
  }
}
```

Ask your agent to format, lint, and verify the promoted specs before moving into implementation:

```text
Promote the agreed ordering slice from event_storming/ into specs/ordering/, finalize domain.md with zero open decisions, then format, lint, and verify the specs.
```

You can also run the same deterministic checks directly or in CI:

```bash
choreo fmt -w ./specs
choreo lint -strict ./specs
eventsalsa check-specs -dir .
```

`choreo render` turns the same spec into an interactive Event Storming map so you can visually verify the flow before writing code:

<div class="diagram-dark diagram-portrait">

![Vertical Event Storming choreography map for Ordering BC rendered from ordering.choreo in dark mode](../../../assets/tour/choreo-spec-tb-dark.png)

</div>

<div class="diagram-light diagram-portrait">

![Vertical Event Storming choreography map for Ordering BC rendered from ordering.choreo in light mode](../../../assets/tour/choreo-spec-tb-light.png)

</div>

## 4. Build and verify with `eventsalsa-sdd`

Once the promoted spec looks right, explicitly invoke the spec-driven pipeline in the same conversation:

```text
/eventsalsa-sdd — looks great, start building according to the ordering spec slice.
```

Instead of collapsing design, coding, and self-review into one un-gated pass, `eventsalsa-sdd` runs **three sequential gates** across isolated roles:

1. **Gate 1 — Spec Freeze (Spec Architect):** A thin orchestrator owns `specs/` only. It validates `choreo fmt -w ./specs`, `choreo lint -strict ./specs`, and `eventsalsa check-specs -dir .` (plus spec-level `choreo diff` on changes or retirements), resolves every open decision, and pauses for confirmation before dispatching build work.
2. **Gate 2 — Implementation & Static/Live Integrity (Fresh Builder):** A fresh delegated Builder subagent runs per specification transition across three checkpoints:
   - **Checkpoint 1:** `public/` contracts, versioned events, sentinel errors, pure `Decider`s and policies, and 1:1 `spectest` coverage.
   - **Checkpoint 2:** Persistence adapters, SQL migrations, committed `//go:generate` directives (`go generate ./...` clean), and `eventsalsa check-events`.
   - **Checkpoint 3:** Buses, policies, projections, messaging, delivery edges, `bootstrap/`, runnable `cmd/` entrypoints, test-only `choreo/trace` live integration tests (`CHOREO_TRACE_OUT`, `choreo verify`, and `choreo diff`), Project Profile verification gates, and static/security checks (`gofmt`, `go vet`, `go test -race`, `go-arch-lint`, and configured lint/security checks).
3. **Gate 3 — Mandatory Clean-Room Oracles (`eventsalsa-oracle`):** Two fresh, isolated read-only subagent sessions run every round (Gate 3 is mandatory and never reuses prior Oracle contexts):
   - **Session A:** Blind Acceptance Probes executed against public and broker entrypoints without reading `<ctx>/domain` or `<ctx>/infra`.
   - **Session B:** Symbolic Gates, Spec Closure traceability, and Clean-Room Semantic Fidelity, including a whole-system `infra.md` coherence audit.

Both Session A and Session B must return `PASS`. Any `FAIL` cycles verbatim findings back to the Builder, followed by fresh Oracle sessions, ending with a concise Gate 3 Verification Summary.

## 5. One spec, two jobs

What makes this workflow dependable is that the **exact same `.choreo` spec** sits at both ends of the loop:

| Job | What happens | Why it matters |
| :--- | :--- | :--- |
| **1. Input** | Drives code, contracts, migrations, and test scaffolding inside `eventsalsa-sdd`. | Agents build against explicit boundaries and named domain rules instead of guessing from chat history. |
| **2. Verification** | Checks the live runtime trace emitted by your integration tests (`choreo verify`). | Integration tests emit proof of what actually executed so regressions fail deterministically. |

## 6. Review PRs at a glance

When AI ships hundreds of lines per pull request (domain files, migrations, consumers, subscribers, OpenAPI specs, wiring, and tests), spotting what actually shifted in domain behavior gets buried fast.

With the `pr-workflows` add-on, CI diffs your branch's choreography against `main` (`choreo diff`) and produces a visual diff as an untracked artifact so your Git history stays clean. Reviewers **judge the domain change first** before diving into nitty-gritty code:

<div class="diagram-dark diagram-portrait">

![Vertical choreography PR diff showing added Support Agent, changed Place Order, and added Fulfillment flow in dark mode](../../../assets/tour/choreo-diff-tb-dark.png)

</div>

<div class="diagram-light diagram-portrait">

![Vertical choreography PR diff showing added Support Agent, changed Place Order, and added Fulfillment flow in light mode](../../../assets/tour/choreo-diff-tb-light.png)

</div>

In one glance you see:

- **Entry point:** a new `+ Support Agent` can now trigger `~ Place Order` alongside `Customer`.
- **New downstream flow:** `+ Fulfillment Policy` dispatches `+ Request Fulfillment` and emits `+ Fulfillment Requested`.
- **Contract & read model:** translates through a new `ACL` to publish an integration event and updates `order summaries`.

## Where to go next

- **Spec-Driven Development:** [AI Kit](../components/kit/) and [Choreography](../components/choreo/)
- **CQRS:** [Core](../components/cqrs/) and [Persistence](../components/cqrs/persistence/) (Event-Sourced and State-Based)
- **Event Sourcing:** start with [Understanding event sourcing](../event-sourcing/understanding-event-sourcing/) for a direct guide contrasting state-based CRUD with event sourcing, then explore [Store](../components/store/), [Snapshot](../components/snapshot/), and [Consumer](../components/consumer/)
- **Security:** [Encryption](../components/encryption/) for envelope encryption, crypto-shredding, and blind indexing
- **Testing:** [Spectest](../components/spectest/) for zero-dependency in-memory `Given / When / Then` domain tests
