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
3. **Deterministic verification:** capture that flow in a readable `.choreo` spec and check real integration-test execution traces against it mechanically—not by asking another prompt to guess whether the code matches.

*(Note: throughout these docs, **domain** means the problem space your software models—which is often broader than, or distinct from, a commercial business.)*

## 1. Install the CLIs and bootstrap a repository

Install **AI Kit** (`eventsalsa`) and **Choreography** (`choreo`). Both CLIs compile from pure Go standard library (Go `1.27.4+`) or install from prebuilt releases under `kit/v*` and `choreo/v*`:

```bash
go install eventsalsa.dev/kit/cmd/eventsalsa@latest
go install eventsalsa.dev/choreo/cmd/choreo@latest
```

Inside your Go repository, run `eventsalsa init`:

```bash
eventsalsa init
```

That writes a layout-neutral baseline your coding agent reads natively:

- `AGENTS.md` — tactical-to-interpretation rules and universal architectural invariants (between managed `<!-- eventsalsa-kit:begin -->` / `<!-- eventsalsa-kit:end -->` markers so team notes below stay intact).
- `.agents/skills/` — **14 baseline skills** (plus offline idiomatic `references/*.md` examples), including `eventsalsa-tactical`, `eventsalsa-boundaries`, `eventsalsa-runtime-config`, `eventsalsa-cqrs`, `eventsalsa-event-sourcing`, `eventsalsa-state-based`, `eventsalsa-query-builder`, `eventsalsa-messaging`, `eventsalsa-encryption`, `eventsalsa-choreo-trace`, `eventsalsa-configure`, `eventsalsa-sdd`, `eventsalsa-oracle`, and `eventsalsa-refactoring`.

If you use Claude Code, add compatibility symlinks (`CLAUDE.md` and `.claude/skills/`):

```bash
eventsalsa init -targets claude
```

Add optional integrations only when your service needs them:

```bash
# Recommended bundle: dlq, fx, github-ci, pr-workflows, proto-buf, schema-isolation, testing-e2e
eventsalsa init -packs recommended

# Pick individual add-ons (for example Event Storming + OpenAPI)
eventsalsa init -addons storming,openapi-ogen
```

Run `eventsalsa list` at any time to inspect the skills, packs, and add-ons compiled into your CLI.

## 2. Discover and specify your domain

With the `storming` add-on installed, start from the events your team discovered in a workshop—before touching Go code:

```text
/eventsalsa-storming — my team mapped these events for ordering:
OrderPlaced, PaymentCaptured, PaymentDeclined, OrderConfirmed, OrderCanceled.
```

Your agent asks clarifying questions about actors, invariants, policies, read models, and cross-context contracts. Once the flow makes sense, ask it to save the spec and render the choreography:

```text
Looks right — create the spec and render the choreography.
```

This writes two companion files inside `event_storming/`:

- `ordering.choreo` — the visualizable structural contract (actors, bounded context, commands, events, policies, read models, contracts, and scenarios).
- `domain.md` — concise, present-tense numbered rules mapped to domain invariants and rejection reasons.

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

Format and validate specs before moving into implementation:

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

## 3. Build and verify with `eventsalsa-sdd`

Once the spec looks right, explicitly invoke the multi-stage workflow in the same conversation:

```text
/eventsalsa-sdd — looks great, start building according to the ordering spec slice.
```

Instead of collapsing design, coding, and self-review into one un-gated pass, the workflow advances through **isolated roles**:

1. **Spec Architect (Gate 1 — spec freeze):** Locks `specs/ordering/` (`.choreo`, `domain.md`, and optional `infra.md`) with zero open decisions and passing `choreo lint -strict` and `eventsalsa check-specs -dir .`.
2. **Builder subagent (Gate 2 — build & static integrity):** Implements the slice—pure `domain/` (`Decider`, sentinels, `spectest` unit tests), CQRS handlers, `public/` contracts, migrations, infra adapters (consumers, subscribers, projections, gateways), API with OpenAPI contracts, and integration tests—passing `go test -race`, `eventsalsa check-events`, and `go-arch-lint check`.
3. **Trace verification (`choreo verify`):** Runs the real integration tests against PostgreSQL and verifies the captured runtime trace directly against `specs/ordering/`.
4. **Oracle subagent (`eventsalsa-oracle`):** Runs independently from the Builder—probing public endpoints without reading implementation internals, then checking the code and diff to verify `specs/ordering/` is genuinely enforced (emitting a strict `PASS` or `FAIL` verdict).

Any `FAIL` cycles back to the Builder rather than waiving rules during verification.

## 4. One spec, two jobs

What makes this workflow dependable is that the **exact same `.choreo` spec** sits at both ends of the loop:

| Job | What happens | Why it matters |
| :--- | :--- | :--- |
| **1. Input** | Drives code, contracts, migrations, and test scaffolding inside `eventsalsa-sdd`. | Agents build against explicit boundaries and named domain rules instead of guessing from chat history. |
| **2. Verification** | Checks the live runtime trace emitted by your integration tests (`choreo verify`). | Integration tests become **first-class citizens**—they produce proof of what actually executed, making the whole system far more reliable. |

## 5. Review PRs at a glance

When AI ships hundreds of lines per pull request—domain files, migrations, consumers, subscribers, OpenAPI specs, wiring, and tests—spotting what actually shifted in domain behavior gets buried fast.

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
