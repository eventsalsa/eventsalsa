# eventsalsa/choreo

[![CI](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml/badge.svg)](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/eventsalsa.dev/choreo)](https://goreportcard.com/report/eventsalsa.dev/choreo)
[![GoDoc](https://pkg.go.dev/badge/eventsalsa.dev/choreo.svg)](https://pkg.go.dev/eventsalsa.dev/choreo)

`eventsalsa.dev/choreo` records test-time causal execution spans across bounded contexts, canonicalizes them into deterministic Event Storming graphs (`choreography-trace.json`), computes semantic diffs (`choreo/diff`) for pull requests, and renders self-contained interactive HTML maps (`choreo/viewer`).

The core `eventsalsa.dev/choreo` module uses only the Go standard library (plus embedded MIT-licensed Cytoscape/dagre viewer assets in `choreo/viewer`) and never writes choreography metadata into production domain events or database tables.

## Packages

| Module / Package | Purpose |
| :--- | :--- |
| `eventsalsa.dev/choreo` | Thread-safe `Recorder`, `TraceState` context propagation, JSONL multi-process export, and deterministic `Canonicalize` compiler |
| `eventsalsa.dev/choreo/diff` | Semantic diffing between base and head `Snapshot`s (`Compare`, Markdown PR summaries, CI contract checks) |
| `eventsalsa.dev/choreo/viewer` | Interactive offline HTML graph & diff viewer (`RenderSnapshot`, `RenderDiff`) |
| `eventsalsa.dev/choreo/cmd/choreo` | CLI (`compile`, `render`, `diff`, `check`) for CI workflows and local inspection |
| [`eventsalsa.dev/choreo/trace`](./trace/) | Non-intrusive integration-test decorators for `cqrs`, `store`, `cqrs/persistence/postgres`, and `consumer` |
| [`choreo/examples`](./examples/) | Runnable multi-bounded-context Ordering + Payments choreography example with Watermill hook and PostgreSQL |

## Quick Start

```bash
go get eventsalsa.dev/choreo
go get eventsalsa.dev/choreo/trace
```

Requires Go `1.27.4+`.

```go
rec := choreo.NewRecorder()

// Attach trace.CommandMiddleware, WrapEventStore, WrapInlineProjection, and WrapReactor in integration tests,
// and label scenarios directly on context before dispatching root commands:
ctx := choreo.WithFlowKey(context.Background(), "happy-order")
_ = cmdBus.Dispatch(ctx, placeOrderCmd)

// Compile deterministic snapshot and render offline HTML map:
snap, err := rec.Compile()
if err != nil {
	return err
}
if err := rec.WriteSnapshot("choreography-trace.json"); err != nil {
	return err
}
htmlBytes, err := viewer.RenderSnapshot(snap, viewer.Options{BundleAssets: true})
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
