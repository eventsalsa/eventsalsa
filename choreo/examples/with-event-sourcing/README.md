# With Event Sourcing: Ordering + Payments + Choreography Tracing

This example builds directly on the `eventsalsa/cqrs` [Iteration 5](../../../cqrs/examples/with-event-sourcing/iteration-5/) Ordering + Payments architecture running on PostgreSQL (`store/postgres`, `snapshot/postgres`, `consumer`) and Watermill, demonstrating how `eventsalsa/choreo` attaches **strictly inside tests** without polluting `internal/`, `bootstrap/`, or `cmd/app/`.

## Clean Boundary Between App Code and Test Tracing

- **`internal/ordering/...` and `internal/payments/...`**: untouched production domain logic, deciders, policies, inline projections, consumer relays, and subscribers.
- **[`http/`](./http/)**, **[`bootstrap/`](./bootstrap/)**, & **[`cmd/app/`](./cmd/app/)**: separated transport handlers, clean DI composition root, and executable with **zero** `eventsalsa.dev/choreo` imports (`TestModuleIsolationBoundaries` enforces that neither `internal/` nor `bootstrap/` imports `choreo`, and keeps HTTP transport out of `bootstrap/`).
- **[`choreo_bridge_test.go`](./choreo_bridge_test.go)** & **[`e2e_choreo_integration_test.go`](./e2e_choreo_integration_test.go)**: compose the traced app around `choreo.NewRecorder()`, forward `TraceState` across Watermill handlers, exercise happy fulfillment, declined payment cancellation, and empty-order rejection (while keeping choreography flows anchored cleanly at public root commands), verify outbound integration events, compile `choreography-trace.json`, compute a baseline-vs-head PR diff (`choreography-diff.json`, `choreography-diff.md`), and render offline dark-mode HTML maps (`choreography-map.html`, `choreography-diff.html`).
- **[`artifacts/`](./artifacts/)**: pre-generated choreography snapshot, interactive HTML map, baseline-vs-head JSON/Markdown PR diff, and HTML diff map produced directly by the integration suite.

## Running

Unit tests (including isolation boundaries and the Watermill test bridge):

```bash
go test -race -count=1 ./with-event-sourcing/...
```

End-to-end PostgreSQL + Watermill integration test (spins up `postgres:17-alpine` via Docker and regenerates `./with-event-sourcing/artifacts`):

```bash
CHOREO_ARTIFACT_DIR="$PWD/with-event-sourcing/artifacts" go test -p 1 -v -race -count=1 -tags=integration ./with-event-sourcing/...
```
