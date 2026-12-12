# With Event Sourcing: Ordering + Payments + Choreography Tracing

This example builds directly on the `eventsalsa/cqrs` [Iteration 5](../../../cqrs/examples/with-event-sourcing/iteration-5/) Ordering + Payments architecture running on PostgreSQL (`store/postgres`, `snapshot/postgres`, `consumer`) and Watermill, demonstrating how `eventsalsa/choreo` attaches **strictly inside tests** without polluting `internal/`, `bootstrap/`, or `cmd/app/`.

## Clean Boundary Between App Code and Test Tracing

- **`internal/ordering/...` and `internal/payments/...`**: untouched production domain logic, deciders, policies, inline projections, consumer relays, and subscribers.
- **[`http/`](./http/)**, **[`bootstrap/`](./bootstrap/)**, & **[`cmd/app/`](./cmd/app/)**: separated transport handlers, clean DI composition root, and executable with **zero** `eventsalsa.dev/choreo` imports (`TestModuleIsolationBoundaries` enforces that neither `internal/` nor `bootstrap/` imports `choreo`, and keeps HTTP transport out of `bootstrap/`).
- **[`integration_test/`](./integration_test/)**: [`main_test.go`](./integration_test/main_test.go), [`helpers_test.go`](./integration_test/helpers_test.go), and [`place_order_test.go`](./integration_test/place_order_test.go) test order fulfillment, declined payment cancellation, and empty-order rejection end-to-end over HTTP + PostgreSQL + Watermill, verify cross-module trace propagation and outbound integration events, compile `choreography-trace.json`, compute a baseline-vs-head PR diff (`choreography-diff.json`, `choreography-diff.md`), and render offline dark-mode HTML maps (`choreography-map.html`, `choreography-diff.html`).
- **[`artifacts/`](./artifacts/)**: pre-generated choreography snapshot, interactive HTML map, baseline-vs-head JSON/Markdown PR diff, and HTML diff map produced directly by the integration suite.

## Running

Unit tests (module isolation boundaries, router failure handling, and HTTP delivery):

```bash
go test -race -count=1 ./with-event-sourcing/...
```

End-to-end PostgreSQL + Watermill integration tests (spins up `postgres:17-alpine` via Docker and regenerates `./with-event-sourcing/artifacts`):

```bash
CHOREO_ARTIFACT_DIR="$PWD/with-event-sourcing/artifacts" go test -p 1 -v -race -count=1 -tags=integration ./with-event-sourcing/integration_test
```
