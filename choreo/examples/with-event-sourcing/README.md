# With Event Sourcing: Ordering + Payments + Choreography Tracing

This example builds directly on the `eventsalsa/cqrs` [Iteration 5](../../../cqrs/examples/with-event-sourcing/iteration-5/) two-bounded-context architecture (`ordering` and `payments`) running on PostgreSQL (`store/postgres`, `snapshot/postgres`, `consumer`) and Watermill, and shows how `eventsalsa/choreo` captures full causal choreography graphs and PR diffs with **zero changes inside `internal/`**.

## What Stays Pure vs. What Attaches Tracing

- **`internal/ordering/...` and `internal/payments/...`**: untouched production domain logic, deciders, policies, inline projections, consumer relays, and subscribers (`TestModuleIsolationBoundaries` enforces that `internal/` never imports `eventsalsa.dev/choreo`).
- **[`bootstrap/choreo.go`](./bootstrap/choreo.go)**: attaches optional `bootstrap.WithRecorder(rec)` wiring at startup (`trace.CommandMiddleware`, `trace.WrapEventStore`, `trace.WrapInlineProjection`, `trace.WrapReactor(..., trace.WithReactorAsRelay())`, `choreo.HTTPMiddleware`) plus a compact Watermill publisher/router middleware forwarding `choreo.TraceState` across async broker topics.
- **[`e2e_choreo_integration_test.go`](./e2e_choreo_integration_test.go)** & **[`cmd/app/main.go`](./cmd/app/main.go)**: exercise happy fulfillment, declined payment cancellation, and empty-order rejection flows over HTTP + PostgreSQL + Watermill, compile `choreography-trace.json`, compute a baseline-vs-head PR diff (`choreography-diff.json`, `choreography-diff.md`), and render interactive dark-mode HTML maps (`choreography-map.html`, `choreography-diff.html`).
- **[`artifacts/`](./artifacts/)**: pre-generated choreography snapshot, interactive HTML map, baseline-vs-head JSON/Markdown PR diff, and HTML diff map produced directly by the integration suite.

## Running

Unit tests (including isolation boundaries and the Watermill bridge):

```bash
go test -race -count=1 ./with-event-sourcing/...
```

End-to-end PostgreSQL + Watermill integration test (spins up `postgres:17-alpine` via Docker and regenerates `./with-event-sourcing/artifacts`):

```bash
CHOREO_ARTIFACT_DIR="$PWD/with-event-sourcing/artifacts" go test -p 1 -v -race -count=1 -tags=integration ./with-event-sourcing/...
```
