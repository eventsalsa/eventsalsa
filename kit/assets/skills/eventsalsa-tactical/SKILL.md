---
name: eventsalsa-tactical
description: Tactical DDD concepts (Bounded Context, Aggregate, Command, Event, Policy, Read Model, Contract, ACL, External), functional Decider[S, E], exported sentinels, spectest, and Event-Sourced vs. State-Based selection.
---

# Tactical DDD & Pure Domain Models (`eventsalsa-tactical`)

Maps tactical domain modeling concepts into pure, deterministic Go domain packages (`<ctx>/domain`).

## 1. Tactical Building Blocks

- **Bounded Context:** Autonomous domain boundary owning its ubiquitous language, aggregates, policies, read models, and `*/public` contracts. Contexts never import another context's `<ctx>/domain` or `<ctx>/infra`.
- **Aggregate:** Consistency boundary enforced by one command at a time; at most one aggregate mutates per database transaction (never via direct SQL or repository helpers writing to a second aggregate's table/stream inside the same transaction or hook). If two concepts must always change atomically together, they belong inside one aggregate boundary; otherwise coordinate them asynchronously through committed events triggering domain policies that issue follow-up commands.
- **Command & Event:** Commands express intent (triggered by an actor, an inbound external system via an Inbound ACL, or a policy—and the same command may be triggered by more than one); events record immutable past-tense domain facts (directory-versioned under `events/vN/` with canonical struct names when persisted; see `eventsalsa-event-sourcing`).
- **Policy:** Pure reaction function mapping a domain event (or translated inbound contract notice) to zero or more follow-up intents—never mutating another aggregate directly inside the originating command handler.
- **Read Model / Projection:** Read-only view updated from local events (`inline` in the same transaction or `async`); projections never trigger commands or cross context boundaries.
- **Actor:** Human or partner role initiating work against a bounded context's public commands.
- **Peer Bounded Context & Published Contract:** Owned bounded contexts exchange immutable versioned integration contracts (`contract ...`) translated at Outbound and Inbound Anti-Corruption Layers (ACLs).
- **External System & ACLs:** Third-party system outside our ownership and control. Every crossing passes through an ACL:
  - **Outbound ACL** (called from a policy): translates domain intent into the external contract and external failures into domain meaning.
  - **Inbound ACL** (at an ingress adapter): translates an external signal into a bounded-context command, or rejects or drops it before any command executes.
  - Production code (`<ctx>/infra/gateways/` for outbound gateways, ingress adapters in `delivery/` or `<ctx>/infra/`, wired through `bootstrap/`) owns all external transport clients, authentication, signature verification, status and error interpretation, retries, polling schedules, wire formats, and ACL translation (optionally documented in `infra.md`). Test suites wire real production adapters against local protocol stubs and never own external infrastructure or ACL logic.

## 2. Functional `Decider[S, E]` & Pure Domain Code

1. **Dependencies:** Keep `<ctx>/domain` pure stdlib, own subpackages (such as `events/vN`), and an optional minimal Shared Kernel (immutable value primitives only), plus `eventsalsa.dev/spectest` in `*_test.go`—zero SQL, broker, HTTP, KMS, or `choreo` imports.
2. **`Decider[S, E]` (`eventsalsa.dev/cqrs/persistence`):** Implement pure `Initial(id string) S` and `Evolve(state S, event E) S` on `Decider[S, E]`, paired with per-command `decide func(state S, cmd C) ([]E, error)` passed to `persistence.NewCommandHandler[S, E, C](adapter, idOf, decide)`. Pass generated IDs and timestamps via commands for determinism, and return `nil, nil` on idempotent no-ops so persistence skips empty writes.
3. **Exported domain sentinels:** Declare business refusals as exported sentinel errors distinguishable from infrastructure faults so bus error classifiers map them cleanly without leaking transport status codes into the domain.
4. **Pure domain policies:** Map events or notices to zero or more follow-up intents (commands or outbound effects), keeping decoding, transport clients, and dispatch in `<ctx>/infra/`.

## 3. Deterministic Verification (`spectest`)

- Verify transitions, boundary thresholds, idempotent no-ops, and sentinel errors in memory with `spectest.For(t, initial, evolve)`.
- Maintain **1:1 traceability** from every rule, threshold, formula, and refusal in the governing `specs/<ctx>/domain.md` closure (context, linked capability files, and journey notes) to explicit `spectest` cases (`Then` / `ThenErrorIs`).

## 4. Event-Sourced vs. State-Based Selection

- **Event-Sourced (`eventsalsa-event-sourcing`):** Choose when full audit history, temporal replay, immutable append-only facts, or rebuilding multiple projections from history matters.
- **State-Based (`eventsalsa-state-based`):** Choose when current relational state suffices (using a transactional outbox when publishing integration contracts).
