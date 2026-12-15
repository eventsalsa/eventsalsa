# eventsalsa/choreo

[![CI](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml/badge.svg)](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/eventsalsa.dev/choreo)](https://goreportcard.com/report/eventsalsa.dev/choreo)
[![GoDoc](https://pkg.go.dev/badge/eventsalsa.dev/choreo.svg)](https://pkg.go.dev/eventsalsa.dev/choreo)

`eventsalsa.dev/choreo` records test-time causal execution spans across bounded contexts, canonicalizes them into deterministic Event Storming graphs (`choreography-trace.json`), computes semantic diffs (`choreo/diff`) for pull requests, and renders self-contained interactive HTML maps (`choreo/viewer`).

The core `eventsalsa.dev/choreo` module uses only the Go standard library (plus embedded MIT-licensed Cytoscape/dagre viewer assets in `choreo/viewer`) and never writes choreography metadata into production domain events or database tables.

## Packages

| Module / Package | Purpose |
| :--- | :--- |
| `eventsalsa.dev/choreo` | Thread-safe `Recorder`, `TraceState` context propagation, `KindProjection` (`inline`/`async`) & `KindPolicy`, JSONL export, and `Canonicalize` |
| `eventsalsa.dev/choreo/spec` | `.choreo` DSL (`projection ... { on ... }`, `policy ... { on ... }`, `on <Event> { publishes ... }`), formatter, compiler, and live conformance verifier |
| `eventsalsa.dev/choreo/lint` | Static DDD, projector/policy isolation (`CHOREO004`/`CHOREO104`), version-chain, cycle, and PII linter |
| `eventsalsa.dev/choreo/lsp` | Pure-stdlib JSON-RPC 2.0 Language Server (`choreo lsp`) |
| `eventsalsa.dev/choreo/diff` | Semantic diffing between base and head `Snapshot`s (`Compare`, Markdown PR summaries, CI contract checks) |
| `eventsalsa.dev/choreo/viewer` | Interactive offline HTML Event Storming map & diff viewer (`RenderSnapshot`, `RenderDiff`) with distinct green Projector and lilac Policy stickies |
| `eventsalsa.dev/choreo/cmd/choreo` | CLI (`compile`, `render`, `diff`, `check`, `fmt`, `lint`, `verify`, `lsp`) for CI workflows and local inspection |
| [`eventsalsa.dev/choreo/trace`](./trace/) | Non-intrusive integration-test decorators for `cqrs`, `store`, `cqrs/persistence/postgres`, and `consumer` (`WrapReactor`, `WrapTxProjection`, `WrapInlineProjection`) |
| [`choreo/examples`](./examples/) | Runnable multi-bounded-context Ordering + Payments choreography example with Watermill hook and PostgreSQL |

## Quick Start

```bash
go get eventsalsa.dev/choreo
go get eventsalsa.dev/choreo/trace
```

Requires Go `1.27.4+`.

```go
rec := choreo.NewRecorder()

// Attach trace.CommandMiddleware, WrapEventStore, WrapInlineProjection, WrapTxProjection, and WrapReactor (WithReactorAsRelay for relays or WithPolicyName for side-effect policies) in integration tests,
// and label scenarios directly on context before dispatching root commands:
ctx := choreo.WithFlowKey(context.Background(), "happy-order")
_ = cmdBus.Dispatch(ctx, placeOrderCmd)

// Optionally emit trace output when requested by the operator/CI (keeps HTML/diff out of tests):
if traceOut := os.Getenv("CHOREO_TRACE_OUT"); traceOut != "" {
	if err := rec.WriteSnapshotOrRaw(traceOut); err != nil {
		return err
	}
}
```

See the [component documentation](https://eventsalsa.dev/documentation/components/choreo/) and [choreo/examples](./examples/) for end-to-end setup, diffing in PRs, and transport hooks.

## CLI Workflow

```bash
go install eventsalsa.dev/choreo/cmd/choreo@latest

choreo compile -raw-dir ./tmp/raw -output head.json
choreo render -input head.json -output choreography-map.html
choreo diff -base base.json -head head.json -base-ref main -head-ref "$GITHUB_HEAD_REF" \
  -json-out diff.json -md-out diff.md -html-out diff.html
choreo check -diff diff.json -fail-on-removed-contracts
```
