# With Event Sourcing: Ordering + Payments + Choreography Tracing

This example builds directly on the `eventsalsa/cqrs` [Iteration 5](../../../cqrs/examples/with-event-sourcing/iteration-5/) Ordering + Payments architecture running on PostgreSQL (`store/postgres`, `snapshot/postgres`, `consumer`) and Watermill, demonstrating how `eventsalsa/choreo` attaches **strictly inside tests** without polluting `internal/`, `bootstrap/`, `http/`, or `cmd/app/`.

## Clean Boundary Between App Code and Test Tracing

- **`internal/ordering/...` and `internal/payments/...`**: untouched production domain logic, deciders, policies, inline projections, consumer relays, and subscribers.
- **[`http/`](./http/)**, **[`bootstrap/`](./bootstrap/)**, & **[`cmd/app/`](./cmd/app/)**: separated HTTP transport handlers with real HMAC bearer-token edge authentication (`401` / `403` before `command.Bus`), clean DI composition root, and executable with **zero** `eventsalsa.dev/choreo` imports (`TestModuleIsolationBoundaries` enforces that neither `internal/` nor `bootstrap/` imports `choreo`, and keeps HTTP transport out of `bootstrap/`).
- **[`integration_test/`](./integration_test/)**: [`main_test.go`](./integration_test/main_test.go), [`helpers_test.go`](./integration_test/helpers_test.go), and [`place_order_test.go`](./integration_test/place_order_test.go) test order fulfillment (both customer self-service and support-agent-assisted placement), declined payment cancellation, empty-order rejection, unauthorized callers (`401` / `403`), and unknown-order lookups strictly through public HTTP endpoints over PostgreSQL + Watermill, attaching `trace.WithActorExtractor(apphttp.ActorFromContext)` and `trace.WithReactorAsRelay()` strictly in tests and verifying full live traces directly against `specs/`. When `CHOREO_TRACE_OUT` or `CHOREO_RAW_DIR` is set, the test suite emits raw or compiled traces on teardown—with zero diffing or HTML rendering in test code.
- **[`specs/`](./specs/)**: declarative Event Storming specification following the recommended context-scoped multi-file layout ([`actors.choreo`](./specs/actors.choreo), [`ordering/ordering.choreo`](./specs/ordering/ordering.choreo), [`ordering/scenarios/fulfillment.choreo`](./specs/ordering/scenarios/fulfillment.choreo), [`ordering/scenarios/cancellation.choreo`](./specs/ordering/scenarios/cancellation.choreo), [`payments/payments.choreo`](./specs/payments/payments.choreo)) describing external actors, commands, rejections, frozen event versions, projections, ACLs, policies, and scenarios; verified against the committed live trace by [`spec_conformance_test.go`](./spec_conformance_test.go).
- **[`artifacts/`](./artifacts/)**: pre-generated trace snapshot (`choreography-trace.json`), interactive HTML map (`choreography-map.html`), and operator PR diff outputs (`choreography-diff.json`, `choreography-diff.md`, `choreography-diff.html`) rendered from exported traces using the `choreo` CLI.

## Running

From `choreo/examples`:

Unit tests (module isolation boundaries, router failure handling, and HTTP delivery):

```bash
go test -race -count=1 ./with-event-sourcing/...
```

End-to-end PostgreSQL + Watermill integration tests (spins up `postgres:17-alpine` via Docker; writes no artifacts by default):

```bash
go test -p 1 -v -race -count=1 -tags=integration ./with-event-sourcing/integration_test
```

Emit traces and render maps / diffs with the `choreo` CLI:

```bash
# 1. Run integration tests with trace export enabled
CHOREO_TRACE_OUT="$PWD/with-event-sourcing/artifacts/choreography-trace.json" \
  go test -p 1 -v -race -count=1 -tags=integration ./with-event-sourcing/integration_test

# 2. Render the interactive HTML map from the exported trace
go run -C .. ./cmd/choreo render \
  -input "$PWD/with-event-sourcing/artifacts/choreography-trace.json" \
  -output "$PWD/with-event-sourcing/artifacts/choreography-map.html"

# 4. Lint specs, preview design map from .choreo, and verify live trace conformance
go run -C .. ./cmd/choreo lint ./with-event-sourcing/specs
go run -C .. ./cmd/choreo render \
  -input "$PWD/with-event-sourcing/specs" \
  -output "$PWD/with-event-sourcing/artifacts/spec-preview.html"
go run -C .. ./cmd/choreo verify \
  -spec "$PWD/with-event-sourcing/specs" \
  -trace "$PWD/with-event-sourcing/artifacts/choreography-trace.json"

# 5. Compare a base trace against the head trace for PR review
go run -C .. ./cmd/choreo diff \
  -base /path/to/base-trace.json \
  -head "$PWD/with-event-sourcing/artifacts/choreography-trace.json" \
  -base-ref main -head-ref feat/fulfillment \
  -json-out "$PWD/with-event-sourcing/artifacts/choreography-diff.json" \
  -md-out "$PWD/with-event-sourcing/artifacts/choreography-diff.md" \
  -html-out "$PWD/with-event-sourcing/artifacts/choreography-diff.html"
```
