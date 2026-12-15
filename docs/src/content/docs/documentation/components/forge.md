---
title: Forge (AI Kit)
description: Official Eventsalsa AI Factory rules, workflow skills, curated packs, go-arch-lint boundary enforcement, and domain event schema linter via eventsalsa.dev/forge.
---

AI coding assistants work far better when a codebase gives them concrete architectural guardrails instead of expecting every prompt to reinvent package boundaries, transaction ownership, and schema compatibility rules.

`eventsalsa.dev/forge` gives both human teams and AI agents a **three-layer architecture kit** for Go services—paired with `go-arch-lint` Clean Architecture enforcement and a pure-stdlib AST domain event schema checker (`forge check-events`) in local tests and CI:

- **Slim universal Base (`forge init`):** Installs concise, layout-agnostic architectural rules (dependency direction over rigid folder trees, pure domain, presentation-only `query.Bus` reads, atomic write boundaries) plus 2 core skills (`eventsalsa-domain`, `eventsalsa-cqrs`) across **Zed** (`.rules`), **Antigravity** (`.agents/`), **Claude Code** (`CLAUDE.md` + `.claude/skills/`), **Cursor** (`.cursor/rules/`), and shared **`AGENTS.md`**.
- **Opt-in `-addons`:** Enable only the component and ecosystem guides your service actually uses—across 14 focused skills (`postgres`, `event-sourcing`, `consumer`, `watermill`, `encryption`, `choreo`, `storming`, `fx`, `proto-buf`, `pr-workflows`, `openapi-ogen`, `testcontainers`, `go-arch-lint`, `github-ci`)—without bloating AI context windows.
- **Single-flag `-packs`:** Bootstrap common stacks in one command (`cqrs-postgres`, `event-sourcing`, or `ai-factory`, each including `go-arch-lint`), optionally layering extra `-addons` on top.
- **Boundary & event gates (`go-arch-lint check` & `forge check-events`):** Enforce per-context Clean Architecture import boundaries via `.go-arch-lint.yml`, automatically discover `eventmap-gen`-backed or conventional domain events (`-discovery auto|eventmap-gen`), guard committed `events/v1`..`vN` structs against breaking changes (`EVENT001`–`EVENT004`), and enforce parity with `.choreo` event declarations (`EVENT005`).

![Editor workspace split view showing .choreo syntax highlighting, inline choreo lsp CHOREO004 diagnostic, managed .rules with layout-agnostic Clean Architecture rules and eventsalsa-forge markers, and passing go-arch-lint check, forge check-events, and choreo verify output](../../../../assets/diagrams/forge-zed-workspace.png)

*Workspace split view on [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing): `.choreo` syntax highlighting matching `choreo/editors/zed` (`highlights.scm`), an inline `choreo lsp` `CHOREO004` diagnostic catching a projection attempting side-effecting `publishes`, the `.rules` file managed by `forge init -targets zed -packs ai-factory` with layout-agnostic dependency rules and preserved team notes below `<!-- eventsalsa-forge:end -->`, and passing `go-arch-lint check`, `forge check-events`, and `choreo verify` CLI runs.*

## How it works

When you pair `forge` (especially the `ai-factory` pack or `choreo` + `event-sourcing` add-ons) with `eventsalsa.dev/choreo` and `eventsalsa.dev/spectest`, humans and AI assistants operate inside a closed 4-step feedback loop where design specs, Go compilers, AST gates, and live integration traces keep each other honest:

<div class="diagram-light">

![How eventsalsa.dev/forge works schematic showing the 4-step closed AI Factory loop across Spec and Rules, Pure Domain, Infra and AST Gates via go-arch-lint and check-events, and Live Verification](../../../../assets/diagrams/forge-architecture.jpg)

</div>

<div class="diagram-dark">

![How eventsalsa.dev/forge works schematic showing the 4-step closed AI Factory loop across Spec and Rules, Pure Domain, Infra and AST Gates via go-arch-lint and check-events, and Live Verification](../../../../assets/diagrams/forge-architecture-dark.jpg)

</div>

1. **Spec & Rules (`choreo fmt` / `choreo lint` + `forge init`):** Define the **input specification** in `.choreo`—modeling actors, bounded contexts, commands, rejections, frozen event versions, projections, policies, and business scenarios—while `forge` pins the shared architectural rules in `.rules`, `.agents/`, `CLAUDE.md`, `.cursor/rules/`, and `AGENTS.md`.
2. **Pure Domain (`Decider[S, E]` & `spectest`):** Implement `Initial`, `Evolve`, and `Decide` inside your domain package (for example `internal/<module>/domain/` or `internal/component/<ctx>/domain/`) with zero database, broker, or serialization imports, proving invariants in microseconds with deterministic `spectest` cases.
3. **Infra & architecture/event gates (`go-arch-lint check` & `forge check-events`):** Wire PostgreSQL adapters (`store`, `snapshot`, `consumer`, `cqrs/persistence/postgres`), Watermill relays/subscribers, thin `http/`/`grpc/` edges, and `bootstrap/` DI (optionally with Uber `fx`), enforce descriptive per-context boundaries in `.go-arch-lint.yml` with `go-arch-lint check` so bounded contexts cannot cross-import each other, and run `forge check-events -dir .` (with automatic `eventmap-gen` usage sniffing or strict `-discovery eventmap-gen`) to verify `EVENT001`–`EVENT004` plus `EVENT005` lightweight `.choreo` event parity.
4. **Live Verification (`choreo verify` & `choreo diff`):** Exercise the running application through authenticated public entrypoints in `integration_test/` with `choreo/trace`, export `CHOREO_TRACE_OUT`, use `.choreo` as the **output conformance oracle** (`choreo verify`) proving live traces satisfy every declared flow and scenario, and feed behavioral diffs and `v1 -> v2` schema evolution cleanly into PR review.

### Role of `.choreo` in the 4-step loop

`.choreo` acts strictly as an **input design specification** (Step 1), a **lightweight event-schema parity anchor** (Step 3, `EVENT005`), and an **output conformance oracle** verified against live `integration_test/` execution traces (Step 4, `choreo verify`).

- **Not a compiled or code-generating DSL:** `.choreo` never compiles into Go domain or infrastructure code, Protobuf `.proto` contracts, or SQL DDL (`choreo compile` canonicalizes runtime JSONL spans into `choreography-trace.json`, and `spec.CompileSnapshot` builds a diagram/verification graph in memory).
- **Intentionally left loose on runtime and implementation details:** `.choreo` deliberately excludes runtime boolean guards or payload predicates (`when ...`), full nested value-object struct graphs (`struct { ... }`), HTTP/gRPC route shapes, and concrete storage mechanics. Model conditional branching in `.choreo` through distinct domain events, command `rejects` reasons, and separate scenarios, while keeping runtime predicates, nested value objects, transport contracts, and storage schemas in Go (`domain/`, `events/vN`), Protobuf, and SQL.

## Installation & CLI

### Prebuilt release binaries

Download prebuilt static binaries and Debian `.deb` packages for Linux (`amd64`, `arm64`), macOS (`darwin` Apple Silicon `arm64` & Intel `amd64`), and Windows (`amd64`, `arm64`) from [GitHub Releases](https://github.com/eventsalsa/eventsalsa/releases) under `forge/v*` tags alongside `checksums.txt`:

| OS / Package | Architecture | Asset |
| :--- | :--- | :--- |
| Linux | `amd64` / `arm64` | `forge_<version>_linux_amd64.tar.gz`, `forge_<version>_linux_arm64.tar.gz` |
| Debian / Ubuntu (`.deb`) | `amd64` / `arm64` | `forge_<version>_linux_amd64.deb`, `forge_<version>_linux_arm64.deb` |
| macOS (`darwin`) | Apple Silicon (`arm64`) / Intel (`amd64`) | `forge_<version>_darwin_arm64.tar.gz`, `forge_<version>_darwin_amd64.tar.gz` |
| Windows | `amd64` / `arm64` | `forge_<version>_windows_amd64.zip`, `forge_<version>_windows_arm64.zip` |

Verify the download against `checksums.txt`, ensure the extracted binary is executable on Linux/macOS (`chmod +x`), and place it on your `PATH`:

```bash
# Example for Linux amd64 (use `shasum -a 256 -c -` on macOS and replace OS/arch as needed)
VERSION="0.0.2"
ARCHIVE="forge_${VERSION}_linux_amd64.tar.gz"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/forge/v${VERSION}/${ARCHIVE}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/forge/v${VERSION}/checksums.txt"
grep "${ARCHIVE}" checksums.txt | sha256sum -c -
tar -xzf "${ARCHIVE}" forge
chmod +x forge
sudo install -m 0755 forge /usr/local/bin/forge
forge --version
```

On Debian / Ubuntu (`.deb`, installs `/usr/bin/forge`):

```bash
VERSION="0.0.2"
DEB="forge_${VERSION}_linux_amd64.deb"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/forge/v${VERSION}/${DEB}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/forge/v${VERSION}/checksums.txt"
grep "${DEB}" checksums.txt | sha256sum -c -
sudo apt install "./${DEB}"
forge --version
```

On Windows (PowerShell):

```powershell
$Version = "0.0.2"
$Archive = "forge_${Version}_windows_amd64.zip"
Invoke-WebRequest -Uri "https://github.com/eventsalsa/eventsalsa/releases/download/forge/v${Version}/${Archive}" -OutFile $Archive
Invoke-WebRequest -Uri "https://github.com/eventsalsa/eventsalsa/releases/download/forge/v${Version}/checksums.txt" -OutFile checksums.txt
Get-FileHash $Archive -Algorithm SHA256
Select-String $Archive checksums.txt
Expand-Archive -Path $Archive -DestinationPath .\forge-bin
```

### Install from source

Requires Go `1.27.4+` (the `forge` CLI uses only the Go standard library):

```bash
# Install the forge CLI (pure Go standard library, zero external dependencies)
go install eventsalsa.dev/forge/cmd/forge@latest

# Optional: import eventsalsa.dev/forge or eventcheck in Go unit tests or tools
go get eventsalsa.dev/forge
```

Use `forge list` at any time to inspect the exact targets, core skills, curated packs, and optional add-ons compiled into your CLI binary:

```bash
forge list
```

```text
Targets: agents-md, antigravity, claude, cursor, zed
Rules:   eventsalsa (Clean Architecture, CQRS & event schema invariants)
Skills (2):
  - eventsalsa-cqrs          Separate command.Bus writes from presentation-only query.Execute reads, error classification, middleware order, and causal observability.
  - eventsalsa-domain        Pure functional Decider design, plain sentinel rejections, domain policies, and deterministic eventsalsa.dev/spectest suites.
Packs (3, opt-in via -packs):
  - ai-factory               Full spec-driven DDD AI Factory (.choreo, Protobuf, crypto-shredding, go-arch-lint, CI) [choreo, consumer, encryption, event-sourcing, github-ci, go-arch-lint, postgres, proto-buf, testcontainers, watermill]
  - cqrs-postgres            Relational CQRS with PostgreSQL transactions, testcontainers-go, and go-arch-lint [go-arch-lint, postgres, testcontainers]
  - event-sourcing           Schema-isolated Event Sourcing (store/snapshot, consumer, Watermill, PostgreSQL, go-arch-lint) [consumer, event-sourcing, go-arch-lint, postgres, testcontainers, watermill]
Add-ons (14, opt-in via -addons):
  - choreo                   Drive architecture and integration conformance with non-generative .choreo specs (Step 1 input + EVENT005/choreo verify oracle), choreo diff, and test-only trace wrappers.
  - consumer                 Run async Projectors and Reactors reliably behind pg_snapshot_xmin with eventsalsa.dev/consumer.
  - encryption               Protect PII and operational secrets in immutable event streams with eventsalsa.dev/encryption, KMS, key lifecycles, and blind indexes.
  - event-sourcing           Model immutable event streams with eventsalsa.dev/store, schema evolution (eventmap-gen), check-events, and snapshot adapters.
  - fx                       Compose Eventsalsa services with Uber fx cleanly without locking out test-time choreo/trace decorators or leaking net/http into bootstrap.
  - github-ci                Configure least-privilege GitHub Actions workflows automating lint, tests, architecture/event gates, and security scans.
  - go-arch-lint             Configure .go-arch-lint.yml (v3) descriptive per-context components and vendor allowlists across single-service or monorepo Go layouts.
  - openapi-ogen             Build contract-first REST handlers via ogen delegating to CQRS command/query boundaries without domain/infra coupling.
  - postgres                 Configure cqrs/persistence/postgres transactions, inline projections, EventCodec pool wiring, and PgBouncer compatibility.
  - pr-workflows             Fit eventsalsa choreography checks, diffs, and graph screenshots cleanly into standard pull request workflows.
  - proto-buf                Wire Protobuf public contracts safely across commands, queries, HTTP/protojson, and Watermill integration events.
  - storming                 Guide domain experts and stakeholders from ideas to validated .choreo specs and an engineer-ready domain brief.
  - testcontainers           Run real PostgreSQL integration tests with shared container lifecycles, sufficient pool limits, and pure scenario traces.
  - watermill                Connect eventsalsa modules or external brokers cleanly via Watermill relays, outboxes, and typed inbound subscribers.
```

## Greenfield bootstrap (`forge init`)

Start with the slim universal base when scaffolding a clean CQRS service, or opt into a curated `-packs` bundle and extra `-addons` as your stack grows:

```bash
# 1. Minimal universal base across all 5 supported targets (default: -targets all)
forge init

# 2. Target specific tools only (comma-separated: agents-md, antigravity, claude, cursor, zed)
forge init -targets zed,antigravity,agents-md

# 3. Curated pack: relational CQRS on PostgreSQL (go-arch-lint + postgres + testcontainers)
forge init -targets zed,antigravity,agents-md -packs cqrs-postgres

# 4. Curated pack + extra add-ons (Event Sourcing stack + Uber fx DI + OpenAPI/ogen + Protobuf contracts)
forge init -targets zed,antigravity,claude -packs event-sourcing -addons fx,proto-buf,openapi-ogen

# 5. Full AI Factory pack (.choreo, Event Sourcing, Watermill, KMS crypto-shredding, CI)
forge init -targets zed,antigravity,agents-md -packs ai-factory

# 6. Preview every planned file write without modifying disk
forge init -dry-run -packs ai-factory
```

### Exact files created per target

`forge init` writes only the files needed for your selected `-targets`. When `-packs` or `-addons` are enabled, Antigravity and Claude also receive matching `eventsalsa-<id>/SKILL.md` directories, while single-file targets (`zed`, `agents-md`, `cursor`) embed a concise, non-duplicated active skill index inside their managed output.

| Target flag | Generated layout (base) | Added when `-packs` / `-addons` are active |
| :--- | :--- | :--- |
| `zed` | `.rules` | Appends `<!-- eventsalsa-forge-addons: ... -->` and lists active add-on skills once inside the `Active Eventsalsa Skills` index in `.rules` |
| `agents-md` | `AGENTS.md` | Appends `<!-- eventsalsa-forge-addons: ... -->` and lists active add-on skills once inside the `Active Eventsalsa Skills` index in `AGENTS.md` |
| `claude` | `CLAUDE.md`, `.claude/skills/eventsalsa-cqrs/SKILL.md`, `.claude/skills/eventsalsa-domain/SKILL.md` | Updates `CLAUDE.md` (`Active Eventsalsa Skills` index + marker) and installs `.claude/skills/eventsalsa-<id>/SKILL.md` for each active add-on |
| `antigravity` | `.agents/rules/eventsalsa.md`, `.agents/skills/eventsalsa-cqrs/SKILL.md`, `.agents/skills/eventsalsa-domain/SKILL.md` | Updates `eventsalsa.md` (`Active Eventsalsa Stack Skills` + marker) and installs `.agents/skills/eventsalsa-<id>/SKILL.md` for each active add-on |
| `cursor` | `.cursor/rules/eventsalsa.mdc` *(with `alwaysApply: true` frontmatter)* | Appends `<!-- eventsalsa-forge-addons: ... -->` and `Active Eventsalsa Stack Skills` summaries inside `eventsalsa.mdc` |

Running `forge init -dry-run` with `-targets all` (Base only) illustrates the exact managed output:

```text
[dry-run] created   .agents/rules/eventsalsa.md
[dry-run] created   .agents/skills/eventsalsa-cqrs/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-domain/SKILL.md
[dry-run] created   .claude/skills/eventsalsa-cqrs/SKILL.md
[dry-run] created   .claude/skills/eventsalsa-domain/SKILL.md
[dry-run] created   .cursor/rules/eventsalsa.mdc
[dry-run] created   .rules
[dry-run] created   AGENTS.md
[dry-run] created   CLAUDE.md
```

## Core embedded base

Always installed regardless of `-packs` or `-addons`, keeping baseline rules crisp and stack-agnostic:

| Artifact | Focus |
| :--- | :--- |
| `rules/eventsalsa.md` | Layout-agnostic Clean Architecture (**dependency direction over rigid folder trees**, e.g. `internal/<module>/{domain,public,infra}`, nested `internal/component/<ctx>`, or monorepos), single-responsibility files, pure domain, module & layer isolation, immutable versioned public contracts and `events/vN` structs, presentation-only `query.Bus`, one-command/one-aggregate atomic tx safety (banning handler or client multi-command orchestration), edge auth, and baseline verification gates (`go-arch-lint check`, `forge check-events`) |
| `eventsalsa-domain` | Pure functional `Decider[S, E]` (`Initial`, `Evolve`, `Decide`), strict one-command/one-aggregate scoping (`Decide` per stream; cross-aggregate flows via committed events and policies/reactors rather than multi-aggregate commands or caller orchestration), idempotent `nil, nil` no-ops, plain sentinel rejections + pure policies, deterministic `spectest.For(t, initial, evolve)`, and directory-versioned `events/vN` packages |
| `eventsalsa-cqrs` | Strict write/read split (`command.Bus` vs `query.Execute[R]`), single-command edge dispatch & atomic single-aggregate tx boundaries (banning chained `command.Bus.Dispatch` or client multi-command orchestration), concrete type registration, `WithErrorClassifier` vs `RetryMiddleware` ordering, `ObservabilityMiddleware` causation, default passthrough errors, and versioned public contracts |

## Spec-to-live-trace workflow (`with-event-sourcing`)

To see how all 4 steps of the AI Factory loop work in real Go code, inspect [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing). It wires two bounded contexts (`ordering` and `payments`) over PostgreSQL (`store`, `snapshot`, `consumer`, `cqrs/persistence/postgres`) and Watermill using Protobuf contracts and HTTP bearer authentication.

### 1. Design and lint `.choreo` specs (`specs/`)

External roles live in [`specs/actors.choreo`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/specs/actors.choreo), each bounded context declares its model in `specs/<context>/<context>.choreo`, and scenarios live under `specs/<context>/scenarios/`:

```text
// specs/actors.choreo
actor Customer
actor SupportAgent
```

```text
// specs/ordering/ordering.choreo (excerpt)
context ordering {
  aggregate Order {
    snapshot every 3
  }

  projection order_summaries {
    on OrderCreated, OrderItemAdded, OrderPlaced, OrderConfirmed, OrderCanceled, FulfillmentRequested
  }

  contract ordering.integration.order_placed.v1

  event OrderPlaced v1 frozen {
    aggregate Order
  }

  command PlaceOrder public by Customer, SupportAgent {
    aggregate Order
    rejects "empty order", "already placed"
    emits OrderPlaced
  }

  on OrderPlaced {
    publishes ordering.integration.order_placed.v1 via "OrderPlaced Outbound ACL"
  }

  on OrderConfirmed {
    publishes ordering.integration.order_confirmed.v1 via "OrderConfirmed Outbound ACL"
  }

  policy FulfillmentPolicy {
    on OrderConfirmed {
      dispatches RequestFulfillment
    }
  }

  policy PaymentPolicy {
    on contract payments.integration.payment_captured.v1 via "PaymentCaptured Inbound ACL" {
      dispatches ConfirmOrder
    }
  }
}
```

Scenarios in [`specs/ordering/scenarios/fulfillment.choreo`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/specs/ordering/scenarios/fulfillment.choreo) specify the initiating actor and expected downstream cross-context outcomes:

```text
scenario "happy-order" {
  flow ordering.CreateOrder by Customer -> succeeded {
    reaches ordering.OrderCreated
  }
  flow ordering.AddOrderItem by Customer -> succeeded {
    reaches ordering.OrderItemAdded
  }
  flow ordering.PlaceOrder by Customer -> succeeded {
    reaches ordering.OrderPlaced, payments.PaymentCaptured, ordering.OrderConfirmed, ordering.FulfillmentRequested
    publishes ordering.integration.fulfillment_requested.v1
  }
}
```

Format and statically lint specs before writing Go code:

```bash
choreo fmt -w ./specs
choreo lint -strict ./specs
# Choreography spec lint passed (2 context(s), 4 scenario(s))
```

Notice what `ordering.choreo` intentionally leaves out: there are no `when` guards encoding `state.ItemCount <= 0 || state.TotalCents <= 0`, no nested `struct { ... }` value-object graphs, and no HTTP paths or SQL table definitions. Instead, `.choreo` captures the behavioral contract—expressing branching via distinct domain events (such as `payments.PaymentCaptured` vs. `payments.PaymentDeclined` in [`payments.choreo`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/specs/payments/payments.choreo)) and scenarios—while Go (`domain/`, `events/vN`), Protobuf, and SQL own the concrete implementation.

### 2. Implement pure domain deciders and `spectest` (`internal/ordering/domain/`)

Domain packages stay 100% pure Go stdlib. In [`internal/ordering/domain/order.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/internal/ordering/domain/order.go) and [`place_order.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/internal/ordering/domain/place_order.go), `InitialOrder`, `EvolveOrder`, and `DecidePlaceOrder` express transitions without touching SQL or brokers:

```go
func DecidePlaceOrder(state Order, _ PlaceOrder) ([]any, error) {
	switch state.Status {
	case "":
		return nil, ErrNotCreated
	case StatusDraft:
	case StatusPlaced:
		return nil, ErrAlreadyPlaced
	case StatusConfirmed, StatusFulfillmentRequested:
		return nil, ErrAlreadyConfirmed
	case StatusCanceled:
		return nil, ErrAlreadyCanceled
	}
	if state.ItemCount <= 0 || state.TotalCents <= 0 {
		return nil, ErrEmptyOrder
	}
	return []any{events.OrderPlaced{
		CustomerID: state.CustomerID,
		TotalCents: state.TotalCents,
	}}, nil
}
```

[`internal/ordering/domain/decider_test.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/internal/ordering/domain/decider_test.go) verifies every command path and sentinel rejection in memory using [`eventsalsa.dev/spectest`](../spectest/):

```go
spec := spectest.For(t, domain.InitialOrder, domain.EvolveOrder)

spec.Given(
	events.OrderCreated{CustomerID: "cust-42"},
).When("ord-1", domain.PlaceOrder{OrderID: "ord-1"}, domain.DecidePlaceOrder).
	ThenErrorIs(domain.ErrEmptyOrder)

spec.Given(
	events.OrderCreated{CustomerID: "cust-42"},
	events.OrderItemAdded{SKU: "SKU-BOOT", UnitCents: 5000, Quantity: 2},
	events.OrderItemAdded{SKU: "SKU-SOCK", UnitCents: 2450, Quantity: 2},
).When("ord-1", domain.PlaceOrder{OrderID: "ord-1"}, domain.DecidePlaceOrder).
	Then(events.OrderPlaced{CustomerID: "cust-42", TotalCents: 14900})
```

### 3. Wire infra, `bootstrap/`, `http/`, and run architecture/event gates

Keep persistence, inline projections (`OrderSummaryProjection`), `consumer.Reactor` relays (`EventRelay`), and Watermill subscribers isolated inside `internal/<module>/infra/`. In [`bootstrap/cqrs.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/bootstrap/cqrs.go), command buses mount middlewares outermost-first (`rejectionClassifierMiddleware` -> `ObservabilityMiddleware` -> optional test wrappers -> `RetryMiddleware` matching `cqrspostgres.IsConcurrencyConflict`) without importing `net/http` or `eventsalsa.dev/choreo`.

Thin edge handlers in [`http/orders.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/http/orders.go) depend only on `public/commands`, `public/queries`, `cqrs/command`, and `cqrs/query` (never `domain` or `infra`), authenticating callers before dispatching. Run `go-arch-lint check` (with descriptive per-context components in `.go-arch-lint.yml` so `ordering` and `payments` cannot cross-import each other) and `forge check-events` before integration tests:

```go
func newCommandBus(innerMiddleware ...command.Middleware) (*command.Bus, error) {
	middlewares := []command.Middleware{
		rejectionClassifierMiddleware(),
		command.ObservabilityMiddleware(),
	}
	for _, mw := range innerMiddleware {
		if mw != nil {
			middlewares = append(middlewares, mw)
		}
	}
	middlewares = append(middlewares, command.RetryMiddleware(command.RetryConfig{
		MaxAttempts: 3,
		BaseBackoff: 5 * time.Millisecond,
		MaxBackoff:  25 * time.Millisecond,
		RetryIf:     cqrspostgres.IsConcurrencyConflict,
	}))
	return command.NewBus(command.WithMiddleware(middlewares...))
}
```

```bash
# Enforce descriptive per-context & layer boundaries via .go-arch-lint.yml
go-arch-lint check

# Verify domain event compatibility & .choreo spec parity (auto-sniffs eventmap-gen usages)
forge check-events -dir .
# Event schema check passed (.)

# Or enforce strict eventmap-gen-only discovery without folder-name heuristics
forge check-events -dir . -discovery eventmap-gen
```

### 4. Capture live traces and prove conformance (`choreo verify` & `choreo diff`)

Integration tests in `integration_test/` spin up PostgreSQL via `testcontainers-go` and wrap stores, inline projections, command buses (`trace.WithActorExtractor(apphttp.ActorFromContext)`), reactors, and Watermill routes strictly inside test helpers—emitting `CHOREO_TRACE_OUT` on exit when requested:

```bash
CHOREO_TRACE_OUT="$PWD/artifacts/choreography-trace.json" \
  go test -p 1 -race -count=1 -tags=integration ./integration_test

choreo verify -spec ./specs -trace ./artifacts/choreography-trace.json
# Choreography verification passed (2 context(s), 99 trace node(s))
```

Committed [`spec_conformance_test.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/spec_conformance_test.go) then locks spec parity directly into fast unit tests (`go test -race -count=1 ./...`):

```go
ws, parseDiags, err := spec.LoadPath("specs")
// ... assert len(parseDiags) == 0 and len(lint.Analyze(ws, lint.Config{})) == 0
live, err := choreo.ReadSnapshotFile(filepath.Join("artifacts", "choreography-trace.json"))
report, err := spec.Verify(ws, live, spec.VerifyConfig{})
if !report.OK {
	t.Fatalf("spec conformance failed with %d mismatch(es): %+v", len(report.Mismatches), report.Mismatches)
}
```

From the captured trace, `choreo render` and `choreo diff` produce offline interactive HTML maps and PR behavioral diffs without touching application code:

![Interactive Choreography Map of Ordering and Payments bounded contexts rendered from integration tests](../../../../assets/diagrams/choreo-viewer-preview.png)

*Live Event Storming choreography map rendered via `choreo render` from [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing), collapsing test runs into unique public flows with docked actor stickies.*

![Interactive PR Diff Viewer in Touched Only mode highlighting newly added Fulfillment flow and updated PlaceOrder actors](../../../../assets/diagrams/choreo-diff-preview.png)

*PR behavioral diff rendered via `choreo diff`, spotlighting newly added (`+`), modified (`~`), and removed (`-`) steps, actor changes, and cross-context contracts.*

## Schema & contract evolution (`v1` -> `v2`)

Once a domain event or public contract has been committed and persisted, mutating its fields or wire keys in place breaks event stream replay (`EVENT001`–`EVENT004`) and downstream consumers. Follow this evolution pattern instead:

### 1. Keep `events/v1` immutable and introduce `events/v2`

Organize domain events in directory-versioned packages (`events/v1`, `events/v2`, ...) reusing the canonical struct name (e.g. `OrderPlaced`, never `OrderPlacedV2`):

```text
internal/ordering/domain/events/
├── v1/
│   └── order_placed.go    # Committed & immutable (OrderPlaced)
└── v2/
    └── order_placed.go    # New schema version (OrderPlaced)
```

```go
// internal/ordering/domain/events/v1/order_placed.go (untouched)
package v1

type OrderPlaced struct {
	CustomerID string `json:"customer_id"`
	TotalCents int64  `json:"total_cents"`
}
```

```go
// internal/ordering/domain/events/v2/order_placed.go (new version)
package v2

type OrderPlaced struct {
	CustomerID string `json:"customer_id"`
	TotalCents int64  `json:"total_cents"`
	Currency   string `json:"currency"` // New required field in v2
}
```

Declare the new version chain in `.choreo` (keeping `v1 frozen` so `CHOREO006` guards it and adding `upcasts v1` so `CHOREO005` passes):

```text
event OrderPlaced v1 frozen {
  aggregate Order
  fields {
    customer_id: string
    total_cents: int64
  }
}

event OrderPlaced v2 upcasts v1 {
  aggregate Order
  fields {
    customer_id: string
    total_cents: int64
    currency: string
  }
}
```

### 2. Regenerate `eventmap-gen` and upcast in persistence

Run `go generate` on your `infra/persistence` package (see [`store/examples/eventmap-codegen`](https://github.com/eventsalsa/eventsalsa/tree/main/store/examples/eventmap-codegen) and [Store](../store/#mapping-domain-events-with-eventmap-gen)):

```go
package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence
```

`eventmap-gen` inspects the `v1/` and `v2/` directories, emits `EventVersion: 1` for `v1.OrderPlaced` and `EventVersion: 2` for `v2.OrderPlaced`, and generates `MarshalEvent` and `FromESEventAs`. In your persistence adapter (and projection readers), wrap `FromESEventAs[any]` to normalize historical `v1` events into `v2` before calling pure `domain.EvolveOrder`:

```go
func decodeAndUpcastEvent(pe store.PersistedEvent) (any, error) {
	ev, err := FromESEventAs[any](pe)
	if err != nil {
		return nil, err
	}
	if old, ok := ev.(v1.OrderPlaced); ok {
		return v2.OrderPlaced{
			CustomerID: old.CustomerID,
			TotalCents: old.TotalCents,
			Currency:   "USD", // Backfill default for pre-v2 historical facts
		}, nil
	}
	return ev, nil
}

codec, err := postgres.NewEventMapCodec(MarshalEvent, decodeAndUpcastEvent)
```

If you also bump `Snapshot.SchemaVersion` (for example `1 -> 2`) when aggregate decision state changes shape, register sequential `Upcasters` (`map[int]snapshot.Upcaster`) on `postgres.SnapshotConfig[S]` (`snapshot.RepositoryConfig[T]` under the hood) so cached `v1` snapshot rows transform in memory on `Load` instead of forcing full stream replays (see [Snapshot](../snapshot/#schema-evolution-and-rolling-deploys)).

### 3. Version public contracts & verify against `main`

Treat all `public/` contracts—`public/commands`, `public/queries`, `public/events`, topic constants (e.g. `ordering.integration.order_placed.v1` -> `.v2`), `.proto` messages, and REST/gRPC routes—as immutable once released. Introduce `v2` side-by-side with a relay/ACL translation period and guard every PR against your base branch:

```bash
# Guard committed domain events (EVENT001-EVENT004) + .choreo field parity (EVENT005)
forge check-events -dir . -against main

# Verify .proto compatibility + .choreo spec & live trace diff
buf breaking --against '.git#branch=main'
choreo lint -strict -base /path/to/main/specs ./specs
choreo diff -base /path/to/main/trace.json -head ./artifacts/choreography-trace.json -html-out diff.html
choreo check -diff diff.json -fail-on-removed-contracts
```

## Architecture verification (`go-arch-lint`)

`forge` leaves static Go import enforcement to [`go-arch-lint`](https://github.com/fe3dback/go-arch-lint) (`.go-arch-lint.yml`, `version: 3`) rather than imposing one hardcoded folder tree. Whether your repository uses top-level `internal/<module>/{domain,public,infra}`, nested `internal/component/<ctx>` + `internal/delivery/http`, or a multi-service monorepo (via `workdir`), the same dependency direction invariants apply:

- **Prefer descriptive per-context / per-package entries** (`ordering_domain`, `ordering_infra_persistence`, `payments_domain`, etc.) instead of collapsing bounded contexts under wildcard globs like `component/*/domain/**` or `**/domain/**`. Wildcard globs merge sibling contexts into a single `go-arch-lint` component and will **not** catch `ordering/domain` importing `payments/domain` or bypassing ACLs—descriptive per-context entries let `go-arch-lint` enforce strict bounded-context isolation mechanically.
- **Exclude test files on production components** (`excludeFiles: ["_test\\.go$"]`) so `eventsalsa.dev/choreo` and `choreo/trace` stay strictly inside `integration_test/` and `*_test.go`, while `spectest` stays inside `*_test.go`.

| Component Entry (`<ctx>_<role>`) | Allowed Project Imports | Allowed External SDKs |
| :--- | :--- | :--- |
| `<ctx>_domain` (`<ctx>/domain/**`) | Own `<ctx>_domain` only | Stdlib (`spectest` in `*_test.go`; explicit value libs if configured) |
| `<ctx>_public` (`<ctx>/public/**`) | Own `<ctx>_public` | Stdlib + contract serialization (`protobuf`) |
| `<ctx>_infra_persistence` | Own `<ctx>_domain` *(never sibling infra)* | `store`, `snapshot`, `encryption`, `cqrs/persistence`, `pgx` |
| `<ctx>_infra_projections` | Own `<ctx>_domain`, own `persistence` *(codecs/types)* | `store`, `consumer`, `pgx` |
| `<ctx>_infra_reactors` | Own `<ctx>_domain`, `<ctx>_public`, own `persistence`, `projections` *(read-only)* | `store`, `consumer`, `pgx` *(read-only)*, broker SDK |
| `<ctx>_infra_subscribers` | Own `<ctx>_domain`, external `*_public` *(events)*, own `projections` *(read-only)* | `cqrs`, `cqrs/command`, `encryption/hash`, `protobuf`, `pgx` *(read-only)*, broker SDK |
| `<ctx>_infra_cqrs` | Own `<ctx>_domain`, `<ctx>_public`, own `persistence` | `cqrs`, `cqrs/persistence`, `pgx` *(query/adapters)* |
| `transport` (`http/**`, `delivery/http/**`, `grpc/**`) | `*_public` `{commands,queries}` *(never `domain`/`infra`)* | `net/http`, `cqrs/{command,query}`, `protojson`/`ogen` |
| `bootstrap` (`bootstrap/**`) | Modules' `domain`, `infra/**` *(never `http`/`net/http`)* | `pgxpool`, `store/postgres`, `snapshot/postgres`, `cqrs`, `consumer`, broker SDK, `fx` |
| `integration_test` (`integration_test/**`, `*_test.go`) | `bootstrap`, `transport`, `*_public` | `choreo`, `choreo/trace`, `testcontainers` |

```yaml
# .go-arch-lint.yml (excerpt showing descriptive per-context entries)
version: 3
allow:
  depOnAnyVendor: false
excludeFiles:
  - _test\.go$
# Add vendors: and deps.*.canUse: allowlists per external SDK

components:
  ordering_domain:            { in: internal/ordering/domain/** }
  ordering_public:            { in: internal/ordering/public/** }
  ordering_infra_persistence: { in: internal/ordering/infra/persistence/** }
  payments_domain:            { in: internal/payments/domain/** }
  payments_public:            { in: internal/payments/public/** }
  payments_infra_subscribers: { in: internal/payments/infra/subscribers/** }
  transport:                  { in: http/** }
  bootstrap:                  { in: bootstrap/** }

deps:
  ordering_domain:            {}
  ordering_infra_persistence: { mayDependOn: [ordering_domain] }
  payments_infra_subscribers: { mayDependOn: [payments_domain, ordering_public] }
  transport:                  { mayDependOn: [ordering_public, payments_public] }
  bootstrap:                  { mayDependOn: [ordering_domain, ordering_infra_persistence, payments_domain, payments_infra_subscribers] }
```

```bash
go-arch-lint check
```

## Event schema verification (`forge check-events`)

[`eventsalsa.dev/forge/eventcheck`](https://pkg.go.dev/eventsalsa.dev/forge/eventcheck) brings `buf breaking`-style compatibility protection to Go domain events across arbitrary repository layouts (single-service, nested `internal/component/<ctx>`, monorepo services, or standalone `events/` directories) using `store/eventmap`'s exact directory versioning rules (`v<N>/` -> `vN`, flat `events/*.go` -> `v1`).

Discovery is controlled via `-discovery` (`auto` by default, or `eventmap-gen`):

- **`-discovery auto` (default):** Automatically sniffs `eventmap-gen` usages—both `//go:generate ... eventmap-gen -input ...` directives and `// Code generated by eventmap-gen` codec imports resolved via local or ancestor `go.mod` files—and unions them with `**/domain/events` directories (so repositories adopting `eventmap-gen` gradually never skip un-migrated `domain/events` packages). Falls back to non-`public` `**/events` directories only when neither exists.
- **`-discovery eventmap-gen`:** Restricts discovery strictly to sniffed `eventmap-gen` directives and generated codec imports without folder-name guessing (returns zero violations cleanly when no `eventmap-gen` targets exist).

```bash
# Check .choreo spec parity only (EVENT005; auto-sniffs eventmap-gen + domain/events)
forge check-events -dir .

# Compare working tree against a git branch, ref, tag, or baseline directory (EVENT001-EVENT005)
forge check-events -dir . -against main
forge check-events -dir . -against .git#branch=main
forge check-events -dir . -against .git#tag=v1.2.0
forge check-events -dir . -against HEAD~1 -format json

# Enforce strict eventmap-gen-only discovery (no folder-name heuristics)
forge check-events -dir . -against main -discovery eventmap-gen

# Point explicitly at a standalone events/ directory and specs folder
forge check-events -dir ./internal/ordering/domain/events -against /path/to/baseline/events -specs ./specs
```

`forge check-events` resolves git baselines directly via `git ls-tree` and `git cat-file --batch` without modifying or checking out files in your working tree. When `-against` is omitted, git comparison rules (`EVENT001`–`EVENT004`) are skipped while `.choreo` parity (`EVENT005`) still runs. On 0 violations with `-format json`, it prints `[]`.

| Code | Rule | What it checks |
| :--- | :--- | :--- |
| `EVENT001` | `event-deleted-or-renamed` | Blocks deleting or renaming any baseline `(module, StructName, vN)` domain event struct. |
| `EVENT002` | `field-removed-or-renamed` | Blocks removing or renaming any persisted JSON wire key on an existing `(module, StructName, vN)` struct (`json:"-"` is ignored; `json:"-,"` preserves literal `"-"`). |
| `EVENT003` | `incompatible-field-type` | Blocks wire-incompatible Go type changes (including narrowing ints, pointer removal, `[]byte` changes, or toggling `json:",string"`) on existing `(module, StructName, vN)` fields. |
| `EVENT004` | `committed-version-immutable` | Blocks mutating committed `vN` structs—new fields, altered `omitempty`/`omitzero`, Go field renames, or even widening type edits (`int32 -> int64`)—so you introduce `v(N+1)/<event>.go` instead. |
| `EVENT005` | `spec-parity` | Cross-checks `.choreo` `event <Name> v<N>` declarations against Go domain events and validates exact wire-field, type (`string`/`text`, `int`/`int32`/`int64`, `uint`/`uint32`/`uint64`, `float`/`float32`/`float64`, `bool`/`boolean`, `bytes`, `uuid`, `timestamp`/`datetime`/`time`, `any`/`json`, slices `[]T` / `list<T>` / `array<T>`), and optionality (`*T` / `omitempty` / `omitzero` matching `T?` / `optional<T>` / `@optional` / `@nullable`) parity when `fields { ... }` is declared. |

:::note
Keep `.choreo` `fields { ... }` flat and optional—it serves strictly as a Step 3 wire-parity anchor rather than a nested value-object type system or code-generation schema (encryption field annotations are omitted from `.choreo` until unified `@encrypt` lands).
:::

Invoke `eventcheck` directly from Go tests as well:

```go
package events_test

import (
	"testing"

	"eventsalsa.dev/forge/eventcheck"
)

func TestDomainEventSchemaAndSpecParity(t *testing.T) {
	t.Parallel()

	// Checking without Against verifies EVENT005 spec parity;
	// pass Against: "main" in CI/PR checks to enforce EVENT001-EVENT005.
	violations, err := eventcheck.Check(eventcheck.Options{
		Dir:       ".",
		Specs:     "specs",
		Discovery: eventcheck.DiscoveryAuto, // or eventcheck.DiscoveryEventmapGen
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(violations) > 0 {
		t.Fatalf("event schema violations: %+v", violations)
	}
}
```

## Safe customization & upgrades (`forge sync`)

`forge` is built so upgrading `eventsalsa` rules never clobbers your project-specific notes or custom agent skills:

- **Fenced rule blocks (`AGENTS.md`, `CLAUDE.md`, `.rules`):** `forge` wraps its managed section between `<!-- eventsalsa-forge:begin -->` and `<!-- eventsalsa-forge:end -->` (plus an active add-ons marker `<!-- eventsalsa-forge-addons: ... -->`). Anything you write before or after those markers stays untouched during `forge init` and `forge sync`.
- **Managed skill headers (`.agents/`, `.claude/`, `.cursor/`):** Every managed skill (`SKILL.md`), `.agents/rules/eventsalsa.md`, and `.cursor/rules/eventsalsa.mdc` carries `<!-- managed-by: eventsalsa.dev/forge -->`. Your own custom skills under `.agents/skills/` or `.claude/skills/` lack that marker and are **never** touched or removed.

```bash
# Refresh previously installed targets and preserve active packs/add-ons after upgrading forge
forge sync

# Replace active optional add-ons with a different curated pack
forge sync -packs event-sourcing

# Switch from a pack to one explicit add-on
forge sync -packs none -addons proto-buf

# Remove all optional add-ons cleanly (deletes only managed add-on SKILL.md files)
forge sync -addons none
# or equivalently:
forge sync -packs none

# Preview changes safely first
forge sync -dry-run
```

:::caution
Do not combine `-packs` with `-addons none` in the same invocation (for example `forge init -packs cqrs-postgres -addons none`)—`forge` rejects contradictory flags. Use `-packs none` alone or `-packs none -addons <id>` instead.
:::

## Curated packs & add-ons matrix

Pick the smallest pack that matches your architecture so your AI assistant keeps maximum context budget for your domain code:

- **Base only (no flags):** Relational or simple Go services without Postgres-specific adapters (`cqrs/command`, `cqrs/query`, Clean Architecture, `spectest`).
- **`-packs cqrs-postgres`:** Relational CQRS backed by `cqrs/persistence/postgres`, `testcontainers-go`, and `go-arch-lint`.
- **`-packs event-sourcing`:** Multi-module Event Sourcing with `store`, `snapshot`, async `consumer` daemons, Watermill relays, `testcontainers-go`, and `go-arch-lint`.
- **`-packs ai-factory`:** Full spec-driven DDD workflow adding `.choreo` specs/traces, Protobuf public contracts, GDPR envelope encryption, `go-arch-lint`, and GitHub Actions CI gates.
- **Mix & match:** Combine any pack with extra ecosystem flags, such as `forge init -packs event-sourcing -addons fx,pr-workflows,openapi-ogen` (Uber `fx`, `pr-workflows`, and `storming` are opt-in and intentionally omitted from the three packs).

### Curated packs (`-packs`)

| Pack ID | Included Add-Ons | Target Architecture |
| :--- | :--- | :--- |
| `cqrs-postgres` | `go-arch-lint`, `postgres`, `testcontainers` | Relational CQRS on PostgreSQL (`cqrs/persistence/postgres`, real DB tests, and `go-arch-lint`) |
| `event-sourcing` | `consumer`, `event-sourcing`, `go-arch-lint`, `postgres`, `testcontainers`, `watermill` | Schema-isolated Event Sourcing (`store`/`snapshot`), async consumers, Watermill relays, and `go-arch-lint` |
| `ai-factory` | `choreo`, `consumer`, `encryption`, `event-sourcing`, `github-ci`, `go-arch-lint`, `postgres`, `proto-buf`, `testcontainers`, `watermill` | Full spec-driven DDD AI Factory with `.choreo`, Protobuf contracts, crypto-shredding, `go-arch-lint`, and CI gates |

### All 14 opt-in add-ons (`-addons`)

| Add-On ID | Installed Skill | Focus & Key Guardrails |
| :--- | :--- | :--- |
| `postgres` | `eventsalsa-postgres` | [CQRS Persistence](../cqrs/persistence/): narrow `InTx`/`InReadTx` non-reentrancy vs wide `MustTxMiddleware`, inline `postgres.Projection` idempotency (`WHERE version < $N`), pre-`InTx` `EventCodec.Encode` pool wiring, and PgBouncer execution modes / `LISTEN` rules |
| `event-sourcing` | `eventsalsa-event-sourcing` | [Store](../store/) & [Snapshot](../snapshot/): OCC (`NoStream`, `Exact`, `Any`), numeric `global_position` partitioning (`stream_heads` unpartitioned), directory-versioned `events/vN` + `eventmap-gen` (omit `-module`), self-contained domain events, `forge check-events`, savepoint snapshot saves, and avoiding unbatched `DELETE FROM snapshots` |
| `consumer` | `eventsalsa-consumer` | [Consumer](../consumer/): `TxProjection` / `DetachedProjection` (`WithStartFromBeginning`) vs `Reactor` (`WithStartFromHead`, `WaitReady`), `failure.Retryable`/`Permanent` + DLQ (`WithFailurePolicy`, `WithPoisonHandler`), `pgxpool` sizing (`>= NumDaemons * (1 + MaxConcurrentHandlers) + Headroom`), PgBouncer leases (`LeaderStrategyLease` + `DispatcherStrategyPoll`), and `idle_in_transaction_session_timeout` |
| `watermill` | `eventsalsa-watermill` | Outbox-free `consumer.Reactor` relays under Event Sourcing vs `watermill-sql/v4` `TxFromPgx` outboxes, shared `Router` with `PoisonQueueWithFilter` skipping `command.IsRejected(err)`, topic-per-event `public/events` contracts, and `ContextWithEventCausation` / `cqrs.WithObservability` causation propagation |
| `encryption` | `eventsalsa-encryption` | [Encryption](../encryption/): schema creation prior to `encryption/postgres/migrations`, `Envelope.OpenSession` (`defer session.Close()`), `KeyScope` AAD, KMS (`kek/awskms`, `kek/gcpkms`), pre-upcast `pe.EventVersion` decryption, non-rotatable subject-scoped PII DEKs erased via `DestroyKeys` (`Invalidate()` cache) vs. rotatable operational secrets (`RotateKey` / `GetKey`) + `RewrapKeys`, keyed HMAC blind indexes (no cleartext PII projections), and keeping encryption outside `.choreo` until `#149` |
| `choreo` | `eventsalsa-choreo` | [Choreography](../choreo/): 4-step `.choreo` loop (non-generative Step 1 input spec + `EVENT005` / Step 4 `choreo verify` oracle, deliberately omitting runtime predicates, nested structs, and transport/SQL details), context-scoped multi-file layout (`actors.choreo`, `<context>/`, `<context>/scenarios/`, `journeys/`), strict `projection` vs `policy`/`on` (`CHOREO004`/`CHOREO104`), `public by <Actor>` modeling (omitting `.choreo` encryption annotations until `#149`), and test-only `choreo/trace` wiring (keep `choreo` inside `*_test.go`, passing raw `*storepostgres.Store` to `consumer.New` and `WithReactorAsRelay()` on relay reactors) |
| `fx` | `eventsalsa-fx` | Uber `fx` (`go.uber.org/fx`) DI wiring: transport-free `bootstrap/fx/` modules (compose `http/`/`grpc/` in `cmd/`), avoid rigid `fx.Private` locks on wrappable runtime bindings, extensible inner command middleware value groups (`group:"..."` via `fx.ParamTags`/`fx.ResultTags`) between `ObservabilityMiddleware` and `RetryMiddleware`, and concrete `*storepostgres.Store` (`consumer.New`) alongside `store.EventStore` (`fx.Annotate` + `fx.Decorate`) so `choreo/trace` stays test-only |
| `pr-workflows` | `eventsalsa-pr-workflows` | *(Opt-in via `-addons pr-workflows`)* Fitting `eventsalsa` choreography into existing PR workflows without creating separate choreography-only PRs: skip unrelated PRs, export `CHOREO_TRACE_OUT` on base/head runs, run `choreo diff` + `choreo check` outside committed `*_test.go`, capture & inspect `>= 1440x900` headless browser screenshots of `choreography-diff.html`, and append `### Choreography Diff` (`![Choreography Diff](<url>)` + `choreography-diff.md`) inside your normal PR description without committing `.png`/`.html`/diff `.json` dumps |
| `storming` | `eventsalsa-storming` | *(Opt-in via `-addons storming` or standalone via raw URL `https://eventsalsa.dev/forge@latest/addons/storming/SKILL.md`)* Facilitates Event Storming with domain experts across progressive levels (default Level 1: core flow + event `fields` -> Level 2: tactical bounded contexts, aggregates, `rejects`, `projection`s, `contract`s, `scenario`s -> Level 3: `frozen` / `upcasts` events, multi-file layout, sensitive-data notes in brief) and combinable `narrow-scope` / `hypothetical` / `tutor` flags (`tutor`: Events -> Actors & Commands -> Aggregates -> Policies -> Bounded Contexts, Contracts, ACLs, Read Models), enforcing concise replies without `.choreo` snippets, single-aggregate commands, direct `policy <Name> { on <Ev> { dispatches ... } }`, and a companion Domain Brief `.md` |
| `proto-buf` | `eventsalsa-proto-buf` | Pointer discipline (`*pb.Msg`) across `command.Bus`, `query.Bus`, and Watermill (`copylocks`), `timestamppb.Timestamp` nil/validity guards, bounds-checked integer conversions (`G115`), `protojson` (`UseProtoNames: true, EmitUnpopulated: true`), `buf lint` / `buf breaking`, and `gosec -exclude-generated` |
| `openapi-ogen` | `eventsalsa-openapi-ogen` | Thin contract-first OpenAPI + `ogen` handlers under `http/` delegating to `command.Bus.Dispatch` & `query.Execute[R]` (keep `domain`/`infra` out of transport and transport out of `bootstrap`), mapping `command.IsRejected(err)` to `4xx`/`422`, and enforcing real `401`/`403` auth inside `SecurityHandler` |
| `testcontainers` | `eventsalsa-testcontainers` | `//go:build integration` isolation in `integration_test/`, `gopls` `"buildFlags": ["-tags=integration"]`, shared `TestMain` PostgreSQL container lifecycle, `pgxpool` sizing headroom, and keeping replay/upcasting suites untraced when exporting `CHOREO_TRACE_OUT` |
| `go-arch-lint` | `eventsalsa-go-arch-lint` | `.go-arch-lint.yml` (`version: 3`, `workdir` for monorepos) descriptive per-context component entries (`<ctx>_domain`, `<ctx>_infra_persistence`, etc.) rather than wildcard globs (`component/*/domain/**`, `**/domain/**`) so bounded contexts cannot cross-import each other, plus `excludeFiles: ["_test\\.go$"]` keeping `choreo` strictly in tests |
| `github-ci` | `eventsalsa-github-ci` | GitHub Actions CI & Security gates (`GOTOOLCHAIN: local`, `gofmt`, `go vet`, `golangci-lint`, `-race`, `go-arch-lint check`, `forge check-events -against`, `buf breaking`, `choreo lint`/`verify`/`diff`/`check`, `gosec`, `govulncheck`) under `permissions: contents: read` with 40-char commit-SHA action pinning |
