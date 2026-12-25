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
| `trace.CommandMiddleware` / `RoutedCommandMiddleware` | `cqrs/command.Bus` middleware | Entry/policy-dispatched `command` spans (single-context or dynamically routed across BCs), optional root `actor` via `WithActorExtractor`, webhook `external` origin via `WithExternalExtractor`, and domain rejections (even under default masking) |
| `trace.WrapEventStore` | `store.EventStore` (+ `store.StreamReader`) | Persisted domain `event` spans linked via `CommandID`/`CausationID`, without altering stored metadata |
| `trace.WrapInlineProjection` / `WrapInlineBatchProjection` | `cqrspostgres.Projection` / `BatchProjection` | Synchronous read-model `projection` spans after commit (records `readModel` verbatim; pass `<bc>.<projection_name>` to match spec compiler defaults; optional `WithProjectionName`, `WithReadModel`, `WithOperation`) |
| `trace.WrapTxProjection` / `WrapTxBatchProjection` | `consumer.TxProjection` / `TxBatchProjection` | Async PostgreSQL-transactional `projection` (`delivery: "async"`) spans |
| `trace.WrapDetachedProjection` / `WrapDetachedBatchProjection` | `consumer.DetachedProjection` / `DetachedBatchProjection` | Async detached read-model `projection` (`delivery: "async"`) spans |
| `trace.WrapReactor` | `consumer.Reactor` | Async domain `policy` (`KindPolicy`) spans (`WithPolicyName` override, or `WithReactorAsRelay()` pass-through for outbox-free boundary relays) |
| `trace.WrapHTTPClient` / `WrapHTTPTransport` / `RunExternalCall` | Outbound HTTP clients & non-HTTP SDK calls inside policies | `BoundaryOutboundACL` (`External`, default `"<External> Outbound ACL"`) -> `KindExternal` spans without polluting domain/prod code |
| `trace.ExternalWebhookMiddleware` / `RunExternalWebhook` | Inbound HTTP webhook routes & external callbacks | `KindExternal` -> `BoundaryInboundACL` (`External`, default `"<External> Inbound ACL"`) linking downstream webhook commands cleanly as entry commands |
| `trace.ForEvent` | `store.PersistedEvent` | Restores `choreo.TraceState` in custom loops, Watermill publishers, or non-ES handlers |
| `trace.RecordEventEmission` / `RecordProjectionUpdate` / `RunEventEmission` / `NewTxBuffer` | Plain state-based persistence | Lightweight test-only spans when using `cqrs/persistence` without an Event Store (`WithEventStepID` for caller-chosen event IDs; `NewTxBuffer` to defer spans until commit around existing `persistence.Adapter` / outbox test seams without modifying `internal/`) |

See [`choreo/examples`](../examples/) for a complete end-to-end setup wiring `cqrs/command`, `store/postgres`, `consumer`, and Watermill together inside integration tests.
