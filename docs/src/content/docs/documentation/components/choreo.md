---
title: Choreography
description: Visualize live event choreography across bounded contexts and review architectural PR diffs in Go with eventsalsa/choreo.
---

When software grows around domain events, one action often sets off a chain of reactions across different parts of an application. The real behavior no longer lives in one function—it spans dozens of files—making it hard to understand the big picture or notice when a change alters an important flow.

`eventsalsa/choreo` turns your existing test runs into a living visual map of how your application collaborates, and highlights structural changes on every pull request:

- **See the whole story at a glance:** Generate an interactive dark-mode Event Storming map (`choreography-map.html`) directly from tests so your architecture diagrams stay accurate instead of drifting out of date.
- **Review pull requests by behavior, not just line diffs:** Compare your branch against `main` (`choreo/diff`) to spotlight newly added flows, modified reactions, rejected paths, and dropped integration contracts—via an interactive diff viewer (`choreography-diff.html`), a Markdown PR summary, and automated CI checks.
- **Zero production baggage:** Tracing attaches strictly in tests or startup composition without changing domain functions (`decide`, `evolve`), event schemas, or database tables.

![Interactive Choreography Map of Ordering and Payments bounded contexts rendered from integration tests](../../../../assets/diagrams/choreo-viewer-preview.png)

*Interactive viewer generated from [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing), collapsing all test runs into three unique public flows across `ordering` and `payments`.*

## How it works

Instead of parsing Go ASTs statically (and missing dynamic middleware, broker routing, or conditional rejections) or writing trace noise into your event store, `eventsalsa/choreo` observes real test executions in memory and canonicalizes them into a deterministic graph:

<div class="diagram-light">

![How eventsalsa/choreo works diagram showing test wrappers flowing into choreo.Recorder, Canonicalize, choreo/viewer, and choreo/diff](../../../../assets/diagrams/choreo-architecture.jpg)

</div>

<div class="diagram-dark">

![How eventsalsa/choreo works diagram showing test wrappers flowing into choreo.Recorder, Canonicalize, choreo/viewer, and choreo/diff](../../../../assets/diagrams/choreo-architecture-dark.jpg)

</div>

1. **Non-intrusive capture (`choreo/trace` + edge hooks):** During integration tests, lightweight wrappers (`choreo.HTTPMiddleware`, `trace.CommandMiddleware`, `trace.WrapEventStore`, `trace.WrapInlineProjection`, and `trace.WrapReactor`) follow `context.Context` via `choreo.TraceState`, recording causal parent-child steps into an in-memory `choreo.Recorder`. Your domain handlers and `store.Event.Metadata` remain completely untouched.
2. **Transport propagation:** Thin ~20-line edge hooks forward `TraceState` across message brokers (such as Watermill) or HTTP calls, linking `outbound-acl` / `inbound-acl` perimeter adapters to published `integration-event` envelopes traveling between bounded contexts even across separate goroutines or processes (`CHOREO_RAW_DIR` JSONL).
3. **Deterministic canonicalization (`choreo.Canonicalize`):** Ephemeral UUIDs and timestamps are stripped, transient retries are pruned while keeping real loops and rejections intact, and every scenario compiles into a repeatable `choreography-trace.json` snapshot safe for Git diffs and CI.
4. **Visualization & PR diffing (`choreo/viewer` & `choreo/diff`):** Open `choreography-map.html` offline in any browser to view unique-root flows by default (or switch to individual test runs), toggle vertical (`TB`) vs. horizontal (`LR`) orientation, drag bounded contexts cleanly while keeping ACL hexagons snapped along their walls on the grid (with Integration Events floating between or outside boundaries), or run `diff.Compare(base, head)` to inspect exact structural changes between revisions.

## Reviewing pull requests with `choreo/diff`

Reading line diffs across five packages rarely tells a reviewer whether a PR accidentally dropped an integration contract or forgot a failure branch. `choreo/diff` compares two canonical snapshots (`main` vs. PR `head`) and answers those questions directly:

![Interactive PR Diff Viewer in Touched Only mode highlighting newly added Fulfillment and Validation flows](../../../../assets/diagrams/choreo-diff-preview.png)

The diff viewer opens in **Touched Only** mode by default so reviewers focus immediately on added (`+`, glowing green border), removed (`-`, dashed red border), or modified (`~`, yellow border) steps and contract boundaries—and `diff.RenderMarkdown(d)` produces an instant summary for pull request comments:

```markdown
## Choreography Diff Summary

**Comparison:** `main` -> `feat/fulfillment`

- **Nodes:** +7 added / -0 removed / ~0 changed / 51 unchanged
- **Edges:** +6 added / -0 removed
- **Contracts:** 2 changed (0 removed)
- **Touched flows:** 2 of 8

### Contract & Node Changes

- **Added** `ordering` boundary `FulfillmentRequested Outbound ACL` (`ordering.integration.fulfillment_requested.v1`)
- **Added** `ordering` boundary `FulfillmentRequested v1` (`ordering.integration.fulfillment_requested.v1`)
```

You can also enforce structural guardrails in CI—for example failing a build if a refactor removes a published integration event contract (`choreo check -diff diff.json -fail-on-removed-contracts`).

## Installation & packages

`eventsalsa.dev/choreo` uses only the Go standard library (with embedded MIT-licensed Cytoscape and Dagre viewer assets), while `eventsalsa.dev/choreo/trace` provides typed decorators for the `eventsalsa` runtime:

```bash
# Core schema, recorder, semantic diff, and interactive HTML viewer (stdlib only)
go get eventsalsa.dev/choreo

# Test-time decorators for eventsalsa/cqrs, store, cqrs/persistence/postgres, and consumer
go get eventsalsa.dev/choreo/trace

# Optional CLI for CI pipelines (compile, render, diff, check)
go install eventsalsa.dev/choreo/cmd/choreo@latest
```

| Package | Role |
| --- | --- |
| `eventsalsa.dev/choreo` | `Recorder`, `TraceState` propagation, `HTTPMiddleware`, JSONL multi-process export, and `Canonicalize` compiler |
| `eventsalsa.dev/choreo/trace` | Non-intrusive decorators: `CommandMiddleware`, `WrapEventStore`, inline & async projection wrappers, `WrapReactor`, and `ForEvent` |
| `eventsalsa.dev/choreo/diff` | Structural `Compare`, Markdown PR summary generator (`RenderMarkdown`), and CI policy gate (`Check`) |
| `eventsalsa.dev/choreo/viewer` | Standalone offline HTML map & diff renderer (`RenderSnapshot`, `RenderDiff`, `BundleAssets`) |
| `eventsalsa.dev/choreo/cmd/choreo` | CLI (`compile`, `render`, `diff`, `check`) for CI workflows and local inspection |

## Quick start: instrumenting an application

The typical setup wraps dependencies in your test or app bootstrap helper without touching domain packages:

```go
rec := choreo.NewRecorder()

// 1. Wrap HTTP ingress to mint/propagate TraceState and attach entrypoint metadata to public commands:
httpHandler := choreo.HTTPMiddleware(rec, "ordering", mux)

// 2. Attach test-time decorators onto existing buses, stores, projections, and reactors:
orderStore := trace.WrapEventStore(rec, "ordering", rawOrderStore)
orderSummaryProj := trace.WrapInlineProjection(
	rec,
	"ordering",
	"ordering.order_summaries",
	&orderingprojections.OrderSummaryProjection{},
)

cmdBus, err := command.NewBus(
	command.WithPassthroughErrors(),
	command.WithMiddleware(
		command.ObservabilityMiddleware(),
		trace.CommandMiddleware(rec, "ordering"),
	),
)
if err != nil {
	return err
}

// WrapReactor with WithReactorAsRelay lets outbox-free consumer relays pass causation straight
// to downstream integration publishers without adding extra synthetic noise nodes:
relayReactor := trace.WrapReactor(rec, "ordering", eventRelay, trace.WithReactorAsRelay())
```

### Labeling test scenarios cleanly

Tag integration test requests with `choreo.HeaderFlow` (`"X-Choreo-Flow"`) over HTTP—or `choreo.WithFlowKey(ctx, "declined-payment")` in-process—so every trace groups under clear business scenario names in the viewer sidebar and PR diff tables:

```go
req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL+"/orders/"+orderID+"/place", nil)
if err != nil {
	return err
}
req.Header.Set(choreo.HeaderFlow, "happy-order")
```

### Connecting external brokers (for example Watermill)

`eventsalsa/choreo` keeps both `choreo` and `choreo/trace` free of broker dependencies. When modules communicate over an external bus like Watermill, a compact edge wrapper at composition time preserves `TraceState` and records `BoundaryOutboundACL` / `BoundaryIntegrationEvent` publisher steps, `BoundaryInboundACL` consumer translations, and downstream `KindPolicy` steps:

```go
// Outbound publisher wrapper: record Outbound ACL + published Integration Event & inject metadata headers.
func (p *tracePublisher) Publish(topic string, messages ...*message.Message) error {
	for _, msg := range messages {
		if msg == nil {
			continue
		}
		ctx := msg.Context()
		if _, ok := choreo.TraceStateFromContext(ctx); !ok {
			continue
		}
		if spec, ok := outboundBoundarySpec(topic); ok {
			ctx, _ = p.rec.BoundedContext(p.bc).RecordStepCtx(ctx, &choreo.Step{
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryOutboundACL,
				Name:         spec.outboundACLName,
				Contract:     topic,
				Mapping:      spec.aclMapping,
			})
			ctx, _ = p.rec.BoundedContext(p.bc).RecordStepCtx(ctx, &choreo.Step{
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryIntegrationEvent,
				Name:         spec.eventName,
				Contract:     topic,
				Mapping:      spec.eventMapping,
			})
		}
		injectTraceMetadata(ctx, msg) // writes X-Choreo-Trace-Id, X-Choreo-Parent-Id, X-Choreo-Flow
	}
	return p.inner.Publish(topic, messages...)
}
```

And on the router side, a thin `message.HandlerMiddleware` restores `TraceState` from `msg.Metadata`, records any cross-context `BoundaryInboundACL` translation, and runs the subscriber inside `rec.BoundedContext(bc).RunInStep(ctx, &choreo.Step{Kind: choreo.KindPolicy, Name: policyName}, ...)` before dispatching the follow-up command. See the complete working implementation in [`choreo/examples/with-event-sourcing/bootstrap/choreo.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/bootstrap/choreo.go).

### Compiling snapshots, maps, and PR diffs

You can emit maps and run diff checks directly from a Go test suite:

```go
snapHead, err := rec.Compile()
if err != nil {
	return err
}
if err := choreo.WriteSnapshotFile("choreography-trace.json", snapHead); err != nil {
	return err
}
if err := viewer.RenderSnapshotFile("choreography-map.html", snapHead, viewer.Options{
	BundleAssets: true,
}); err != nil {
	return err
}

d, err := diff.Compare(snapBase, snapHead, diff.WithRefs("main", "feat/fulfillment"))
if err != nil {
	return err
}
if err := diff.Check(d, diff.CheckConfig{FailOnRemovedContracts: true}); err != nil {
	return err
}
markdownSummary := diff.RenderMarkdown(d)
```

Or run the CLI in CI across artifacts collected from separate services via `CHOREO_RAW_DIR`:

```bash
# 1. Compile raw multi-process JSONL traces into a deterministic canonical snapshot
choreo compile -raw-dir ./tmp/raw -output head.json

# 2. Render an offline interactive HTML viewer
choreo render -input head.json -output choreography-map.html

# 3. Diff baseline vs. PR head into JSON, Markdown summary, and interactive diff HTML
choreo diff -base base.json -head head.json -base-ref main -head-ref "$GITHUB_HEAD_REF" \
  -json-out diff.json -md-out diff.md -html-out diff.html

# 4. Fail CI if any published integration contract vanished unexpectedly
choreo check -diff diff.json -fail-on-removed-contracts
```

## Runnable example

Explore [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing) (and its generated outputs under [`artifacts/`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing/artifacts)), which extends the [`cqrs` Iteration 5](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-5) Ordering + Payments system with `choreo.HTTPMiddleware`, `choreo/trace`, and a PostgreSQL + Watermill integration suite generating all snapshot, viewer, and PR diff artifacts with zero changes inside `internal/`.
