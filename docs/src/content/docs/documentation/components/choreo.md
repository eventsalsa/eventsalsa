---
title: Choreography
description: Visualize live event choreography across bounded contexts and review architectural PR diffs in Go with eventsalsa.dev/choreo.
---

When software grows around domain events, one action often sets off a chain of reactions across different parts of an application. Because the real behavior spans dozens of files rather than one function, it is hard to see the big picture or notice when a change alters an important flow.

`eventsalsa.dev/choreo` turns your existing test runs into a living visual map of how your application collaborates, and highlights structural changes on every pull request:

- **See the whole story at a glance:** Render an interactive Event Storming sticky-note map (`choreography-map.html`, with dark slate and light whiteboard themes) directly from test traces so your architecture diagrams stay accurate instead of drifting out of date.
- **Review pull requests by domain behavior alongside line diffs:** Compare your branch against `main` (`choreo/diff`) to spotlight newly added flows, modified reactions, rejected paths, and dropped integration contracts via an interactive diff viewer (`choreography-diff.html`), a Markdown PR summary, and automated CI checks.
- **Zero production baggage:** Tracing attaches strictly inside integration tests without polluting domain logic, application infrastructure packages, or event schemas.

<div class="diagram-light">

![Interactive Choreography Map of Ordering and Payments bounded contexts rendered from integration tests in Light Whiteboard theme](../../../../assets/diagrams/choreo-viewer-preview-light.png)

</div>

<div class="diagram-dark">

![Interactive Choreography Map of Ordering and Payments bounded contexts rendered from integration tests](../../../../assets/diagrams/choreo-viewer-preview.png)

</div>

*Interactive viewer generated from [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing), collapsing all test runs into unique entry flows across `ordering` and `payments` with standalone yellow Event Storming actor stickies connected to every entry command.*

## How it works

Instead of parsing Go ASTs statically (and missing dynamic middleware, broker routing, or conditional rejections) or writing trace noise into your event store, `eventsalsa.dev/choreo` observes real test executions in memory and canonicalizes them into a deterministic graph:

<div class="diagram-light">

![How eventsalsa.dev/choreo works diagram showing test wrappers flowing into choreo.Recorder, Canonicalize, choreo/viewer, and choreo/diff](../../../../assets/diagrams/choreo-architecture.jpg)

</div>

<div class="diagram-dark">

![How eventsalsa.dev/choreo works diagram showing test wrappers flowing into choreo.Recorder, Canonicalize, choreo/viewer, and choreo/diff](../../../../assets/diagrams/choreo-architecture-dark.jpg)

</div>

1. **Non-intrusive capture (`choreo/trace` + edge hooks):** During integration tests, lightweight wrappers (`trace.CommandMiddleware`, `trace.WrapEventStore`, `trace.WrapInlineProjection`, and `trace.WrapReactor`) follow `context.Context` via `choreo.TraceState`, recording causal parent-child steps into an in-memory `choreo.Recorder` starting from entry commands (commands with no domain ancestor; delivery layers like HTTP stay outside choreography traces). Pass `trace.WithActorExtractor(...)` to read the authenticated caller from `ctx` and attach the initiating business actor sticky without polluting domain packages or `store.Event.Metadata`.
2. **Transport propagation:** Thin ~20-line edge hooks forward `TraceState` across message brokers (such as Watermill), linking `outbound-acl` / `inbound-acl` perimeter adapters to published `integration-event` envelopes traveling between bounded contexts even across separate goroutines or processes (`CHOREO_RAW_DIR` JSONL).
3. **Deterministic canonicalization (`choreo.Canonicalize`):** Ephemeral UUIDs and timestamps are stripped, transient retries are pruned while keeping real loops and rejections intact, and every scenario compiles into a repeatable `choreography-trace.json` snapshot safe for Git diffs and CI.
4. **Visualization & PR diffing (`choreo/viewer` & `choreo/diff`):** Open `choreography-map.html` offline in any browser to view unique-root flows by default (or switch to individual test runs), switch between `Theme: Dark` and `Theme: Light (Whiteboard)`, toggle horizontal (`LR`, default) vs. vertical (`TB`) orientation, drag bounded contexts cleanly while keeping compact `ACL` stickies snapped along their walls on the grid (with Integration Events and pink External System stickies floating outside boundaries and boundary captions revealed on hover or selection), or run `diff.Compare(base, head)` to inspect exact structural changes between revisions.

## Reviewing pull requests with `choreo/diff`

Reading line diffs across five packages rarely tells a reviewer whether a PR accidentally dropped an integration contract or forgot a failure branch. `choreo/diff` compares two canonical snapshots (`main` vs. PR `head`) and answers those questions directly:

<div class="diagram-light">

![Interactive PR Diff Viewer in Touched Only mode highlighting newly added Fulfillment flow and updated PlaceOrder actors in Light Whiteboard theme](../../../../assets/diagrams/choreo-diff-preview-light.png)

</div>

<div class="diagram-dark">

![Interactive PR Diff Viewer in Touched Only mode highlighting newly added Fulfillment flow and updated PlaceOrder actors](../../../../assets/diagrams/choreo-diff-preview.png)

</div>

The diff viewer opens in **Touched Only** mode by default so reviewers focus immediately on added (`+`, glowing green border), removed (`-`, dashed red border), or modified (`~`, yellow border) steps, actor assignments, and contract boundaries. `diff.RenderMarkdown(d)` returns `(string, error)` to produce an instant summary for pull request comments (rejecting `nil` diffs or unknown diff statuses):

```markdown
## Choreography Diff Summary

**Comparison:** `main` -> `feat/fulfillment`

- **Nodes:** +6 added / -0 removed / ~1 changed / 23 unchanged
- **Edges:** +6 added / -0 removed
- **Contracts:** 2 changed (0 removed)
- **Touched flows:** 1 of 3

### Contract & Node Changes

- **Changed** `ordering` command `PlaceOrder`: `actors`: `Customer` -> `Customer, SupportAgent`
- **Added** `ordering` boundary `FulfillmentRequested Outbound ACL` (`ordering.integration.fulfillment_requested.v1`)
- **Added** `ordering` boundary `FulfillmentRequested v1` (`ordering.integration.fulfillment_requested.v1`)
```

You can also enforce structural guardrails in CI, for example failing a build if a refactor removes a published integration event contract (`choreo check -diff diff.json -fail-on-removed-contracts`).

## Installation & packages

`eventsalsa.dev/choreo` uses only the Go standard library (with embedded MIT-licensed Cytoscape and EPL-2.0-licensed ELK viewer assets), while `eventsalsa.dev/choreo/trace` provides typed decorators for the `eventsalsa` runtime:

```bash
# Core schema, recorder, semantic diff, and interactive HTML viewer (stdlib only)
go get eventsalsa.dev/choreo

# Test-time decorators for eventsalsa.dev/cqrs, store, cqrs/persistence/postgres, and consumer
go get eventsalsa.dev/choreo/trace
```

### Installing the `choreo` CLI

#### Prebuilt release binaries

Static binaries and Debian `.deb` packages for Linux (`amd64`, `arm64`), macOS (`darwin` Apple Silicon `arm64` & Intel `amd64`), and Windows (`amd64`, `arm64`) are published on [GitHub Releases](https://github.com/eventsalsa/eventsalsa/releases) under `choreo/v*` tags alongside `checksums.txt`:

| OS / Package | Architecture | Asset |
| :--- | :--- | :--- |
| Linux | `amd64` / `arm64` | `choreo_<version>_linux_amd64.tar.gz`, `choreo_<version>_linux_arm64.tar.gz` |
| Debian / Ubuntu (`.deb`) | `amd64` / `arm64` | `choreo_<version>_linux_amd64.deb`, `choreo_<version>_linux_arm64.deb` |
| macOS (`darwin`) | Apple Silicon (`arm64`) / Intel (`amd64`) | `choreo_<version>_darwin_arm64.tar.gz`, `choreo_<version>_darwin_amd64.tar.gz` |
| Windows | `amd64` / `arm64` | `choreo_<version>_windows_amd64.zip`, `choreo_<version>_windows_arm64.zip` |

Verify the download against `checksums.txt`, mark the extracted binary executable on Linux/macOS (`chmod +x`), and confirm with `choreo --version`:

```bash
# Example for Linux amd64 (replace OS/arch as needed; use `shasum -a 256 -c -` on macOS).
# Resolves the latest choreo/v* release automatically; or set VERSION explicitly to pin one.
VERSION="$(curl -fsSL 'https://api.github.com/repos/eventsalsa/eventsalsa/releases?per_page=100' \
  | grep -oE '"tag_name":\s*"choreo/v[0-9]+\.[0-9]+\.[0-9]+"' | head -n1 \
  | sed -E 's/.*"choreo\/v([^"]+)".*/\1/')"
ARCHIVE="choreo_${VERSION}_linux_amd64.tar.gz"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/choreo/v${VERSION}/${ARCHIVE}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/choreo/v${VERSION}/checksums.txt"
grep "${ARCHIVE}" checksums.txt | sha256sum -c -
tar -xzf "${ARCHIVE}" choreo
chmod +x choreo
sudo install -m 0755 choreo /usr/local/bin/choreo
choreo --version
```

On Debian / Ubuntu (`.deb`, installs `/usr/bin/choreo`):

```bash
VERSION="$(curl -fsSL 'https://api.github.com/repos/eventsalsa/eventsalsa/releases?per_page=100' \
  | grep -oE '"tag_name":\s*"choreo/v[0-9]+\.[0-9]+\.[0-9]+"' | head -n1 \
  | sed -E 's/.*"choreo\/v([^"]+)".*/\1/')"
DEB="choreo_${VERSION}_linux_amd64.deb"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/choreo/v${VERSION}/${DEB}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/choreo/v${VERSION}/checksums.txt"
grep "${DEB}" checksums.txt | sha256sum -c -
sudo apt install "./${DEB}"
choreo --version
```

On Windows (PowerShell):

```powershell
$Version = (Invoke-RestMethod "https://api.github.com/repos/eventsalsa/eventsalsa/releases?per_page=100" |
  Where-Object { $_.tag_name -match '^choreo/v\d+\.\d+\.\d+$' } |
  Select-Object -First 1 -ExpandProperty tag_name) -replace '^choreo/v', ''
$Archive = "choreo_${Version}_windows_amd64.zip"
Invoke-WebRequest -Uri "https://github.com/eventsalsa/eventsalsa/releases/download/choreo/v${Version}/${Archive}" -OutFile $Archive
Invoke-WebRequest -Uri "https://github.com/eventsalsa/eventsalsa/releases/download/choreo/v${Version}/checksums.txt" -OutFile checksums.txt
Get-FileHash $Archive -Algorithm SHA256
Select-String $Archive checksums.txt
Expand-Archive -Path $Archive -DestinationPath .\choreo-bin
```

#### Build from source

Requires Go `1.27.4+`:

```bash
go install eventsalsa.dev/choreo/cmd/choreo@latest
```

| Package | Role |
| --- | --- |
| `eventsalsa.dev/choreo` | `Recorder`, `TraceState` propagation, `KindProjection` (`inline`/`async`), `KindPolicy`, `KindExternal`, JSONL export, and `Canonicalize` |
| `eventsalsa.dev/choreo/spec` | `.choreo` Event Storming DSL (`external`, `projection ... { on ... }`, `policy ... { on ... }`, `on <Event> { publishes ... }`, `@encrypt(erasable\|rotatable [, by: <field>])`), formatter, compiler, and live trace verifier |
| `eventsalsa.dev/choreo/lint` | Static DDD, projector/policy isolation (`CHOREO004`/`CHOREO104`), field-encryption & erasure hygiene (`CHOREO003`/`CHOREO006`/`CHOREO105`), version-chain, and cycle linter (`CHOREO002`–`CHOREO105`) |
| `eventsalsa.dev/choreo/lsp` | Pure-stdlib JSON-RPC 2.0 Language Server powering `choreo lsp` |
| `eventsalsa.dev/choreo/trace` | Non-intrusive decorators: `CommandMiddleware`, `RoutedCommandMiddleware`, `WrapEventStore`, inline & async projection wrappers, `WrapReactor`, `RunExternalCall`, `RunInboundExternal`, and `ForEvent` |
| `eventsalsa.dev/choreo/diff` | Structural `Compare`, Markdown PR summary generator (`RenderMarkdown`), and CI policy gate (`Check`) |
| `eventsalsa.dev/choreo/viewer` | Standalone offline HTML map & diff renderer (`RenderSnapshot`, `RenderDiff`, `BundleAssets`) with green Projector, lilac Policy, and pink External System stickies |
| `eventsalsa.dev/choreo/cmd/choreo` | CLI (`compile`, `render`, `diff`, `check`, `fmt`, `lint`, `verify`, `lsp`, `version`) for local workflows and CI |

## Wiring integration tests (keeping app code clean)

`eventsalsa.dev/choreo` and `choreo/trace` belong strictly in `*_test.go`, never inside your domain, infrastructure, delivery (`http/`), or production bootstrap packages. Choreography flows always start from entry commands rather than HTTP endpoints, keeping transport delivery separate, and entry vs. policy-dispatched commands derive strictly from causal topology (no domain ancestor vs. underneath an event or policy). When wrapping inline projections with `trace.WrapInlineProjection`, pass `readModel` as `<bc>.<projection_name>` (matching the spec compiler default; bare `<projection_name>` produces `~readModel` diffs). When your application wires persistence adapters, command buses, inline projections, consumer relays, and broker routers through clean constructors or DI, your integration test can wrap those dependencies around a `choreo.NewRecorder()` before dispatching commands:

```go
rec, err := choreo.NewRecorder()
if err != nil {
	return err
}

// Wrap persistence stores, inline projections, command buses, and consumer relays in your test setup:
orderStore := trace.WrapEventStore(rec, "ordering", rawOrderStore)
orderSummaryProj, err := trace.WrapInlineProjection(
	rec,
	"ordering",
	"ordering.order_summaries",
	&orderingprojections.OrderSummaryProjection{},
)
if err != nil {
	return err
}

traceMW, err := trace.CommandMiddleware(
	rec,
	"ordering",
	trace.WithActorExtractor(apphttp.ActorFromContext),
) // mounted between ObservabilityMiddleware and RetryMiddleware (or trace.RoutedCommandMiddleware on shared multi-BC buses)
if err != nil {
	return err
}

cmdBus, err := bootstrap.NewOrderingCommandBus(orderAdapter, traceMW)
if err != nil {
	return err
}

// WrapReactor records a lilac Policy sticky (`KindPolicy`, overridable via trace.WithPolicyName);
// pass trace.WithReactorAsRelay() when an outbox-free relay should forward causation invisibly:
relayReactor, err := trace.WrapReactor(rec, "ordering", eventRelay, trace.WithReactorAsRelay())
if err != nil {
	return err
}
```

:::tip
Ensure your command bus constructs `command.ObservabilityMiddleware()` outside `trace.CommandMiddleware` (so `obs.CommandID` already exists on `ctx`) and `command.RetryMiddleware` inside it (so retries stay nested under one command step).
:::

:::note[Actors stay at the edge (`http/` + `choreo`)]
Authenticate callers and enforce authorization (`401`/`403`) at the transport edge before invoking `command.Bus`, never via test-only bypass headers such as `X-Test-Actor`. `trace.WithActorExtractor` reads that verified role from `ctx` for choreography traces, while domain aggregates stay unaware of infrastructure actors and any persistence audit trail reads context inside `EventCodec.Encode(ctx, ...)`.
:::

### Tracing external system boundaries in tests

Production code (`<context>/infra/gateways/` for outbound gateways, ingress adapters in `delivery/` or `<context>/infra/`, wired through `bootstrap/`) owns all external transport clients, authentication, signature verification, status and error interpretation, retries, polling schedules, wire formats, and ACL translation (optionally documented in `infra.md`), and remains completely free of `choreo` imports. Inside `*_test.go`, point the real production adapters at local protocol stubs (for example, `httptest.Server`) and wrap them with thin decorators calling `trace.RunExternalCall` (outbound gateway port interface) and `trace.RunInboundExternal` (ingress adapter seam). Never implement gateway logic, ingress parsing, auth checks, or ACL translation in `*_test.go`, and never emit synthesized `RunExternalCall` or `RunInboundExternal` spans without running the real production adapter.

```go
// Outbound port decorator: policy reactor -> BoundaryOutboundACL -> KindExternal (PaymentGateway)
type tracedPaymentGateway struct {
	rec  *choreo.Recorder
	next payments.PaymentGateway // real production <ctx>/infra/gateways adapter
}

func (g *tracedPaymentGateway) SubmitCharge(ctx context.Context, req payments.ChargeRequest) error {
	return trace.RunExternalCall(ctx, g.rec, "payments", "PaymentGateway",
		func(extCtx context.Context) error {
			return g.next.SubmitCharge(extCtx, req)
		},
		trace.WithOutboundACL("PaymentGateway Outbound ACL"),
	)
}

// Ingress seam decorator: KindExternal (PaymentGateway) -> BoundaryInboundACL -> RecordPaymentNotification
type tracedPaymentIngress struct {
	rec  *choreo.Recorder
	next payments.PaymentIngress // real production ingress adapter
}

func (i *tracedPaymentIngress) HandleNotice(ctx context.Context, raw []byte) error {
	return trace.RunInboundExternal(ctx, i.rec, "payments", "PaymentGateway",
		func(aclCtx context.Context) error {
			return i.next.HandleNotice(aclCtx, raw)
		},
		trace.WithInboundACL("PaymentGateway Inbound ACL"),
	)
}
```

Commands dispatched inside `trace.RunInboundExternal` inherit `Step.External` automatically from the enclosing `BoundaryInboundACL` step. Keep unauthenticated or malformed edge failures outside `RunInboundExternal`, or stop at the boundary without dispatching a child command.

### Labeling test scenarios cleanly

Tag integration test contexts with `choreo.WithFlowKey(ctx, "happy-order")` before dispatching root commands so every trace groups under clear business scenario names in the viewer sidebar and PR diff tables:

```go
flowCtx := choreo.WithFlowKey(ctx, "happy-order")
if err := cmdBus.Dispatch(flowCtx, &orderingcommands.PlaceOrder{OrderId: orderID}); err != nil {
	return err
}
```

### Connecting external brokers (for example Watermill) in tests

`eventsalsa.dev/choreo` intentionally stays free of third-party broker dependencies. When modules communicate over an external bus like Watermill, keep a compact publisher wrapper and router middleware **inside your integration test** to forward `TraceState`, map published integration contracts (`BoundaryOutboundACL` + `BoundaryIntegrationEvent`), and trace inbound consumers (`BoundaryInboundACL` + `KindPolicy`):

```go
// Integration-test publisher wrapper: record Outbound ACL + Integration Event & inject metadata headers.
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
			ctx, _ = p.rec.BoundedContext(p.module).RecordStepCtx(ctx, &choreo.Step{
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryOutboundACL,
				Name:         spec.outboundACLName,
				Contract:     topic,
				Mapping:      spec.aclMapping,
			})
			ctx, _ = p.rec.BoundedContext(p.module).RecordStepCtx(ctx, &choreo.Step{
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryIntegrationEvent,
				Name:         spec.eventName,
				Contract:     topic,
				Mapping:      spec.eventMapping,
			})
		}
		injectTraceMetadata(ctx, msg) // writes x-choreo-trace-id, x-choreo-parent-id, x-choreo-flow
	}
	return p.inner.Publish(topic, messages...)
}
```

And on the consumer side in the integration test, attach `router.AddMiddleware(traceRouterMiddleware(rec))` before `router.Run` to restore `TraceState` from `msg.Metadata`, record any cross-module `BoundaryInboundACL` translation, and run the subscriber inside `rec.BoundedContext(module).RunInStep(ctx, &choreo.Step{Kind: choreo.KindPolicy, Name: policyName}, ...)` before dispatching the follow-up command. See the full test helper in [`choreo/examples/with-event-sourcing/integration_test/helpers_test.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/integration_test/helpers_test.go).

### Exporting traces and rendering maps / PR diffs

Integration tests should focus on driving public entrypoints and asserting application behavior while keeping HTML rendering and PR diffs outside test suites. When an operator or CI pipeline wants to inspect choreography or compare revisions, emit only the trace via an environment variable in test teardown (`CHOREO_TRACE_OUT` for a single-process compiled trace or `CHOREO_RAW_DIR` for multi-process raw spans):

```go
if rawDir := os.Getenv(choreo.EnvRawDir); rawDir != "" {
	if err := rec.FlushRaw(rawDir); err != nil {
		return err
	}
}
if traceOut := os.Getenv("CHOREO_TRACE_OUT"); traceOut != "" {
	if err := rec.WriteSnapshot(traceOut); err != nil {
		return err
	}
}
```

Then use the `choreo` CLI (or `choreo/viewer` and `choreo/diff`) outside your test suite to render the interactive map and compare any `base` trace against your PR `head` trace:

```bash
# 1. Render an offline interactive HTML map from a trace snapshot
choreo render -input head.json -output choreography-map.html

# 2. Or compile raw multi-process JSONL spans collected via CHOREO_RAW_DIR first
choreo compile -raw-dir ./tmp/raw -output head.json

# 3. Diff baseline vs. PR head into JSON, Markdown summary, and interactive diff HTML
choreo diff -base base.json -head head.json -base-ref main -head-ref "$GITHUB_HEAD_REF" \
  -json-out diff.json -md-out diff.md -html-out diff.html

# 4. Fail CI if any published integration contract vanished unexpectedly
choreo check -diff diff.json -fail-on-removed-contracts
```

## Specification-First Choreography (`.choreo` DSL)

Beyond visualizing test traces after code is written, `eventsalsa.dev/choreo` lets you sketch and review business flows up front in plain `.choreo` files using one file, a `specs/` directory, or files colocated inside each module.

:::note[Specification & conformance oracle, never codegen]
Within Kit's 4-step spec-first loop, `.choreo` is an **input specification** (Step 1: `choreo fmt` / `choreo lint`), a lightweight **schema parity anchor** (Step 3: `eventsalsa check-events` `EVENT005`), and an **output conformance oracle** verified against live `integration_test/` traces (Step 4: `choreo verify`). It is **not a compiled or code-generating DSL**. It never compiles into Go domain/infra code, Protobuf contracts, or SQL DDL (`spec.CompileSnapshot` compiles specs solely into an in-memory graph for `choreo render` / `diff` / `verify`). By design, `.choreo` stays intentionally loose and omits executable runtime boolean expressions, nested value-object struct graphs (`struct { ... }`), HTTP/gRPC route shapes, and concrete storage mechanics. Express branching via distinct domain events, declarative `when "<label>"` guard labels on policies and `publishes` clauses, and scenarios, and keep implementation details in Go (`domain/`, `events/vN`), Protobuf, and SQL.
:::

Declare human roles or partner system actors **inside** the bounded context with forward `dispatches`, symmetric with `policy` (`actor Customer { dispatches PlaceOrder }`, `actor SupportAgent { dispatches PlaceOrder }`). A `command` declaration specifies only `aggregate`, `rejects`, and `emits`, never `public`, `by`, or `from`. Repeated `actor <Name>` / `external <Name>` blocks merge across capability slices in the same context (`CHOREO002` fires only on duplicate `dispatches <Cmd>` inside the same `(bc, actor)` or `(bc, external)`). The same command may be triggered by any combination of `actor`, `external`, and `policy`, while transport/edge exposure (HTTP/CLI/gRPC routes and auth termination) lives in `infra.md` and delivery adapters. Only allow multiple actors to dispatch a single command when those distinct domain roles legitimately invoke the exact same ubiquitous business intent and invariant; otherwise split them into separate commands. Then name one concrete initiating actor (`by Customer`) or external system (`from Stripe`) on each `scenario` `step` (`CHOREO004` verifies it matches a declared `dispatches` in that context, protecting policy-only commands from accidental edge exposure).

Declare third-party systems outside our ownership and control **inside** each bounded context that interacts with them using `external <Name>` (rendered as pink External System stickies in `choreo/viewer`). Every boundary crossing declares an explicit `via "<ACL Name>"`: use bare `external <Name>` for outbound-only integrations and `external <Name> { dispatches <Cmd>, ... via "<Inbound ACL>" }` for inbound signals translated into commands (or rejected or dropped before any command executes). Model outbound external calls exclusively on policies via `calls <External> via "<Outbound ACL>"` (`CHOREO004` forbids direct `command` -> `external` calls so side-effect integration stays out of aggregate command handlers). External boundaries set `External` without a `Contract`, so replacing an external provider does not fail `choreo check -fail-on-removed-contracts`.

```choreo
context ordering {
  aggregate Order {
    snapshot every 3
  }

  projection order_summaries {
    table "ordering.order_summaries"
    delivery inline             // inline (solid green sticky) | async (dashed green sticky)
    on OrderPlaced
  }

  contract ordering.integration.order_placed.v1 {
    name "OrderPlaced v1"
  }

  contract ordering.integration.legacy_order.v0 deprecated

  event OrderPlaced v1 frozen {
    aggregate Order
    fields {
      order_id: string
      customer_id: string
    }
  }

  command PlaceOrder {
    aggregate Order
    rejects "empty order", "already placed"
    emits OrderPlaced
  }

  actor Customer { dispatches PlaceOrder }
  actor SupportAgent { dispatches PlaceOrder }

  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
    publishes ordering.integration.legacy_order.v0 via "Legacy Order Outbound ACL" when "order is not a reversal"
  }

  policy FulfillmentPolicy {
    on OrderConfirmed {
      dispatches RequestFulfillment
    }
  }
}

context payments {
  aggregate Payment

  event ChargeRequested v1 {
    aggregate Payment
  }

  event PaymentCaptured v1 {
    aggregate Payment
  }

  event PaymentDeclined v1 {
    aggregate Payment
  }

  command RecordPaymentNotification {
    aggregate Payment
    emits PaymentCaptured, PaymentDeclined
  }

  external Stripe {
    dispatches RecordPaymentNotification via "Stripe Inbound ACL"
  }

  external FraudCheck

  policy ChargePolicy {
    on ChargeRequested {
      calls Stripe via "Stripe Outbound ACL"
    }
    on ChargeRequested when "high value order" {
      calls FraudCheck via "FraudCheck Outbound ACL"
    }
  }
}

scenario "happy-order" {
  step ordering.PlaceOrder by Customer
  step payments.RecordPaymentNotification from Stripe -> PaymentCaptured
}

scenario "payment-declined" {
  step payments.RecordPaymentNotification from Stripe -> PaymentDeclined
}

scenario "high-value-order-review" {
  step ordering.PlaceOrder by Customer {
    ordering.OrderPlaced when "order is not a reversal"
    payments.ChargePolicy when "high value order"
  }
}

scenario "stripe-charge-failure" {
  step ordering.PlaceOrder by Customer {
    payments.Stripe -> rejected
  }
}

scenario "empty-order-rejected" {
  step ordering.PlaceOrder by Customer -> rejected
}
```

Scenarios follow a minimal `step` grammar:

```text
scenario_decl := "scenario" STRING "{" step_decl* "}"
step_decl     := "step" QUALIFIED_IDENT initiator [ "->" step_outcome ] [ "{" step_rule* "}" ]
initiator     := "by" IDENT | "from" IDENT
step_outcome  := "rejected" | "noop" | ident_list
ident_list    := IDENT ( "," IDENT )*
step_rule     := QUALIFIED_IDENT ( "->" rule_outcome | "when" STRING )
rule_outcome  := "rejected" | "noop" | ident_list
```

- **Explicit initiator:** Every `step` requires exactly one `by <Actor>` or `from <External>` matching a declared `dispatches` entry in that bounded context.
- **Minimal success paths:** Omitting `-> ...` means the entry command succeeds; deterministic single-event or zero-event commands require no outcome or `{ ... }` body.
- **Multi-emit event selection:** Commands declaring multiple `emits` require explicit event selection (`-> Ev1[, Ev2]`) both on entry steps and downstream command rules.
- **Entry refusals and no-ops:** Entry `-> rejected` and `-> noop` carry no `{ ... }` body.
- **Downstream rules inside `{ ... }`:**
  - `<ctx>.<Cmd> -> Ev1[, Ev2]` selects emitted events for a multi-emit downstream command.
  - `<ctx>.<Cmd> -> rejected|noop` marks a downstream command as rejected or an idempotent no-op.
  - `<ctx>.<Policy> when "<label>"` opts into a guarded policy rule (unguarded rules always run).
  - `<ctx>.<Event> when "<label>"` opts into a guarded `on <Event> { publishes ... when "<label>" }` rule (unguarded publishes always run; live traces omitting a guarded publish pass `choreo verify` without false missing-contract mismatches).
  - `<ctx>.<External> -> rejected` models a failing outbound external call: both the ACL and external system record `OutcomeRejected`, and the policy continues compensating siblings unless also marked `-> rejected`.
  - `<ctx>.<Policy> -> rejected` marks the policy itself as rejected.
- **Strict validation:** Empty bodies, duplicate rules, unused rules, and unrequested branches fail loudly.
- **Uncovered preview maps:** When previewing specs whose scenarios leave declared actors or external systems uncovered, `choreo render` synthesizes one distinct dashed path per uncovered declared actor and per uncovered declared external system.

Use the CLI to keep designs consistent and prove that your running application matches the spec:

```bash
# Format .choreo files and check DDD, projector/policy boundaries, encryption hygiene, and cycle rules (CHOREO002-CHOREO105)
choreo fmt -w ./specs
choreo lint -strict -base /path/to/main/specs ./specs

# Preview an interactive map or PR diff directly from .choreo files before writing Go code
choreo render -input ./specs -output ./spec-preview.html
choreo diff -base /path/to/main/specs -head ./specs -html-out ./spec-diff.html

# Verify live integration traces match the .choreo specification
choreo verify -spec ./specs -trace ./artifacts/choreography-trace.json
```

### Field encryption attributes (`@encrypt`)

Declare encryption lifecycles directly inside `event` and `contract` `fields {}` blocks using `@encrypt(erasable | rotatable [, by: <field>])`:

```choreo
context accounts {
  event AccountCreated v1 frozen {
    aggregate Account
    fields {
      account_id: uuid
      customer_id: string
      customer_email: string @encrypt(erasable, by: customer_id)
      api_token: string @encrypt(rotatable)
    }
  }
}
```

- **`@encrypt(erasable)`** marks PII protected with a non-rotatable subject-scoped DEK erased via `DestroyKeys` (`eventsalsa.dev/encryption/postgres`).
- **`@encrypt(rotatable)`** marks operational secrets or credentials protected with a rotatable DEK (`RotateKey` / `RewrapKeys`).
- **Optional `by: <field>`** binds the DEK scope key to another field in the same `fields {}` block when the aggregate stream ID itself is not the key subject (for example `by: customer_id` or `by: tenant_id`). Omit `by:` when the aggregate stream ID is the scope ID.
- `choreo fmt` formats `@encrypt(...)` canonically before `@optional` / `@nullable`; bare `@encrypt` without a lifecycle and removed constructs (`@pii`, `@blind_index`, `crypto_shred`) fail parsing (`CHOREO001`). Keep blind indexes in `infra.md` and Go persistence rather than `.choreo`.

`choreo lint` (`eventsalsa.dev/choreo/lint`) enforces three encryption hygiene and compatibility diagnostics:

| Code | Severity | What it checks |
| :--- | :--- | :--- |
| `CHOREO003` | Error | Any `@encrypt(..., by: <field>)` target field must exist in the **same** `fields {}` block and must **not** itself carry `@encrypt(...)`. |
| `CHOREO006` | Error | Mutating an `@encrypt` lifecycle (`erasable` ↔ `rotatable`) or `by: <field>` target on a `frozen` event against `-base` fails compatibility (introduce `v2 upcasts v1` instead). |
| `CHOREO105` | Warning | Declaring `@encrypt(erasable)` on a published `contract` field emits a warning because integration contracts cross bounded-context boundaries with stateless in-transit DEKs; prefer data minimization or explicit cross-context erasure coordination (`@encrypt(rotatable)` does not warn). |

#### Remediating `CHOREO105` on `@encrypt(erasable)` contracts

Stateless transit DEKs cannot be crypto-shredded once a message leaves the producer. When `choreo lint` emits `CHOREO105` on a contract field marked `@encrypt(erasable)`, pick one of:

1. **Minimize:** Omit the sensitive field from the integration contract altogether.
2. **Claim-check:** Publish only an opaque reference ID and let authorized consumers fetch current state via API or query.
3. **Cross-BC erasure fan-out:** Keep the contract field only when downstream contexts genuinely need it, and propagate erasure events so each downstream context destroys its own at-rest subject key.

For verifying that `@encrypt(...)` declarations match `eventmap-gen -custom` codecs in Go persistence packages, see [`eventsalsa check-events` (`EVENT006`)](../kit/#event-schema-verification-eventsalsa-check-events).

### Recommended multi-file layout

Small one-file sketches work fine when getting started, and `choreo` intentionally never enforces a directory structure (`choreo fmt`, `choreo lint`, `choreo lsp`, and `eventsalsa check-events` walk folders recursively and merge `context <name> { ... }` blocks across files via `spec.MergeFiles`). As a system grows, avoid piling flows into a single `scenarios.choreo` or one giant flat `scenarios/` directory; scope scenarios inside the bounded context that initiates them:

```text
specs/
├── ordering/
│   ├── ordering.choreo                # Context model (including actor/external blocks; or split into capability slices)
│   └── scenarios/                     # Scenarios rooted in ordering commands (subfolders allowed)
│       ├── fulfillment.choreo
│       └── cancellation.choreo
├── payments/
│   ├── payments.choreo
│   └── scenarios/
│       └── refunds.choreo
└── journeys/                          # Optional: multi-context sagas spanning multiple root commands
    └── checkout_dispute.choreo
```

Teams preferring module-owned specs can use the same layout colocated at `internal/<module>/specs/` alongside shared `specs/journeys/`.

### Editor Support (`choreo lsp`, Zed, Sublime, `bat` & `delta`)

`eventsalsa.dev/choreo` ships a zero-dependency Language Server (`choreo lsp`) providing live diagnostics, cross-file go-to-definition, find-references, hover cards, document outlines, completion, and format-on-save.

For [Zed](https://zed.dev), install the Tree-sitter grammar and extension from [`choreo/editors/zed`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/editors/zed) (`zed: install dev extension`). When `choreo` is not already on `PATH` (or `$GOPATH/bin` / `$HOME/go/bin`), the Zed extension automatically downloads the matching `choreo` binary from [GitHub Releases](https://github.com/eventsalsa/eventsalsa/releases), or you can install it from source via `go install eventsalsa.dev/choreo/cmd/choreo@latest`. Other editors can attach directly to `choreo lsp` over stdio.

For **Sublime Text**, **`bat`**, and **`git-delta` (`delta`)** CLI diffs, install [`choreo/editors/sublime/choreo.sublime-syntax`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/editors/sublime/choreo.sublime-syntax) into `bat`'s syntax directory and rebuild the shared `syntect` cache (on Debian/Ubuntu, `bat` may be packaged as `batcat`):

```sh
BAT_BIN="$(command -v bat || command -v batcat)"
SYNTAX_DIR="$("$BAT_BIN" --config-dir)/syntaxes"
mkdir -p "$SYNTAX_DIR"
curl -fsSL \
  https://raw.githubusercontent.com/eventsalsa/eventsalsa/main/choreo/editors/sublime/choreo.sublime-syntax \
  -o "$SYNTAX_DIR/choreo.sublime-syntax"
"$BAT_BIN" cache --build
"$BAT_BIN" --list-languages | grep -i choreo
delta --list-languages | grep -i choreo   # when delta is installed
```

Once built, `git -c core.pager=delta diff ... -- specs/` highlights `.choreo` files automatically with no extra flags. For Sublime Text, copy `choreo.sublime-syntax` into `Packages/User/`.

## Runnable example

Explore [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing) (its [`specs/`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing/specs) context-scoped multi-file layout under `specs/ordering/` and `specs/payments/`, and generated outputs under [`artifacts/`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing/artifacts)), which extends the [`cqrs` Iteration 5](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-5) Ordering + Payments system with signed HMAC bearer authentication in top-level [`http/`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing/http) (`http/auth.go`, rejecting invalid callers with `401`/`403` before `command.Bus`), pure `bootstrap/` DI, `choreo/trace` (`trace.WithActorExtractor`), a PostgreSQL + Watermill integration suite covering `Customer`, `SupportAgent`, and auth rejection scenarios while optionally emitting traces (`CHOREO_TRACE_OUT`), and `spec_conformance_test.go` verifying live traces against `.choreo` (with zero `choreo` dependencies inside `internal/`, `bootstrap/`, or `http/`).
