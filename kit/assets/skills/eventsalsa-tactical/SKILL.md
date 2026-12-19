---
name: eventsalsa-tactical
description: Tactical DDD concepts (Bounded Context, Aggregate, Command, Event, Policy, Read Model, Contract, ACL, External), functional Decider[S, E], exported sentinels, spectest, and Event-Sourced vs. State-Based selection.
---

# Tactical DDD & Pure Domain Models (`eventsalsa-tactical`)

Maps tactical domain modeling concepts into pure, deterministic Go domain packages (`<ctx>/domain`).

## 1. Tactical Building Blocks

- **Bounded Context:** Autonomous domain boundary owning its ubiquitous language, aggregates, policies, read models, and `*/public` contracts. Contexts never import another context's `<ctx>/domain` or `<ctx>/infra`.
- **Aggregate:** Consistency boundary enforced by one command at a time; at most one aggregate mutates per database transaction. Coordinate multi-aggregate workflows asynchronously through committed events triggering domain policies that issue follow-up commands.
- **Command & Event:** Commands express intent (`public` from an external actor or partner system, or internal from a policy); events record immutable domain facts in past tense using directory-versioned packages (`events/v1`, `v2`, ...) with canonical struct names.
- **Policy:** Pure reaction function mapping a domain event (or translated inbound contract notice) to zero or more follow-up commands or outbound effects—never mutating another aggregate directly inside the originating command handler.
- **Read Model / Projection:** Read-only view updated from local events (`inline` in the same transaction or `async` behind checkpoints); projections never trigger commands or cross context boundaries.
- **Published Contract, ACL & External System:** Cross-context communication uses immutable versioned contracts translated at Outbound and Inbound Anti-Corruption Layers (ACLs). Third-party APIs, gateways, and webhook senders are modeled outside bounded contexts and reached asynchronously from policies via injected `<ctx>/infra` gateway adapters (Outbound ACLs) or authenticated webhook handlers (Inbound ACLs).

## 2. Functional `Decider[S, E]` & Pure Domain Code

1. **Dependencies:** Keep `<ctx>/domain` strictly pure—Go standard library, own `<ctx>/domain` subpackages (such as `events/vN`), and an optional minimal Shared Kernel (immutable value primitives only), plus `eventsalsa.dev/spectest` in `*_test.go`. Zero SQL, broker, HTTP, KMS, or `choreo` imports.
2. **`Decider[S, E]` (`eventsalsa.dev/cqrs/persistence`):** Implement pure `Initial(id string) S` and `Evolve(state S, event E) S` on `Decider[S, E]`, paired with per-command `decide func(state S, cmd C) ([]E, error)` passed to `persistence.NewCommandHandler[S, E, C](adapter, idOf, decide)`. Pass generated IDs and timestamps via commands so transitions stay deterministic. Return `nil, nil` on idempotent no-ops so persistence skips empty writes.
3. **Exported domain sentinels:** Declare business refusals as package-level exported `errors.New(...)` sentinels inside `<ctx>/domain` (for example `ErrEmptySelection`, `ErrAlreadyApproved`) so bus error classifiers map them cleanly without leaking transport status codes into the domain.
4. **Pure domain policies:** Express intra-context event reactions and cross-context notice reactions as pure functions returning follow-up commands (or `nil`/empty when no reaction applies), keeping broker decoding, external transport clients, and `command.Bus.Dispatch` inside `<ctx>/infra`.

## 3. Deterministic Verification (`spectest`)

- Verify transitions, boundary thresholds, idempotent no-ops, and sentinel errors in memory with `spectest.For(t, initial, evolve)`.
- Maintain **1:1 traceability** from every plain Markdown numbered rule, threshold, formula, and refusal in the governing `specs/<ctx>/domain.md` closure (context, linked capability files, and journey notes) to explicit `spectest` cases (`Then` / `ThenErrorIs`).

## 4. Event-Sourced vs. State-Based Selection

- **Event-Sourced (`eventsalsa-event-sourcing`):** Choose when full audit history, temporal replay, immutable append-only facts, or rebuilding multiple projections from history matters (`FromEventRepository` or `cqrspostgres.NewSnapshotAdapter`).
- **State-Based (`eventsalsa-state-based`):** Choose when current relational state suffices (`FromStateRepository` + `persistence.StateRepository[S]`, or `persistence.NewAdapter` inside `pgx.BeginFunc` with optimistic row versioning `WHERE version = $N` and a transactional outbox when publishing integration contracts).
