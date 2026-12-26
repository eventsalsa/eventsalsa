# eventsalsa/choreo/trace

[![CI](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml/badge.svg)](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml)
[![GoDoc](https://pkg.go.dev/badge/eventsalsa.dev/choreo/trace.svg)](https://pkg.go.dev/eventsalsa.dev/choreo/trace)

`eventsalsa.dev/choreo/trace` connects `eventsalsa` runtime components (`cqrs`, `store`, `cqrs/persistence/postgres`, and `consumer`) to a `choreo.Recorder` using non-intrusive test-time decorators.

Your production domain logic, command handlers, event schemas, and database rows stay untouched.

## Installation

```bash
go get eventsalsa.dev/choreo/trace
```

## Wrappers

| Helper | Wraps | What it records |
| :--- | :--- | :--- |
| `trace.CommandMiddleware` / `RoutedCommandMiddleware` | `cqrs/command.Bus` middleware | Entry/policy-dispatched `command` spans (single-context or dynamically routed across BCs), optional root `actor` via `WithActorExtractor`, automatic `external` origin from `RunInboundExternal`, and domain rejections (even under default masking); returns `(command.Middleware, error)` and validates `resolveBC` and options up front |
| `trace.WrapEventStore` | `store.EventStore` (+ `store.StreamReader`) | Persisted domain `event` spans linked via `CommandID`/`CausationID`, without altering stored metadata |
| `trace.WrapInlineProjection` / `WrapInlineBatchProjection` | `cqrspostgres.Projection` / `BatchProjection` | Synchronous read-model `projection` spans after commit; returns `(wrapper, error)` requiring non-nil handler, explicit projection name (`Name()` or `WithProjectionName`), and non-empty `readModel` (recorded verbatim; pass `<bc>.<projection_name>` to match spec compiler defaults; optional `WithReadModel`, `WithOperation`) |
| `trace.WrapTxProjection` / `WrapTxBatchProjection` | `consumer.TxProjection` / `TxBatchProjection` | Async PostgreSQL-transactional `projection` (`delivery: "async"`) spans; returns `(wrapper, error)` requiring non-nil handler, non-empty projection name, and explicit `WithReadModel` |
| `trace.WrapDetachedProjection` / `WrapDetachedBatchProjection` | `consumer.DetachedProjection` / `DetachedBatchProjection` | Async detached read-model `projection` (`delivery: "async"`) spans; returns `(wrapper, error)` requiring non-nil handler, non-empty projection name, and explicit `WithReadModel` |
| `trace.WrapReactor` / `WrapTxReactor` | `consumer.Reactor` / `consumer.TxReactor` | Async domain `policy` (`KindPolicy`) spans; returns `(wrapper, error)` requiring non-nil reactor and non-empty policy name (`WithPolicyName` override or `r.Name()`) unless `WithReactorAsRelay()` is passed |
| `trace.RunExternalCall` | Test-seam decorator around production-wired outbound gateway ports | `BoundaryOutboundACL` (`External`, default `"<External> Outbound ACL"`, `Mapping`, default `"<bc> -> <External>"`) -> `KindExternal` spans |
| `trace.RunInboundExternal` | Test-seam decorator around production-wired inbound ingress adapters | `KindExternal` -> `BoundaryInboundACL` (`External`, default `"<External> Inbound ACL"`, `Mapping`, default `"<External> -> <bc>"`) binding dispatched commands automatically as entry commands |
| `trace.ForEvent` | `store.PersistedEvent` | Restores `choreo.TraceState` in custom loops, Watermill publishers, or non-ES handlers |
| `trace.WrapStateAdapter` / `StateEventContext` | `cqrs/persistence.Adapter[S, E]` | Observes adapter execution via `persistence.ObserveAdapter`, buffers emitted domain `event` and optional inline `projection` spans per attempt, exposes pre-minted event `TraceState` via `StateEventContext` to in-tx outbox decorators without production hooks, and flushes to `rec` strictly on `nil` return (discarding on error, rollback, panic, abnormal termination, or zero-event no-op) |
| `trace.RunOutboundContract` / `RunInboundContract` / `RunPolicy` | Transport-agnostic contract & policy seams | Emits `BoundaryOutboundACL` -> `BoundaryIntegrationEvent`, rehydrated `BoundaryInboundACL`, and rehydrated `KindPolicy` spans (binding `policyKey(bc, policyName, eventID)` symmetrically with `WrapReactor`) with zero broker/Watermill SDK imports; validates required args and callbacks even when `rec` is nil |
| `trace.RecordEventEmission` / `RecordProjectionUpdate` / `RunEventEmission` / `NewTxBuffer` | Plain state-based persistence | Lightweight test-only spans when using `cqrs/persistence` without an Event Store (`RecordEventEmission` and `TxBuffer.RecordEventEmission` return `(context.Context, error)`; `WithEventStepID` rejects blank IDs; `NewTxBuffer` defers spans until commit around existing `persistence.Adapter` / outbox test seams without modifying `internal/`) |

See [`choreo/examples`](../examples/) for a complete end-to-end setup wiring `cqrs/command`, `store/postgres`, `consumer`, and Watermill together inside integration tests.
