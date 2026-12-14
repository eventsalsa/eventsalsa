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
| `trace.CommandMiddleware` | `cqrs/command.Bus` middleware | Public/internal `command` spans, optional root `actor` via `WithActorExtractor`, and domain rejections (even under default masking) |
| `trace.WrapEventStore` | `store.EventStore` (+ `store.StreamReader`) | Persisted domain `event` spans linked via `CommandID`/`CausationID`, without altering stored metadata |
| `trace.WrapInlineProjection` / `WrapInlineBatchProjection` | `cqrspostgres.Projection` / `BatchProjection` | Synchronous read-model `projection` spans after commit |
| `trace.WrapTxProjection` / `WrapTxBatchProjection` | `consumer.TxProjection` / `TxBatchProjection` | Async PostgreSQL-transactional `projection` spans |
| `trace.WrapDetachedProjection` / `WrapDetachedBatchProjection` | `consumer.DetachedProjection` / `DetachedBatchProjection` | Async detached read-model `projection` spans |
| `trace.WrapReactor` | `consumer.Reactor` | Async `policy` (or `WithReactorAsRelay()` `boundary`) spans rehydrating `FlowKey` and causal parent from persisted events |
| `trace.ForEvent` | `store.PersistedEvent` | Restores `choreo.TraceState` in custom loops, Watermill publishers, or non-ES handlers |
| `trace.RecordEventEmission` / `RecordProjectionUpdate` / `RunEventEmission` | Plain state-based persistence | Lightweight spans when using `cqrs/persistence` without an Event Store |

See [`choreo/examples`](../examples/) for a complete end-to-end setup wiring `cqrs/command`, `store/postgres`, `consumer`, and Watermill together inside integration tests.
