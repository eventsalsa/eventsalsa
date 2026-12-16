---
name: eventsalsa-domain
description: Tactical domain modeling (aggregates, pure policies, sentinel rejections) and functional Decider implementation with spectest across event-sourced and state-based stores.
---

# Domain Modeling & Verification

## Tactical Definition

1. **Pure domain core:** Keep domain packages free of databases, message brokers, transports, serialization libraries, and sibling bounded contexts (Go stdlib, optional minimal Shared Kernel value primitives, and `eventsalsa.dev/spectest` in `*_test.go` only).
2. **One command -> one aggregate:** Scope every command and state transition strictly to a single aggregate instance. Express multi-aggregate and cross-context workflows asynchronously through committed domain events handled by domain policies that issue follow-up commands.
3. **Pure domain policies:** Model reactive business rules—both intra-context event reactions and cross-context notice reactions—as pure domain functions or policy types mapping a domain fact/notice struct to zero or more follow-up commands. Keep broker decoding and command dispatch inside `<ctx>/infra`.
4. **Exported sentinel rejections:** Represent domain refusals as plain exported `errors.New(...)` sentinels classified centrally on `command.Bus`, keeping transport and retry metadata off domain types.

## Implementation Interpretation

Implement domain behavior using `persistence.Decider[S, E]` (`eventsalsa.dev/cqrs/persistence`): pure `Initial(id string) S`, `Evolve(state S, event E) S`, and `Decide(state S, cmd C) ([]E, error)`, returning `nil, nil` on idempotent no-ops so persistence skips empty writes. Verify transitions and sentinel rejections deterministically in memory via `spectest.For(t, initial, evolve)`, passing IDs and timestamps on commands rather than reading clocks or randomness inside domain logic.

Choose persistence binding by architecture:

1. **Event-Sourced Path (`persistence.FromEventRepository` + `eventsalsa.dev/store`):**
   - Choose when streams need full event history, projections, or audit trails.
   - Isolate immutable domain events inside directory-versioned packages (`events/v1`, `events/v2`, ...) reusing canonical struct names (rather than suffixing names with `V2`), and guard schema evolution with `forge check-events`.
2. **State-Based Path (`persistence.FromStateRepository` + `persistence.StateRepository[S]`):**
   - Choose when current relational state suffices without an append-only event store.
   - Enforce optimistic concurrency via row versioning (`WHERE version = $N`) inside `StateRepository[S]` and forward returned domain events through a transactional SQL outbox.
