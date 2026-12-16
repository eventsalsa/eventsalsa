---
name: eventsalsa-cqrs
description: CQRS write/read separation, bus registration, error classification, middleware ordering, immutable public contracts, and async policy causation.
---

# CQRS Boundaries, Classification & Causation

## Tactical Definition

1. **Write/read split:** Route state mutations through `command.Bus` (`error`) and thin UI/API/report reads through `query.Bus` (`query.Execute[R](ctx, bus, q)`). Execute at most one command intent per delivery or inbound ACL request, committing at most one aggregate mutation per transaction.
2. **Immutable public contracts:** Version published schemas, topic strings (`*.v1` -> `*.v2`), and transport routes (`v1` -> `v2`), introducing side-by-side Go packages (`public/commands`, `public/queries`, `public/events`) whenever wire shapes diverge.

## Implementation Interpretation

1. **Exact bus registration:** `command.Register` and `query.Register` match exact dynamic concrete types (`T` vs `*T`); register and dispatch consistent pointer/value types and guard against nil pointers.
2. **Error classification & middleware order:** Wrap domain sentinels with `command.Reject(err)` inside `command.WithErrorClassifier` so HTTP handlers (`command.IsRejected(err)`), `WithOnRejected`, and broker DLQs distinguish business refusals from transient failures. Mount middlewares outermost-first: `command.ObservabilityMiddleware` -> `command.RetryMiddleware` (with `RetryIf` matching transient faults only) -> optional transaction middleware. Keep default passthrough rejections unless explicitly hiding details behind `command.WithMaskRejections` or opaque edge gateways behind `command.WithStrictOpaqueDispatch`.
3. **Asynchronous policy execution & causation:**
   - *Intra-context policy (Event-Sourced default):* Drive pure `domain` policies directly from a `consumer.Reactor` (`eventsalsa.dev/consumer`) in `<ctx>/infra`, restoring causation via `eventsalsa.dev/cqrs/persistence/postgres` (`ContextWithEventCausation`) before calling `command.Bus.Dispatch`.
   - *Broker-routed policy (cross-context ACLs, State-Based SQL outbox, or broker-decoupled intra-context flows):* Forward `event_id` and `trace_id` on broker message metadata, then restore `TraceID` and `CausationID = event_id` with an empty `CommandID` via `cqrs.WithObservability` inside the subscriber before dispatching onto `command.Bus` so `ObservabilityMiddleware` mints a fresh `CommandID`.
