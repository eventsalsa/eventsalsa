---
title: Kit
description: Official Eventsalsa DDD architecture rules, workflow skills, curated packs, go-arch-lint boundary enforcement, and domain event schema linter via eventsalsa.dev/kit.
---

AI coding assistants work far better when a codebase gives them concrete architectural guardrails instead of expecting every prompt to reinvent package boundaries, transaction ownership, and schema compatibility rules.

`eventsalsa.dev/kit` gives both human teams and AI agents a **three-layer architecture kit** for Go services—paired with `go-arch-lint` Clean Architecture enforcement, a `specs/` bundle linter (`eventsalsa check-specs`), and a pure-stdlib AST domain event schema checker (`eventsalsa check-events`) in local tests and CI:

- **Universal `.agents` + `AGENTS.md` Base (`eventsalsa init`):** Installs Clean Architecture and tactical CQRS rules in **`AGENTS.md`** plus the unified core skill (`eventsalsa-ddd`) in **`.agents/skills/`** for modern coding agents (`Antigravity`, `Zed`, `Cursor`, `Codex`, etc.). Pass `-targets claude` when you also need Claude Code symlinks (`CLAUDE.md` and `.claude/skills/`).
- **Opt-in `-addons`:** Enable only the component and ecosystem guides your service actually uses—across 17 focused skills (`spec-workflow`, `package-layout`, `postgres`, `encryption`, `event-sourcing`, `consumer`, `watermill`, `oracle`, `storming`, `monorepo`, `fx`, `proto-buf`, `pr-workflows`, `openapi-ogen`, `testcontainers`, `go-arch-lint`, `github-ci`)—without bloating AI context windows.
- **Single-flag `-packs`:** Bootstrap the opinionated full-stack setup in one command (`-packs recommended`, bundling Event Sourcing, PostgreSQL, Encryption, Consumer, Watermill, Protobuf, `go-arch-lint`, CI, multi-stage workflow, and independent Oracle verification), optionally layering standalone `-addons` on top.
- **Boundary, specs & event gates (`go-arch-lint check`, `eventsalsa check-specs`, & `eventsalsa check-events`):** Enforce per-context Clean Architecture import boundaries via `.go-arch-lint.yml`, validate `specs/` allowlist structure and Markdown hygiene (`SPEC001`–`SPEC005`), automatically discover `eventmap-gen`-backed or conventional domain events (`-discovery auto|eventmap-gen`), guard committed `events/v1`..`vN` structs against breaking changes (`EVENT001`–`EVENT004`), enforce parity with `.choreo` event declarations (`EVENT005`), and verify `@encrypt` event fields against `eventmap-gen -custom` codecs (`EVENT006`).

![Editor workspace split view showing .choreo syntax highlighting, inline choreo lsp CHOREO004 diagnostic, managed AGENTS.md with layout-agnostic Clean Architecture rules and eventsalsa-kit markers, and passing go-arch-lint check, eventsalsa check-events, and choreo verify output](../../../../assets/diagrams/kit-zed-workspace.png)

*Workspace split view on [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing): `.choreo` syntax highlighting matching `choreo/editors/zed` (`highlights.scm`), an inline `choreo lsp` `CHOREO004` diagnostic catching a projection attempting side-effecting `publishes`, the `AGENTS.md` baseline rules managed by `eventsalsa init -packs recommended` (preserving team notes below `<!-- eventsalsa-kit:end -->`), and passing `go-arch-lint check`, `eventsalsa check-events`, and `choreo verify` CLI runs.*

## How it works

When you pair `kit` with `eventsalsa.dev/choreo` (built into `eventsalsa-ddd` and verified by `recommended`), humans and coding agents operate inside a closed 4-step feedback loop where `.choreo` serves as both the input specification and the live verification oracle:

<div class="diagram-light diagram-transparent">

![How eventsalsa.dev/kit works schematic showing the 4-step closed loop: 1. Specify (.choreo), 2. Build, 3. Check and Integrate, and 4. Verify and Diff closing back against .choreo](../../../../assets/diagrams/kit-architecture.png)

</div>

<div class="diagram-dark diagram-transparent">

![How eventsalsa.dev/kit works schematic showing the 4-step closed loop: 1. Specify (.choreo), 2. Build, 3. Check and Integrate, and 4. Verify and Diff closing back against .choreo](../../../../assets/diagrams/kit-architecture-dark.png)

</div>

1. **Specify (`.choreo` + `eventsalsa init`):** Capture your domain's behavioral truth in `.choreo` as the **input specification**—actors, external systems, bounded contexts, commands, events, policies, read models, and scenarios—validated with `choreo fmt` and `choreo lint` (paired in `specs/` with living `domain.md` rules and optional `infra.md` runtime overrides), while `eventsalsa init` installs your shared rules and skills in `AGENTS.md` and `.agents/skills/` (plus optional `-targets claude` symlinks).
2. **Build:** Implement aggregates, commands, events, and domain invariants inside isolated bounded contexts (with `eventsalsa-ddd` providing pure `Decider[S, E]` + `spectest` determinism across Event-Sourced and State-Based stores under single-command transactional boundaries).
3. **Check & Integrate (`go-arch-lint check` & `eventsalsa check-events`):** Connect persistence, messaging relays, delivery edges, and composition roots while enforcing per-context dependency isolation via `go-arch-lint` and verifying domain event schemas, `.choreo` parity, and encryption codec parity (`EVENT001`–`EVENT006`) via `eventsalsa check-events`.
4. **Verify & Diff (`choreo verify` & `choreo diff`):** Exercise the integrated system through real public entrypoints in `integration_test/` with `choreo/trace`, export `CHOREO_TRACE_OUT`, verify live choreography traces against `.choreo` as the **output conformance oracle** (`choreo verify`), and inspect visual diffs against `main` (`choreo diff`) during PR review.

### Role of `.choreo` in the 4-step loop

`.choreo` acts strictly as an **input design specification** (Step 1), a **lightweight event-schema parity anchor** (Step 3, `EVENT005`), and an **output conformance oracle** verified against live `integration_test/` execution traces (Step 4, `choreo verify`).

- **Not a compiled or code-generating DSL:** `.choreo` never compiles into Go domain or infrastructure code, Protobuf `.proto` contracts, or SQL DDL (`choreo compile` canonicalizes runtime JSONL spans into `choreography-trace.json`, and `spec.CompileSnapshot` builds a diagram/verification graph in memory).
- **Intentionally left loose on runtime and implementation details:** `.choreo` deliberately excludes runtime boolean guards or payload predicates (`when ...`), full nested value-object struct graphs (`struct { ... }`), HTTP/gRPC route shapes, and concrete storage mechanics. Model conditional branching in `.choreo` through distinct domain events, command `rejects` reasons, and separate scenarios, while keeping runtime predicates, nested value objects, transport contracts, and storage schemas in Go (`domain/`, `events/vN`), Protobuf, and SQL.

## Installation & CLI

### Prebuilt release binaries

Download prebuilt static binaries and Debian `.deb` packages for Linux (`amd64`, `arm64`), macOS (`darwin` Apple Silicon `arm64` & Intel `amd64`), and Windows (`amd64`, `arm64`) from [GitHub Releases](https://github.com/eventsalsa/eventsalsa/releases) under `kit/v*` tags alongside `checksums.txt`:

| OS / Package | Architecture | Asset |
| :--- | :--- | :--- |
| Linux | `amd64` / `arm64` | `eventsalsa_<version>_linux_amd64.tar.gz`, `eventsalsa_<version>_linux_arm64.tar.gz` |
| Debian / Ubuntu (`.deb`) | `amd64` / `arm64` | `eventsalsa_<version>_linux_amd64.deb`, `eventsalsa_<version>_linux_arm64.deb` |
| macOS (`darwin`) | Apple Silicon (`arm64`) / Intel (`amd64`) | `eventsalsa_<version>_darwin_arm64.tar.gz`, `eventsalsa_<version>_darwin_amd64.tar.gz` |
| Windows | `amd64` / `arm64` | `eventsalsa_<version>_windows_amd64.zip`, `eventsalsa_<version>_windows_arm64.zip` |

Verify the download against `checksums.txt`, ensure the extracted binary is executable on Linux/macOS (`chmod +x`), and place it on your `PATH`:

```bash
# Example for Linux amd64 (use `shasum -a 256 -c -` on macOS and replace OS/arch as needed)
VERSION="0.0.8"
ARCHIVE="eventsalsa_${VERSION}_linux_amd64.tar.gz"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/kit/v${VERSION}/${ARCHIVE}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/kit/v${VERSION}/checksums.txt"
grep "${ARCHIVE}" checksums.txt | sha256sum -c -
tar -xzf "${ARCHIVE}" eventsalsa
chmod +x eventsalsa
sudo install -m 0755 eventsalsa /usr/local/bin/eventsalsa
eventsalsa --version
```

On Debian / Ubuntu (`.deb`, installs `/usr/bin/eventsalsa`):

```bash
VERSION="0.0.8"
DEB="eventsalsa_${VERSION}_linux_amd64.deb"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/kit/v${VERSION}/${DEB}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/kit/v${VERSION}/checksums.txt"
grep "${DEB}" checksums.txt | sha256sum -c -
sudo apt install "./${DEB}"
eventsalsa --version
```

On Windows (PowerShell):

```powershell
$Version = "0.0.8"
$Archive = "eventsalsa_${Version}_windows_amd64.zip"
Invoke-WebRequest -Uri "https://github.com/eventsalsa/eventsalsa/releases/download/kit/v${Version}/${Archive}" -OutFile $Archive
Invoke-WebRequest -Uri "https://github.com/eventsalsa/eventsalsa/releases/download/kit/v${Version}/checksums.txt" -OutFile checksums.txt
Get-FileHash $Archive -Algorithm SHA256
Select-String $Archive checksums.txt
Expand-Archive -Path $Archive -DestinationPath .\eventsalsa-bin
```

### Install from source

Requires Go `1.27.4+` (the `eventsalsa` CLI uses only the Go standard library):

```bash
# Install the eventsalsa CLI (pure Go standard library, zero external dependencies)
go install eventsalsa.dev/kit/cmd/eventsalsa@latest

# Optional: import eventsalsa.dev/kit or eventcheck in Go unit tests or tools
go get eventsalsa.dev/kit
```

Use `eventsalsa list` at any time to inspect the exact targets, core skills, curated packs, and optional add-ons compiled into your CLI binary:

```bash
eventsalsa list
```

```text
Baseline: AGENTS.md, .agents/skills/ (always installed)
Targets:  claude (optional compatibility symlinks)
Rules:   eventsalsa (Clean Architecture, CQRS & event schema invariants)
Skills (1):
  - eventsalsa-ddd           Opinionated interpretation of Tactical Design (.choreo specs, domain.md, and optional infra.md) into Go domains (Decider, policies, spectest), CQRS buses, Event-Sourced or State-Based persistence, and choreo/trace verification.
Packs (1, opt-in via -packs):
  - recommended              Opinionated spec-driven DDD stack (agent workflow, package layout, Event Sourcing, Postgres, Encryption, consumer, Watermill, Protobuf, go-arch-lint, testcontainers, oracle, CI) [consumer, encryption, event-sourcing, github-ci, go-arch-lint, oracle, package-layout, postgres, proto-buf, spec-workflow, testcontainers, watermill]
Add-ons (17, opt-in via -addons):
  - consumer                 Implement async read-model Projectors and reactive side-effect/policy Reactors reliably behind pg_snapshot_xmin with eventsalsa/consumer.
  - encryption               Implement subject-scoped erasable crypto-shredding, rotatable envelope encryption, eventmap-gen -custom field codecs, encrypted snapshots, and HMAC blind indexes cleanly.
  - event-sourcing           Model immutable event streams with eventsalsa/store, schema evolution (eventmap-gen), check-events, and snapshot adapters.
  - fx                       Compose Eventsalsa composition root modules with Uber fx while keeping delivery endpoints separate and runtime bindings overridable in integration tests.
  - github-ci                Configure least-privilege GitHub Actions workflows automating lint, tests, architecture/event gates, and security scans.
  - go-arch-lint             Configure .go-arch-lint.yml (v3) Clean Architecture and Bounded Context isolation across single-service or monorepo Go layouts.
  - monorepo                 Structure monolith-first monorepos (specs/, services/backend/, contracts/, clients/, infra/, testing/) with scoped shared kernels, independent manifest releases, and trunk-based hotfixes.
  - openapi-ogen             Build contract-first REST handlers via ogen delegating to CQRS command/query boundaries without domain/infra coupling.
  - oracle                   Run independent verification passes (symbolic gates, Spec Closure -> spectest traceability, blind acceptance tests, clean-room semantic fidelity, and whole-system infra.md drift audits) isolated from implementation builders.
  - package-layout           Organize domain, infrastructure, delivery, and flat entrypoint-aligned integration test suites into cohesive single-responsibility Go files.
  - postgres                 Configure PostgreSQL transactions, optimistic concurrency, inline projections, explicit DBTX batch EventCodec wiring, and PgBouncer compatibility across Event-Sourced and State-Based backends.
  - pr-workflows             Fit eventsalsa choreography verification, diffs, and graph screenshots cleanly into standard pull request workflows.
  - proto-buf                Wire Protobuf public contracts safely across commands, queries, HTTP/protojson, and Watermill integration events.
  - spec-workflow            Run an architect-led multi-stage workflow for greenfield builds, spec changes, and feature eliminations—negotiating and locking .choreo, domain.md, and optional infra.md specs first before cohesive implementation and clean-room Oracle verification.
  - storming                 Guide domain experts and stakeholders from ideas to validated .choreo specs and living domain.md specifications.
  - testcontainers           Run real PostgreSQL integration tests with shared container lifecycles and sufficient pool headroom.
  - watermill                Implement cross-context contracts, non-ES SQL outboxes, and broker-routed policies cleanly with Watermill.
```

## Greenfield bootstrap (`eventsalsa init`)

Start with the universal `AGENTS.md` + `.agents/skills/eventsalsa-ddd` base when scaffolding a clean CQRS service, layer selective `-addons` for simpler relational services, or enable the opinionated `-packs recommended` bundle:

```bash
# 1. Universal baseline (AGENTS.md + .agents/skills/eventsalsa-ddd — default -targets none)
eventsalsa init

# 2. Include Claude Code compatibility symlinks (CLAUDE.md + .claude/skills/*)
eventsalsa init -targets claude

# 3. Selective add-ons on base only (e.g., relational State-Based CQRS on PostgreSQL)
eventsalsa init -addons go-arch-lint,postgres,testcontainers

# 4. Recommended stack pack (Event Sourcing, Postgres, Encryption, consumer, Watermill, Protobuf, go-arch-lint, spec-workflow, oracle, CI)
eventsalsa init -packs recommended

# 5. Recommended pack + standalone add-ons + Claude symlinks
eventsalsa init -targets claude -packs recommended -addons fx,openapi-ogen

# 6. Preview every planned file write without modifying disk
eventsalsa init -dry-run -targets claude -packs recommended
```

### Exact files created

`eventsalsa init` always writes `AGENTS.md` (with `<!-- eventsalsa-kit:begin -->` / `<!-- eventsalsa-kit:end -->` fencing) and `.agents/skills/<name>/SKILL.md` for both the core skill (`eventsalsa-ddd`) and active add-ons. Passing `-targets claude` (or `-targets all`) adds relative symlinks (`CLAUDE.md -> AGENTS.md` and `.claude/skills/<name> -> ../../.agents/skills/<name>`) while preserving existing custom files. Earlier tool-specific targets (`zed`, `antigravity`, `cursor`, `agents-md`) are removed because those tools read `AGENTS.md` and `.agents/skills/` natively; `eventsalsa sync` automatically cleans up stale managed `.rules`, `.agents/rules/eventsalsa.md`, `.cursor/rules/eventsalsa.mdc`, and retired split skills (`eventsalsa-domain`, `eventsalsa-cqrs`, `eventsalsa-choreo`, `eventsalsa-factory`) on upgrade (`eventsalsa-encryption` is no longer stripped by `planLegacyRuleCleanup` and is managed as an active add-on inside `recommended`).

Running `eventsalsa init -dry-run -targets claude` (Base only) illustrates the exact managed output on a fresh repository:

```text
[dry-run] created   .agents/skills/eventsalsa-ddd/SKILL.md
[dry-run] created   AGENTS.md
[dry-run] created   .claude/skills/eventsalsa-ddd
[dry-run] created   CLAUDE.md
```

## Core embedded base (Tactical Definition vs. Implementation Interpretation)

Always installed regardless of `-packs` or `-addons`, keeping universal tactical invariants cleanly separated from Go implementation interpretations:

| Artifact | Focus |
| :--- | :--- |
| `rules/eventsalsa.md` | Dependency Rule (domain pure + tiny optional Shared Kernel, adapters depend inward, cross-context contracts via ACLs), Composition Root (`bootstrap` wires buses/daemons without owning delivery endpoints), test-only `choreo`, tactical CQRS write/read split, single-command/single-aggregate atomicity, middleware pipeline order (explicit `InReadTx` / `*pgxpool.Pool` reads rather than context-tx wrappers), Event-Sourced vs. State-Based criteria, deterministic `//go:generate` reproducibility (keeping one-off SQL migrations manual), and baseline gates (`go-arch-lint check`, `eventsalsa check-events`) |
| `eventsalsa-ddd` | **Unified Tactical Definition -> Go Runtime Interpretation:** `.choreo` tactical grammar (`context`, `aggregate`, `command`, `event`, `policy` directly on events, `projection`, `rejects`, `scenario`) + living `domain.md` (with optional `infra.md` runtime overrides) -> functional `Decider[S, E]` (`FromEventRepository` or `FromStateRepository`) + pure policy functions + deterministic `spectest` (1:1 traceability per `domain.md` rule/invariant), `command.Bus` / `query.Execute[R]`, middleware pipeline order, causation propagation, async policy execution (`consumer.Reactor` default in ES vs. `infra.md` broker or SQL outbox routes), and test-only `choreo/trace` conformance (`WithFlowKey`, `WithTraceState`, `WithPolicyName`, `WithReactorAsRelay`) |

## Spec-to-live-trace workflow (`with-event-sourcing`)

To see how all 4 steps of the spec-first loop work in real Go code, inspect [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing). It wires two bounded contexts (`ordering` and `payments`) over PostgreSQL (`store`, `snapshot`, `consumer`, `cqrs/persistence/postgres`) and Watermill using Protobuf contracts and HTTP bearer authentication.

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

:::note[Markdown companion specs in `kit` (`domain.md` & optional `infra.md`)]
While `eventsalsa.dev/choreo` validates strictly `.choreo` syntax and runtime traces, `eventsalsa.dev/kit` pairs `.choreo` inside `specs/` with two cleanly separated Markdown specs:
- **`domain.md` (required living behavioral spec):** Keep `specs/<context>/domain.md` (context terms, invariants, plain Markdown numbered business rules `1.`, `2.`, `3.` mapped 1:1 to `spectest`, and read SLAs) and optional `specs/journeys/<journey>.md` (cross-context SLA/compensation notes) in present tense with zero PR changelogs, SQL/Go snippets, or unresolved open decisions. When a context grows large, split by vertical capability (`specs/<context>/<capability>.md` alongside `<capability>.choreo` slices) and link from `specs/<context>/domain.md` rather than pairing `.md` files 1:1 with `scenarios/*.choreo`.
- **`infra.md` (strictly optional):** Add `specs/infra.md` or `specs/<context>/infra.md` only when overriding runtime defaults or pinning non-traceable parameters (Event-Sourced vs. State-Based persistence, broker-routed intra-context policies vs. direct `consumer.Reactor`, `pg_partman`/snapshot retention, `pgxpool`/PgBouncer sizing, DLQ/partitioning profiles, or KMS profiles).
:::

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

Keep persistence, inline projections (`OrderSummaryProjection`), `consumer.Reactor` relays (`EventRelay`), and Watermill subscribers isolated inside `internal/<module>/infra/`. In [`bootstrap/cqrs.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/bootstrap/cqrs.go), the composition root wires buses and middlewares outermost-first (`rejectionClassifierMiddleware` -> `ObservabilityMiddleware` -> optional test wrappers -> `RetryMiddleware` matching `cqrspostgres.IsConcurrencyConflict`) without owning external delivery endpoints or importing test tracing packages.

Thin edge handlers in [`http/orders.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/http/orders.go) depend only on `public/commands`, `public/queries`, `cqrs/command`, and `cqrs/query` (never `domain` or `infra`), authenticating callers before dispatching. Run `go-arch-lint check` (with descriptive per-context components in `.go-arch-lint.yml` so `ordering` and `payments` cannot cross-import each other) and `eventsalsa check-events` before integration tests:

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
eventsalsa check-events -dir .
# Event schema check passed (.)

# Or enforce strict eventmap-gen-only discovery without folder-name heuristics
eventsalsa check-events -dir . -discovery eventmap-gen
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

From the captured trace, `choreo render` and `choreo diff` produce offline interactive HTML maps and PR behavioral diffs without touching production service code:

<div class="diagram-light">

![Interactive Choreography Map of Ordering and Payments bounded contexts rendered from integration tests in Light Whiteboard theme](../../../../assets/diagrams/choreo-viewer-preview-light.png)

</div>

<div class="diagram-dark">

![Interactive Choreography Map of Ordering and Payments bounded contexts rendered from integration tests](../../../../assets/diagrams/choreo-viewer-preview.png)

</div>

*Live Event Storming choreography map rendered via `choreo render` from [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing), collapsing test runs into unique public flows with standalone actor stickies.*

<div class="diagram-light">

![Interactive PR Diff Viewer in Touched Only mode highlighting newly added Fulfillment flow and updated PlaceOrder actors in Light Whiteboard theme](../../../../assets/diagrams/choreo-diff-preview-light.png)

</div>

<div class="diagram-dark">

![Interactive PR Diff Viewer in Touched Only mode highlighting newly added Fulfillment flow and updated PlaceOrder actors](../../../../assets/diagrams/choreo-diff-preview.png)

</div>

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

`eventmap-gen` inspects the `v1/` and `v2/` directories, emits `EventVersion: 1` for `v1.OrderPlaced` and `EventVersion: 2` for `v2.OrderPlaced`, and generates `MarshalEvent` and `FromESEventAs` (or typed `FieldCodec` / `CustomCodecs` / `NewCodec` when `-custom` is passed for `@encrypt` fields). In your persistence adapter (and projection readers), wrap `FromESEventAs[any]` (or `(*Codec[D]).Decode`, decrypting before upcasting) to normalize historical `v1` events into `v2` before calling pure `domain.EvolveOrder`:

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
# Guard committed domain events (EVENT001-EVENT004), .choreo field parity (EVENT005), & @encrypt codec parity (EVENT006)
eventsalsa check-events -dir . -against main

# Verify .proto compatibility + .choreo spec & live trace diff
buf breaking --against '.git#branch=main'
choreo lint -strict -base /path/to/main/specs ./specs
choreo diff -base /path/to/main/trace.json -head ./artifacts/choreography-trace.json -html-out diff.html
choreo check -diff diff.json -fail-on-removed-contracts
```

## Architecture verification (`go-arch-lint`)

`kit` leaves static Go import enforcement to [`go-arch-lint`](https://github.com/fe3dback/go-arch-lint) (`.go-arch-lint.yml`, `version: 3`) rather than imposing one hardcoded folder tree. Whether your repository uses top-level `internal/<module>/{domain,public,infra}`, nested `internal/component/<ctx>` + `internal/delivery/http`, or a monorepo (`--project-path` / per-module `.go-arch-lint.yml` beside each `go.mod`, or `workdir:` when `go.mod` sits at root), the same dependency direction invariants apply:

- **Declare explicit per-context components (`ordering/domain`, `ordering/public`, `ordering/infra`, `payments/domain`, etc.):** Keep each bounded context's `<ctx>/infra` as one cohesive outer adapter layer (for persistence, projections, reactors, relays, and subscribers) while strictly preventing contexts from importing sibling `*/domain` or `*/infra` packages. Keep any optional shared kernel tiny (immutable value primitives only).
- **Exclude test files on production components** (`excludeFiles: ["_test\\.go$"]`) so `eventsalsa.dev/choreo` and `choreo/trace` stay strictly inside `integration_test/` and `*_test.go`, while `spectest` stays inside `*_test.go`.

| Component | Allowed Project Imports | Allowed External SDKs |
| :--- | :--- | :--- |
| `<ctx>/domain` (`<ctx>/domain/**`) | Own `<ctx>/domain` *(optional tiny `shared` kernel primitives only)* | Stdlib (`spectest` in `*_test.go`) |
| `<ctx>/public` (`<ctx>/public/**`) | Own `<ctx>/public` | Stdlib + serialization (`protobuf`) |
| `<ctx>/infra` (`<ctx>/infra/**`) | Own `<ctx>/domain`, own `<ctx>/public`, external `*/public` *(events/contracts)* | Persistence (`store`, `snapshot`, `pgx`, `encryption`, `cqrs`), async consumers (`consumer`), `protobuf`, broker SDKs |
| `transport` (`http/**`, `delivery/http/**`, `grpc/**`) | `*/public` *(commands, queries)* | Transport & codec frameworks (`net/http`, `grpc`, `cqrs/{command,query}`, `protojson`/`ogen`) |
| `bootstrap` (`bootstrap/**`) | Modules' `*/domain`, `*/infra`, `*/public` | Lifecycle, pools & DI (`pgxpool`, `store/postgres`, `snapshot/postgres`, `cqrs`, `consumer`, broker SDK, `fx`) |
| `entrypoints` (`cmd/**`) | `bootstrap`, `transport`, `*/public` | Lifecycle/runtime flags |

Note that `excludeFiles: ["_test\\.go$"]` omits `_test.go` files (including `integration_test/`) from production dependency checks so test packages freely import `bootstrap`, `transport`, `eventsalsa.dev/choreo`, `eventsalsa.dev/spectest`, and `testcontainers-go`. Declare `<ctx>/domain: { mayDependOn: [<ctx>/domain] }` in `deps:` whenever `<ctx>/domain` imports versioned subpackages such as `events/v1`.

```yaml
# .go-arch-lint.yml (excerpt — include self-dependency when domain imports events/v1 subpackages)
version: 3
allow:
  depOnAnyVendor: false
excludeFiles:
  - _test\.go$

components:
  ordering/domain: { in: internal/ordering/domain/** }
  ordering/public: { in: internal/ordering/public/** }
  ordering/infra:  { in: internal/ordering/infra/** }
  payments/domain: { in: internal/payments/domain/** }
  payments/public: { in: internal/payments/public/** }
  payments/infra:  { in: internal/payments/infra/** }
  transport:       { in: http/** }
  bootstrap:       { in: bootstrap/** }
  entrypoints:     { in: cmd/** }

deps:
  ordering/domain:
    mayDependOn: [ordering/domain]
  payments/domain:
    mayDependOn: [payments/domain]
  ordering/public:
    anyVendorDeps: true
  payments/public:
    anyVendorDeps: true
  ordering/infra:
    mayDependOn: [ordering/domain, ordering/public, payments/public]
    anyVendorDeps: true
  payments/infra:
    mayDependOn: [payments/domain, payments/public, ordering/public]
    anyVendorDeps: true
  transport:
    mayDependOn: [ordering/public, payments/public]
    anyVendorDeps: true
  bootstrap:
    mayDependOn:
      - ordering/domain
      - ordering/public
      - ordering/infra
      - payments/domain
      - payments/public
      - payments/infra
    anyVendorDeps: true
  entrypoints:
    mayDependOn: [bootstrap, transport, ordering/public, payments/public]
    anyVendorDeps: true
```

```bash
go-arch-lint check
```

## Event schema verification (`eventsalsa check-events`)

[`eventsalsa.dev/kit/eventcheck`](https://pkg.go.dev/eventsalsa.dev/kit/eventcheck) brings `buf breaking`-style compatibility protection to Go domain events across arbitrary repository layouts (single-service, nested `internal/component/<ctx>`, monorepo services, or standalone `events/` directories) using `store/eventmap`'s exact directory versioning rules (`v<N>/` -> `vN`, flat `events/*.go` -> `v1`).

Discovery is controlled via `-discovery` (`auto` by default, or `eventmap-gen`):

- **`-discovery auto` (default):** Automatically sniffs `eventmap-gen` usages—both `//go:generate ... eventmap-gen -input ...` directives and `// Code generated by eventmap-gen` codec imports resolved via local or ancestor `go.mod` files—and unions them with `**/domain/events` directories (so repositories adopting `eventmap-gen` gradually never skip un-migrated `domain/events` packages). Falls back to non-`public` `**/events` directories only when neither exists.
- **`-discovery eventmap-gen`:** Restricts discovery strictly to sniffed `eventmap-gen` directives and generated codec imports without folder-name guessing (returns zero violations cleanly when no `eventmap-gen` targets exist).

```bash
# Check .choreo spec & encryption codec parity only (EVENT005-EVENT006; auto-sniffs eventmap-gen + domain/events)
eventsalsa check-events -dir .

# Compare working tree against a git branch, ref, tag, or baseline directory (EVENT001-EVENT006)
eventsalsa check-events -dir . -against main
eventsalsa check-events -dir . -against .git#branch=main
eventsalsa check-events -dir . -against .git#tag=v1.2.0
eventsalsa check-events -dir . -against HEAD~1 -format json

# Enforce strict eventmap-gen-only discovery (no folder-name heuristics)
eventsalsa check-events -dir . -against main -discovery eventmap-gen

# Point explicitly at a standalone events/ directory and specs folder
eventsalsa check-events -dir ./internal/ordering/domain/events -against /path/to/baseline/events -specs ./specs
```

`eventsalsa check-events` resolves git baselines directly via `git ls-tree` and `git cat-file --batch` without modifying or checking out files in your working tree. When `-against` is omitted, git comparison rules (`EVENT001`–`EVENT004`) are skipped while `.choreo` parity (`EVENT005`) and encryption codec parity (`EVENT006`) still run. On 0 violations with `-format json`, it prints `[]`.

| Code | Rule | What it checks |
| :--- | :--- | :--- |
| `EVENT001` | `event-deleted-or-renamed` | Blocks deleting or renaming any baseline `(module, StructName, vN)` domain event struct. |
| `EVENT002` | `field-removed-or-renamed` | Blocks removing or renaming any persisted JSON wire key on an existing `(module, StructName, vN)` struct (`json:"-"` is ignored; `json:"-,"` preserves literal `"-"`). |
| `EVENT003` | `incompatible-field-type` | Blocks wire-incompatible Go type changes (including narrowing ints, pointer removal, `[]byte` changes, or toggling `json:",string"`) on existing `(module, StructName, vN)` fields. |
| `EVENT004` | `committed-version-immutable` | Blocks mutating committed `vN` structs—new fields, altered `omitempty`/`omitzero`, Go field renames, or even widening type edits (`int32 -> int64`)—so you introduce `v(N+1)/<event>.go` instead. |
| `EVENT005` | `spec-parity` | Cross-checks `.choreo` `event <Name> v<N>` declarations against Go domain events and validates exact wire-field, type (`string`/`text`, `int`/`int32`/`int64`, `uint`/`uint32`/`uint64`, `float`/`float32`/`float64`, `bool`/`boolean`, `bytes`, `uuid`, `timestamp`/`datetime`/`time`, `any`/`json`, slices `[]T` / `list<T>` / `array<T>`), and optionality (`*T` / `omitempty` / `omitzero` matching `T?` / `optional<T>` / `@optional` / `@nullable`) parity when `fields { ... }` is declared. |
| `EVENT006` | `encryption-codec-parity` | Verifies that `@encrypt(erasable \| rotatable [, by: <field>])` fields on event-sourced contexts with `eventmap-gen` configured match `-custom` directives and generated `CustomCodecs` fields (skipping state-based contexts without `eventmap-gen`). |

:::note
Keep `.choreo` `fields { ... }` flat and optional—it serves strictly as a Step 3 wire-parity anchor rather than a nested value-object type system or code-generation schema.
:::

Invoke `eventcheck` directly from Go tests as well:

```go
package events_test

import (
	"testing"

	"eventsalsa.dev/kit/eventcheck"
)

func TestDomainEventSchemaAndSpecParity(t *testing.T) {
	t.Parallel()

	// Checking without Against verifies EVENT005-EVENT006 parity;
	// pass Against: "main" in CI/PR checks to enforce EVENT001-EVENT006.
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

## Specs bundle verification (`eventsalsa check-specs`)

[`eventsalsa.dev/kit/speccheck`](https://pkg.go.dev/eventsalsa.dev/kit/speccheck) keeps `specs/` directories clean over multi-year projects using explicit path allowlists and two configurable strictness levels (`-level strict|loose`, defaulting to `strict`), while leaving `.choreo` syntax/trace tools layout-agnostic:

- **`-level strict` (default):** Enforces the canonical `specs/` allowlist (`specs/actors.choreo`, `specs/infra.md`, `specs/<ctx>/<ctx>.choreo`, `specs/<ctx>/<capability>.choreo`, `specs/<ctx>/scenarios/*.choreo`, `specs/journeys/*.choreo`, `specs/<ctx>/domain.md`, `specs/<ctx>/infra.md`, linked `specs/<ctx>/<capability>.md`, `specs/journeys/<journey>.md`), context parity with `.choreo`, top-level `actor`/`external` placement in `specs/actors.choreo`, valid local links, and zero `Open Decisions` headings.
- **`-level loose`:** Suited for active Event Storming workshops (`storming`), early prototypes, or `.choreo`-only repositories such as [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing/specs)—relaxes `.choreo` folder layout, per-context `domain.md` requirements, and `Open Decisions` sections while still enforcing the Markdown allowlist and local link validity.

```bash
# Enforce full specs/ bundle structure and hygiene (default: -level strict)
eventsalsa check-specs -dir .

# Allow flat .choreo layouts, .choreo-only prototypes, or WIP Open Decisions during discovery
eventsalsa check-specs -dir . -level loose

# Point explicitly at a specs directory with JSON output
eventsalsa check-specs -specs ./specs -format json
```

| Code | Rule | What it checks |
| :--- | :--- | :--- |
| `SPEC001` | `disallowed-spec-path` | Rejects Markdown files outside the `specs/` allowlist (both levels) and `.choreo` files outside the canonical tree (`strict`). |
| `SPEC002` | `open-decisions-present` | Rejects any committed `Open Decisions` heading in `specs/**/*.md` (outside fenced code blocks, `strict` only so discovery sessions can capture open questions cleanly before Gate 1). |
| `SPEC003` | `broken-or-orphan-markdown` | Rejects broken relative Markdown links (both levels), unlinked `<ctx>/<capability>.md` splits (`strict`), and `specs/journeys/<name>.md` without matching `.choreo` (`strict`). |
| `SPEC004` | `context-spec-mismatch` | Enforces 1:1 parity between `.choreo` `context <ctx>` declarations and `specs/<ctx>/{<ctx>.choreo,domain.md}` directories (`strict`). |
| `SPEC005` | `inline-actor-or-external` | Requires top-level `actor` and `external` declarations to live in `specs/actors.choreo` (`strict`). |

## Safe customization & upgrades (`eventsalsa sync`)

`kit` is built so upgrading `eventsalsa` rules never clobbers your project-specific notes or custom agent skills:

- **Fenced baseline rules (`AGENTS.md`) & symlinks (`CLAUDE.md`):** `eventsalsa` wraps its managed section in `AGENTS.md` between `<!-- eventsalsa-kit:begin -->` and `<!-- eventsalsa-kit:end -->` (plus an active add-ons marker `<!-- eventsalsa-kit-addons: ... -->`). Anything you write before or after those markers stays untouched during `eventsalsa init` and `eventsalsa sync` (and when `-targets claude` is enabled, `CLAUDE.md` symlinks directly to `AGENTS.md`).
- **Managed skills (`.agents/skills/`, `.claude/skills/`):** Every managed skill under `.agents/skills/` carries `<!-- managed-by: eventsalsa.dev/kit -->`. Your own custom skills under `.agents/skills/` or `.claude/skills/` lack that marker and are **never** touched or removed.

```bash
# Refresh previously installed targets and preserve active packs/add-ons after upgrading eventsalsa
eventsalsa sync

# Replace active optional add-ons with the recommended pack
eventsalsa sync -packs recommended

# Switch from a pack to explicit add-ons
eventsalsa sync -packs none -addons go-arch-lint,postgres,testcontainers

# Remove all optional add-ons cleanly (deletes only managed add-on SKILL.md files)
eventsalsa sync -addons none
# or equivalently:
eventsalsa sync -packs none

# Preview changes safely first
eventsalsa sync -dry-run
```

:::caution
Do not combine `-packs` with `-addons none` in the same invocation (for example `eventsalsa init -packs recommended -addons none`)—`eventsalsa` rejects contradictory flags. Use `-packs none` alone or `-packs none -addons <id>` instead.
:::

## Curated pack & add-ons matrix

Start with the baseline (`eventsalsa-ddd` + `AGENTS.md`), compose explicit `-addons` for simpler relational services, or enable the opinionated `-packs recommended` bundle (and layer extra standalone `-addons` such as `-addons fx,openapi-ogen` when needed):

- **Base only (no flags):** Core Tactical Design -> Go Runtime Interpretation (`eventsalsa-ddd` + `AGENTS.md`: `.choreo` specs, `Decider` + `FromEventRepository` / `FromStateRepository`, `spectest`, `cqrs/command`, `cqrs/query`, `choreo/trace`).
- **`-packs recommended`:** Opinionated spec-driven DDD stack bundling 12 workflow, layout, stack & verification add-ons (`consumer`, `encryption`, `event-sourcing`, `github-ci`, `go-arch-lint`, `oracle`, `package-layout`, `postgres`, `proto-buf`, `spec-workflow`, `testcontainers`, `watermill`).
- **Standalone (`-addons ...`):** Opt in explicitly to `fx`, `monorepo`, `openapi-ogen`, `pr-workflows`, and `storming` (intentionally excluded from `recommended` unless requested), or pick any subset of the 17 add-ons directly with `-packs none -addons ...`.

### Curated packs (`-packs`)

| Pack ID | Included Add-Ons | Target Architecture |
| :--- | :--- | :--- |
| `recommended` | `consumer`, `encryption`, `event-sourcing`, `github-ci`, `go-arch-lint`, `oracle`, `package-layout`, `postgres`, `proto-buf`, `spec-workflow`, `testcontainers`, `watermill` | Opinionated spec-driven DDD stack with `spec-workflow` agent workflow, `package-layout` SRP structure, Event Sourcing, Postgres, Encryption, consumer, Watermill, Protobuf, `go-arch-lint`, CI gates, and built-in `oracle` verification |

### All 17 opt-in add-ons (`-addons`)

| Add-On ID | Installed Skill | Focus & Key Guardrails |
| :--- | :--- | :--- |
| `spec-workflow` | `eventsalsa-spec-workflow` | Built into `recommended`: architect-led operational workflow enforcing Step-1 `.choreo`, `domain.md`, and optional `infra.md` negotiation/freeze (`choreo diff` accepting `.choreo` specs or traces, blocking Builders while open decisions remain), a cohesive Builder stage (`//go:generate` codegen sync & static checks), and isolated Clean-Room Oracle verification |
| `package-layout` | `eventsalsa-package-layout` | Single-responsibility Go file decomposition across `<ctx>/domain`, `<ctx>/infra` (`persistence`, CQRS handlers, projections/subscribers), transport adapters, and flat entrypoint-aligned integration suites (per API component and public CQRS command/query) |
| `postgres` | `eventsalsa-postgres` | [CQRS Persistence](../cqrs/persistence/): explicit `InTx`/`InReadTx` + `LoadTx`/`AppendTx` (`persistence.NewAdapter` + `pgx.BeginFunc` for State-Based), `StateRepository[S]` version OCC, inline `cqrspostgres.Projection` idempotency (`WHERE version < $N`), batch `EventCodec[E]` running `Encode` inside `InTx` with explicit `DBTX`, and PgBouncer execution modes / `LISTEN` rules |
| `encryption` | `eventsalsa-encryption` | [Encryption](../encryption/): `@encrypt(erasable\|rotatable [, by: <field>])` -> subject-scoped vs. versioned DEKs (`Store.CreateKey` / `GetActiveKey` / `RotateKey` / `GetKey` / `DestroyKeys`), `eventmap-gen -custom` (`FieldCodec[D, E, V]`, explicit `DBTX` + stack-scoped `SessionCache`), `snapshot` `[Gzip, EnvelopeEncrypt]` vs. per-field `Codec[T]`, inline `cqrspostgres.Projection` erasure (`DestroyKeys` + `snapshot.Store.Delete` + post-commit `CachingKeyring.Invalidate()`), State-Based SQL/outbox sealing, nullable `UNIQUE` `*_bidx` columns, and `InReadTx` query key memoization |
| `event-sourcing` | `eventsalsa-event-sourcing` | [Store](../store/) & [Snapshot](../snapshot/): OCC (`NoStream`, `Exact`, `Any`), numeric `global_position` partitioning (`stream_heads` unpartitioned), directory-versioned `events/vN` + committed `//go:generate` `eventmap-gen` directives (omit `-module`, single comma-separated `-custom` flag for `@encrypt` fields), self-contained domain events, `eventsalsa check-events` (`EVENT001`–`EVENT006`), `ApplyBatch` + `(ctx, tx, meta)` `PayloadTransformer`s, `snapshot.Store.Delete`, savepoint snapshot saves, and avoiding unbatched `DELETE FROM snapshots` |
| `consumer` | `eventsalsa-consumer` | [Consumer](../consumer/): `TxProjection` / `DetachedProjection` (`WithStartFromBeginning`) vs `Reactor` (direct same-BC policy executor via `WithPolicyName` or transparent relay via `WithReactorAsRelay`, `WithStartFromHead`, `WaitReady`), `eventsalsa.dev/consumer/failure` + DLQ (`WithMaxRetries`, `WithPoisonHandler`), `With*Table` options, `pgxpool` headroom, PgBouncer leases, and `idle_in_transaction_session_timeout` |
| `watermill` | `eventsalsa-watermill` | Event-Sourced `consumer.Reactor` relays vs mandatory State-Based `watermillsql.NewPublisher` (`TxFromPgx`) + `forwarder.NewPublisher`/`NewForwarder`, shared `Router` (`PoisonQueueWithFilter -> Retry -> Recoverer`), topic-per-event `public/events` Inbound ACLs -> domain policy -> `command.Bus`, broker-routed intra-BC option, and causation propagation |
| `oracle` | `eventsalsa-oracle` | Built into `recommended`: independent verification isolating spec-only checks (`go test`, `go-arch-lint check`, `eventsalsa check-specs`, `eventsalsa check-events`, `choreo lint/verify`, security scans), Spec Closure traceability (`domain.md` -> `spectest` & `.choreo` -> `WithFlowKey`), spec rot & blind acceptance probes, `package-layout` & `//go:generate` audits, explicit `pgx.Tx`/`DBTX` isolation checks, whole-system `infra.md` coherence checks, and clean-room semantic fidelity diffs |
| `fx` | `eventsalsa-fx` | Uber `fx` (`go.uber.org/fx`) composition root wiring (`bootstrap/fx/` wiring buses and daemons while `cmd/` entrypoints mount transport servers), overridable runtime bindings (`fx.Decorate`), extensible inner command middleware value groups (`group:"..."`), and concrete `*storepostgres.Store` (`consumer.New`) alongside `store.EventStore` (`fx.Annotate` + `fx.Decorate`) |
| `monorepo` | `eventsalsa-monorepo` | *(Standalone via `-addons monorepo`)* Monolith-first monorepo layout (`specs/`, `contracts/{openapi,protos}/<ctx>/vN`, `services/backend/`, `clients/`, `infra/`, open-ended `testing/`), blast-radius-scoped shared kernels, manifest `release-please` + trunk-based hotfixes, and prompting users before configuring Docker deployment pipelines |
| `pr-workflows` | `eventsalsa-pr-workflows` | Fitting `eventsalsa` choreography diffs, `choreo check`, and visual graph previews into feature/bugfix PRs without tracking generated artifacts |
| `storming` | `eventsalsa-storming` | *(Standalone via `-addons storming` or raw URL `https://eventsalsa.dev/kit@latest/addons/storming/SKILL.md`)* Interactive Event Storming across progressive levels (`narrow-scope`, `hypothetical`, `tutor` flags) producing validated `.choreo` specs (with `@encrypt(erasable\|rotatable [, by: <field>])` annotations in Levels 2–3 while keeping blind indexes in `infra.md`; non-strict `choreo lint` during discovery) and living `domain.md` files (optional `Open Decisions` allowed until Gate 1 / `-level strict`) |
| `proto-buf` | `eventsalsa-proto-buf` | Pointer discipline (`*pb.Msg`) across `command.Bus`, `query.Bus`, and Watermill (`copylocks`), `<ctx>/public/{commands,queries,events}` placement, committed `//go:generate` stub generation, `timestamppb.Timestamp` nil/validity guards, bounds-checked integer conversions (`G115`), `protojson`, `buf lint` / `buf breaking`, and `gosec -exclude-generated` |
| `openapi-ogen` | `eventsalsa-openapi-ogen` | Thin contract-first OpenAPI + `ogen` handlers (`//go:generate` in `http/` targeting a dedicated generated package) receiving wired buses from `bootstrap`, delegating to `command.Bus.Dispatch` & `query.Execute[R]`, mapping `command.IsRejected(err)` to `4xx`/`422`, and enforcing `401`/`403` auth inside `SecurityHandler` |
| `testcontainers` | `eventsalsa-testcontainers` | `//go:build integration` isolation in `integration_test/` (`gopls` `"buildFlags": ["-tags=integration"]`), shared `TestMain` PostgreSQL container lifecycle, `pgxpool` sizing headroom, and entrypoint scenario testing |
| `go-arch-lint` | `eventsalsa-go-arch-lint` | `.go-arch-lint.yml` (`version: 3`, placed beside each `go.mod` using `--project-path`, or `workdir:` for root `go.mod`) with `/` per-context component names (`ordering/domain`, `ordering/public`, `ordering/infra`), single outer `<ctx>/infra` adapter layer, minimal Shared Kernel guidance (omitted from `deps:`), clean `bootstrap`/`cmd` separation, and `excludeFiles: ["_test\\.go$"]` |
| `github-ci` | `eventsalsa-github-ci` | GitHub Actions CI & Security gates (`GOTOOLCHAIN: local`, `go-version-file`, `gofmt`, `go vet`, `golangci-lint`, `-race`, `go-arch-lint check`, `go generate ./...` clean-diff check, `eventsalsa check-specs`, `eventsalsa check-events -against`, `buf breaking`, `choreo lint`/`verify`/`diff`/`check`, `gosec`, `govulncheck`), path-filtered monorepo checks, single-workflow `release-please` + artifact publish (`<path>--release_created` / `release_created` avoiding `GITHUB_TOKEN` `on: release` traps) under `permissions: contents: read` for CI and 40-char commit-SHA action pinning |
