---
title: Kit
description: Official Eventsalsa DDD architecture rules, workflow skills, curated packs, go-arch-lint boundary enforcement, and domain event schema linter via eventsalsa.dev/kit.
---

AI coding assistants work far better when a codebase gives them concrete architectural guardrails instead of expecting every prompt to reinvent package boundaries, transaction ownership, and schema compatibility rules.

`eventsalsa.dev/kit` gives both human teams and AI agents a **two-layer architecture kit** for Go services—paired with `go-arch-lint` Clean Architecture enforcement, a `specs/` bundle linter (`eventsalsa check-specs`), and a pure-stdlib AST domain event schema checker (`eventsalsa check-events`) in local tests and CI:

- **Mandatory `.agents` + `AGENTS.md` Baseline (`eventsalsa init`):** Installs core Clean Architecture and tactical CQRS invariants in **`AGENTS.md`** plus **10 focused baseline skills** in **`.agents/skills/`** (`eventsalsa-tactical`, `eventsalsa-cqrs`, `eventsalsa-boundaries`, `eventsalsa-event-sourcing`, `eventsalsa-state-based`, `eventsalsa-choreo`, `eventsalsa-choreo-trace`, `eventsalsa-encryption`, `eventsalsa-spec-workflow`, `eventsalsa-oracle`) for modern coding agents (`Antigravity`, `Zed`, `Cursor`, `Codex`, etc.). Pass `-targets claude` when you also need Claude Code symlinks (`CLAUDE.md` and `.claude/skills/`).
- **Opt-in `-addons`:** Enable only the ecosystem integrations your service actually uses—across **8 focused add-ons** (`fx`, `github-ci`, `monorepo`, `openapi-ogen`, `pr-workflows`, `proto-buf`, `storming`, `watermill`)—without bloating AI context windows.
- **Single-flag `-packs`:** Bootstrap the opinionated CI, Protobuf, and Watermill bundle in one command (`-packs recommended`: `github-ci`, `proto-buf`, `watermill`), optionally layering standalone `-addons` on top.
- **Boundary, specs & event gates (`go-arch-lint check`, `eventsalsa check-specs`, & `eventsalsa check-events`):** Enforce per-context Clean Architecture import boundaries via `.go-arch-lint.yml`, validate `specs/` allowlist structure and Markdown hygiene (`SPEC001`–`SPEC004`), automatically discover `eventmap-gen`-backed or conventional domain events (`-discovery auto|eventmap-gen`), guard committed `events/v1`..`vN` structs against breaking changes (`EVENT001`–`EVENT004`), enforce parity with `.choreo` event declarations (`EVENT005`), and verify `@encrypt` event fields against `eventmap-gen -custom` codecs (`EVENT006`).

![Editor workspace split view showing .choreo syntax highlighting, inline choreo lsp CHOREO004 diagnostic, managed AGENTS.md with layout-agnostic Clean Architecture rules and eventsalsa-kit markers, and passing go-arch-lint check, eventsalsa check-events, and choreo verify output](../../../../assets/diagrams/kit-zed-workspace.png)

*Workspace split view on [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing): `.choreo` syntax highlighting matching `choreo/editors/zed` (`highlights.scm`), an inline `choreo lsp` `CHOREO004` diagnostic catching a projection attempting side-effecting `publishes`, the `AGENTS.md` baseline rules managed by `eventsalsa init -packs recommended` (preserving team notes below `<!-- eventsalsa-kit:end -->`), and passing `go-arch-lint check`, `eventsalsa check-events`, and `choreo verify` CLI runs.*

## How it works

When you pair `kit` with `eventsalsa.dev/choreo` (built into the baseline `eventsalsa-choreo`, `eventsalsa-choreo-trace`, `eventsalsa-spec-workflow`, and `eventsalsa-oracle` skills), humans and coding agents operate inside a closed 4-step feedback loop where `.choreo` serves as both the input specification and the live verification oracle:

<div class="diagram-light diagram-transparent">

![How eventsalsa.dev/kit works schematic showing the 4-step closed loop: 1. Specify (.choreo), 2. Build, 3. Check and Integrate, and 4. Verify and Diff closing back against .choreo](../../../../assets/diagrams/kit-architecture.png)

</div>

<div class="diagram-dark diagram-transparent">

![How eventsalsa.dev/kit works schematic showing the 4-step closed loop: 1. Specify (.choreo), 2. Build, 3. Check and Integrate, and 4. Verify and Diff closing back against .choreo](../../../../assets/diagrams/kit-architecture-dark.png)

</div>

1. **Specify (`.choreo` + `eventsalsa init`):** Capture your domain's behavioral truth in `.choreo` as the **input specification**—actors, external systems, bounded contexts, commands, events, policies, read models, and scenarios—validated with `choreo fmt` and `choreo lint` (paired in `specs/` with living `domain.md` rules and optional `infra.md` runtime overrides), while `eventsalsa init` installs your shared rules and skills in `AGENTS.md` and `.agents/skills/` (plus optional `-targets claude` symlinks).
2. **Build:** Implement aggregates, commands, events, and domain invariants inside isolated bounded contexts (with `eventsalsa-tactical` and `eventsalsa-cqrs` providing pure `Decider[S, E]` + `spectest` determinism across Event-Sourced and State-Based stores under single-command transactional boundaries).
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
Skills (10):
  - eventsalsa-boundaries    .go-arch-lint.yml (v3) dependency boundaries across any layout and generic file cohesion rules preventing taxonomy-based stacking inside Go packages.
  - eventsalsa-choreo        .choreo specification grammar, context-scoped specs/ bundle layout (<ctx>/<ctx>.choreo, domain.md, optional infra.md, scenarios, journeys), choreo CLI (fmt/lint/verify/diff/check), and eventsalsa check-specs/check-events gates.
  - eventsalsa-choreo-trace  Test-only eventsalsa.dev/choreo/trace instrumentation for Event-Sourced and State-Based flows, projections (WrapInlineProjection and RecordProjectionUpdate), reactors, relays, ACLs, external calls, and CHOREO_TRACE_OUT export.
  - eventsalsa-cqrs          Write/read bus separation (command.Bus vs. query.Bus), concrete type matching, middleware ordering, rejection classification, causation propagation, versioned public contracts, and ACLs.
  - eventsalsa-encryption    Implement subject-scoped erasable crypto-shredding, rotatable envelope encryption, eventmap-gen -custom field codecs, encrypted snapshots, and HMAC blind indexes cleanly.
  - eventsalsa-event-sourcing Event-Sourced persistence with eventsalsa/store, migrate-gen, eventmap-gen, snapshot, cqrspostgres (InTx/InReadTx, inline projections, batch EventCodec), async consumer (Projector/Reactor, DLQs), PgBouncer/pools, and testcontainers-go.
  - eventsalsa-oracle        Run independent verification passes (symbolic gates, Spec Closure -> spectest traceability, blind acceptance tests, clean-room semantic fidelity, and whole-system infra.md drift audits) isolated from implementation builders.
  - eventsalsa-spec-workflow Run an architect-led multi-stage workflow for greenfield builds, spec changes, and feature eliminations—negotiating and locking .choreo, domain.md, and optional infra.md specs first before cohesive implementation and clean-room Oracle verification.
  - eventsalsa-state-based   State-Based PostgreSQL CQRS with persistence.StateRepository[S], persistence.NewAdapter + pgx.BeginFunc, WHERE version = $N OCC, explicit read-only tx, PgBouncer/pool sizing, and testcontainers-go.
  - eventsalsa-tactical      Tactical DDD concepts (Bounded Context, Aggregate, Command, Event, Policy, Read Model, Contract, ACL, External), functional Decider[S, E], exported sentinels, spectest, and Event-Sourced vs. State-Based selection.
Packs (1, opt-in via -packs):
  - recommended              Opinionated CI, Protobuf contracts, and Watermill messaging add-ons [github-ci, proto-buf, watermill]
Add-ons (8, opt-in via -addons):
  - fx                       Compose Eventsalsa composition root modules with Uber fx while keeping delivery endpoints separate and runtime bindings overridable in integration tests.
  - github-ci                Configure least-privilege GitHub Actions workflows automating lint, tests, architecture/event gates, and security scans.
  - monorepo                 Structure monolith-first monorepos (specs/, services/backend/, contracts/, clients/, infra/, testing/) with scoped shared kernels, independent manifest releases, and trunk-based hotfixes.
  - openapi-ogen             Build contract-first REST handlers via ogen delegating to CQRS command/query boundaries without domain/infra coupling.
  - pr-workflows             Fit eventsalsa choreography verification, diffs, and graph screenshots cleanly into standard pull request workflows.
  - proto-buf                Wire Protobuf public contracts safely across commands, queries, HTTP/protojson, and Watermill integration events.
  - storming                 Guide domain experts and stakeholders from ideas to validated .choreo specs and living domain.md specifications.
  - watermill                Implement cross-context contracts, non-ES SQL outboxes, and broker-routed policies cleanly with Watermill.
```

## Greenfield bootstrap (`eventsalsa init`)

Start with the mandatory `AGENTS.md` + 10 baseline skills (covering tactical DDD, CQRS, boundaries, Event-Sourced & State-Based persistence, choreography specs/tracing, encryption, spec workflow, and Oracle verification), then layer `-packs recommended` or selective `-addons`:

```bash
# 1. Universal baseline (AGENTS.md + 10 baseline skills — default -targets none)
eventsalsa init

# 2. Include Claude Code compatibility symlinks (CLAUDE.md + .claude/skills/*)
eventsalsa init -targets claude

# 3. Selective add-on on baseline (e.g., Event Storming discovery or monorepo layout)
eventsalsa init -addons monorepo

# 4. Recommended add-on pack (github-ci, proto-buf, watermill)
eventsalsa init -packs recommended

# 5. Recommended pack + standalone add-ons + Claude symlinks
eventsalsa init -targets claude -packs recommended -addons fx,openapi-ogen

# 6. Preview every planned file write without modifying disk
eventsalsa init -dry-run -targets claude -packs recommended
```

### Exact files created

`eventsalsa init` always writes `AGENTS.md` (with `<!-- eventsalsa-kit:begin -->` / `<!-- eventsalsa-kit:end -->` fencing) and `.agents/skills/<name>/SKILL.md` for all 10 baseline skills plus active add-ons. Passing `-targets claude` (or `-targets all`) adds relative symlinks (`CLAUDE.md -> AGENTS.md` and `.claude/skills/<name> -> ../../.agents/skills/<name>`) while preserving existing custom files. Earlier tool-specific targets (`zed`, `antigravity`, `cursor`, `agents-md`) are removed because those tools read `AGENTS.md` and `.agents/skills/` natively; `eventsalsa sync` automatically cleans up stale managed `.rules`, `.agents/rules/eventsalsa.md`, `.cursor/rules/eventsalsa.mdc`, and retired skills (`eventsalsa-consumer`, `eventsalsa-ddd`, `eventsalsa-domain`, `eventsalsa-factory`, `eventsalsa-go-arch-lint`, `eventsalsa-package-layout`, `eventsalsa-postgres`, `eventsalsa-testcontainers`) on upgrade while preserving and updating relocated baseline skills (`eventsalsa-choreo`, `eventsalsa-cqrs`, `eventsalsa-encryption`, `eventsalsa-event-sourcing`, `eventsalsa-oracle`, `eventsalsa-spec-workflow`).

Running `eventsalsa init -dry-run -targets claude` (baseline only) illustrates the exact managed output on a fresh repository:

```text
[dry-run] created   .agents/skills/eventsalsa-boundaries/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-choreo-trace/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-choreo/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-cqrs/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-encryption/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-event-sourcing/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-oracle/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-spec-workflow/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-state-based/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-tactical/SKILL.md
[dry-run] created   AGENTS.md
[dry-run] created   .claude/skills/eventsalsa-boundaries
[dry-run] created   .claude/skills/eventsalsa-choreo
[dry-run] created   .claude/skills/eventsalsa-choreo-trace
[dry-run] created   .claude/skills/eventsalsa-cqrs
[dry-run] created   .claude/skills/eventsalsa-encryption
[dry-run] created   .claude/skills/eventsalsa-event-sourcing
[dry-run] created   .claude/skills/eventsalsa-oracle
[dry-run] created   .claude/skills/eventsalsa-spec-workflow
[dry-run] created   .claude/skills/eventsalsa-state-based
[dry-run] created   .claude/skills/eventsalsa-tactical
[dry-run] created   CLAUDE.md
```

## Core embedded baseline (1 rule + 10 skills)

Always installed regardless of `-packs` or `-addons`, keeping universal tactical invariants cleanly separated from Go implementation interpretations:

| Artifact | Focus |
| :--- | :--- |
| `rules/eventsalsa.md` | Layout-neutral core invariants: Dependency Rule (domain pure + tiny optional Shared Kernel, adapters depend inward, cross-context contracts via ACLs), Composition Root (`bootstrap`), test-only `choreo`, tactical CQRS write/read split, single-command/single-aggregate atomicity, middleware pipeline order, explicit read transactions, Event-Sourced vs. State-Based selection criteria, deterministic `//go:generate` reproducibility (keeping one-off SQL migrations manual), and baseline gates (`go-arch-lint check`, `eventsalsa check-specs`, `eventsalsa check-events`) |
| `eventsalsa-tactical` | Tactical DDD building blocks, functional `Decider[S, E]`, exported domain sentinels, pure policies, `spectest` 1:1 traceability to `domain.md`, and Event-Sourced vs. State-Based selection |
| `eventsalsa-cqrs` | `command.Bus` vs. `query.Bus`, concrete type matching, middleware ordering, `command.Reject`/`IsRejected`, `cqrs.WithObservability` causation restoration, versioned `*/public` contracts, and Outbound/Inbound ACLs |
| `eventsalsa-boundaries` | Layout-neutral `.go-arch-lint.yml` (`version: 3`, no hardcoded root `http/**`), canonical `<ctx>/infra/` subpackages (`persistence/`, `cqrs/`, `projections/`, `reactors/`, `subscribers/`, `messaging/`, `gateways/` with one-way internal hygiene and optional `crypto/` when shared), and the generic anti-stacking cohesion rule (grouping by behavioral unit rather than technical taxonomy: `Package != Single File`) |
| `eventsalsa-event-sourcing` | [Store](../store/), [Snapshot](../snapshot/), [CQRS Persistence](../cqrs/persistence/), [Consumer](../consumer/), and `testcontainers-go`: `global_position` partitioning, manual `go run eventsalsa.dev/store/cmd/migrate-gen@latest`, `eventmap-gen` (`//go:generate`), `ApplyBatch` + `(ctx, tx, meta)` transformers, explicit `InTx`/`InReadTx`/`DBTX`, inline `cqrspostgres.Projection`, async `TxProjection`/`Reactor`, DLQs, PgBouncer/pools, and flat `integration_test/` suites |
| `eventsalsa-state-based` | Pure State-Based PostgreSQL CQRS without `store`/`cqrspostgres`: `persistence.StateRepository[S]`, `persistence.NewAdapter` + `pgx.BeginFunc`, `WHERE version = $N` OCC, explicit read-only tx, outbox schema evolution, PgBouncer/pools, and `testcontainers-go` |
| `eventsalsa-choreo` | `.choreo` grammar (`context`, `aggregate`, `command`, `event`, `policy`, `projection`, `actor`, `external` with forward `dispatches`, `rejects`, `scenario`), context-scoped `specs/` bundle (`<ctx>/<ctx>.choreo`, `domain.md`, optional `infra.md`, `scenarios/`, `journeys/`), and `choreo fmt/lint/verify/diff/check` + `eventsalsa check-specs`/`check-events` (`EVENT001`–`EVENT006`, `SPEC001`–`SPEC004`) |
| `eventsalsa-choreo-trace` | Test-only standalone `eventsalsa.dev/choreo/trace` module wiring: causal-topology entry commands, `WithFlowKey`, `WithTraceState`, `WrapEventStore`, `RecordEventEmission`, `WrapInlineProjection` (`readModel` = `<bc>.<projection_name>`), `RecordProjectionUpdate` (`ProjectionStep.Name`), `WrapTxProjection`/`WrapDetachedProjection`, `WrapReactor` (`WithPolicyName`, `WithReactorAsRelay`), `WrapHTTPClient`/`ExternalWebhookMiddleware`, and `CHOREO_TRACE_OUT` export |
| `eventsalsa-encryption` | [Encryption](../encryption/): `@encrypt(erasable\|rotatable [, by: <field>])`, `eventmap-gen -custom` (`FieldCodec[D, E, V]`, explicit `DBTX` + stack-scoped `SessionCache`), `snapshot` `[Gzip, EnvelopeEncrypt]` vs. per-field `Codec[T]`, erasure (`DestroyKeys` with native tombstones + `ErrKeyDestroyed` vs. reusable `DeleteKeys`, `snapshot.Store.Delete`, and post-commit `CachingKeyring.Invalidate()`), State-Based sealing, nullable `UNIQUE` `*_bidx` columns, and `InReadTx` query key memoization |
| `eventsalsa-spec-workflow` | Architect-led multi-stage workflow enforcing Gate-1 spec freeze (`.choreo`, `domain.md`, optional `infra.md`, zero Open Decisions), cohesive Builder stage (`//go:generate` sync & static gates), and isolated Clean-Room Oracle verification |
| `eventsalsa-oracle` | Independent clean-room verification: symbolic gates, Spec Closure traceability (`domain.md` -> `spectest`, `.choreo` -> `WithFlowKey`), blind acceptance probes, command/query & `DBTX` isolation, `eventsalsa-boundaries` anti-stacking & codegen audits, whole-system `infra.md` coherence, and semantic fidelity diffs |

## Spec-to-live-trace workflow (`with-event-sourcing`)

To see how all 4 steps of the spec-first loop work in real Go code, inspect [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing). It wires two bounded contexts (`ordering` and `payments`) over PostgreSQL (`store`, `snapshot`, `consumer`, `cqrs/persistence/postgres`) and Watermill using Protobuf contracts and HTTP bearer authentication.

### 1. Design and lint `.choreo` specs (`specs/`)

Each bounded context declares its model (including context-scoped `actor` and `external` triggers using forward `dispatches`) in `specs/<context>/<context>.choreo`, and scenarios live under `specs/<context>/scenarios/`:

```choreo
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

  command PlaceOrder {
    aggregate Order
    rejects "empty order", "already placed"
    emits OrderPlaced
  }

  actor Customer { dispatches PlaceOrder }
  actor SupportAgent { dispatches PlaceOrder }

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

```choreo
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

*Live Event Storming choreography map rendered via `choreo render` from [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing), collapsing test runs into unique entry flows with standalone actor stickies.*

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

```choreo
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
| `EVENT005` | `spec-parity` | Cross-checks `.choreo` `event <Name> v<N>` declarations against Go domain events and validates exact wire-field, type (`string`/`text`, `int`/`int32`/`int64` — `.choreo` `int64` requires an exact `int64` Go field, `uint`/`uint32`/`uint64`, `float`/`float32`/`float64`, `bool`/`boolean`, `bytes`, `uuid`, `timestamp`/`datetime`/`time`, `any`/`json`, slices `[]T` / `list<T>` / `array<T>`), and optionality (`*T` / `omitempty` / `omitzero` matching `T?` / `optional<T>` / `@optional` / `@nullable`) parity when `fields { ... }` is declared. |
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

- **`-level strict` (default):** Enforces the canonical `specs/` allowlist (`specs/infra.md`, `specs/<ctx>/<ctx>.choreo`, `specs/<ctx>/<capability>.choreo`, `specs/<ctx>/scenarios/*.choreo`, `specs/journeys/*.choreo`, `specs/<ctx>/domain.md`, `specs/<ctx>/infra.md`, linked `specs/<ctx>/<capability>.md`, `specs/journeys/<journey>.md`), context parity with `.choreo` (with `actor`/`external` declared inside `context { ... }`), valid local links, and zero `Open Decisions` headings.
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
| `SPEC003` | `broken-or-orphan-markdown` | Rejects broken relative Markdown links (both levels), unlinked `<ctx>/<capability>.md` splits (`strict`), and `specs/journeys/<name>.md` without a matching-basename `specs/journeys/<name>.choreo` (`strict`). |
| `SPEC004` | `context-spec-mismatch` | Enforces 1:1 parity between `.choreo` `context <ctx>` declarations and `specs/<ctx>/{<ctx>.choreo,domain.md}` directories (`strict`). |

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
eventsalsa sync -packs none -addons proto-buf,watermill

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

Start with the baseline (`AGENTS.md` + 10 baseline skills), add individual `-addons`, or enable `-packs recommended` (and layer extra standalone `-addons` such as `-addons fx,openapi-ogen` when needed):

- **Baseline only (no flags):** Core invariants (`rules/eventsalsa.md`) plus all 10 baseline skills (`eventsalsa-tactical`, `eventsalsa-cqrs`, `eventsalsa-boundaries`, `eventsalsa-event-sourcing`, `eventsalsa-state-based`, `eventsalsa-choreo`, `eventsalsa-choreo-trace`, `eventsalsa-encryption`, `eventsalsa-spec-workflow`, `eventsalsa-oracle`).
- **`-packs recommended`:** Opinionated 3-addon bundle covering CI, Protobuf contracts, and Watermill messaging (`github-ci`, `proto-buf`, `watermill`).
- **Standalone (`-addons ...`):** Opt in explicitly to `fx`, `monorepo`, `openapi-ogen`, `pr-workflows`, and `storming`, or pick any subset of the 8 add-ons directly with `-packs none -addons ...`.

### Curated packs (`-packs`)

| Pack ID | Included Add-Ons | Target Architecture |
| :--- | :--- | :--- |
| `recommended` | `github-ci`, `proto-buf`, `watermill` | Opinionated CI, Protobuf contracts, and Watermill messaging add-ons layered over the baseline |

### All 8 opt-in add-ons (`-addons`)

| Add-On ID | Installed Skill | Focus & Key Guardrails |
| :--- | :--- | :--- |
| `fx` | `eventsalsa-fx` | Uber `fx` (`go.uber.org/fx`) composition root wiring (`bootstrap/fx/` wiring buses and daemons while `cmd/` entrypoints mount transport servers), overridable runtime bindings (`fx.Decorate`), extensible inner command middleware value groups (`group:"..."`), and concrete `*storepostgres.Store` (`consumer.New`) alongside `store.EventStore` (`fx.Annotate` + `fx.Decorate`) |
| `github-ci` | `eventsalsa-github-ci` | GitHub Actions CI & Security gates (`GOTOOLCHAIN: local`, `go-version-file`, `gofmt`, `go vet`, `golangci-lint`, `-race`, `go-arch-lint check`, `go generate ./...` clean-diff check, `eventsalsa check-specs`, `eventsalsa check-events -against`, `buf breaking`, `choreo lint`/`verify`/`diff`/`check`, `gosec`, `govulncheck`), path-filtered monorepo checks, single-workflow `release-please` + artifact publish (`<path>--release_created` / `release_created` avoiding `GITHUB_TOKEN` `on: release` traps) under `permissions: contents: read` for CI and 40-char commit-SHA action pinning |
| `monorepo` | `eventsalsa-monorepo` | *(Standalone via `-addons monorepo`)* Monolith-first monorepo layout (`specs/`, `contracts/{openapi,protos}/<ctx>/vN`, `services/backend/`, `clients/`, `infra/`, open-ended `testing/`), blast-radius-scoped shared kernels, manifest `release-please` + trunk-based hotfixes, and prompting users before configuring Docker deployment pipelines |
| `openapi-ogen` | `eventsalsa-openapi-ogen` | Thin contract-first OpenAPI + `ogen` handlers (`//go:generate` targeting a dedicated generated package) receiving wired buses from `bootstrap`, delegating to `command.Bus.Dispatch` & `query.Execute[R]`, mapping `command.IsRejected(err)` to `4xx`/`422`, and enforcing `401`/`403` auth inside `SecurityHandler` |
| `pr-workflows` | `eventsalsa-pr-workflows` | Fitting `eventsalsa` choreography diffs, `choreo check`, and visual graph previews into feature/bugfix PRs without tracking generated artifacts |
| `proto-buf` | `eventsalsa-proto-buf` | Pointer discipline (`*pb.Msg`) across `command.Bus`, `query.Bus`, and Watermill (`copylocks`), `<ctx>/public/{commands,queries,events}` placement, committed `//go:generate` stub generation (`-I .../contracts/protos` with relative `<ctx>/v1/commands.proto` to avoid `protoregistry` collisions), `timestamppb.Timestamp` nil/validity guards, bounds-checked integer conversions (`G115`), `protojson`, `buf lint` (`PACKAGE_SAME_GO_PACKAGE`) / `buf breaking`, and `gosec -exclude-generated` |
| `storming` | `eventsalsa-storming` | *(Standalone via `-addons storming` or raw URL `https://eventsalsa.dev/kit@latest/addons/storming/SKILL.md`)* Interactive Event Storming across progressive levels (`narrow-scope`, `tutor` flags) writing session-scoped `.choreo` specs (with `@encrypt(erasable\|rotatable [, by: <field>])` annotations in Levels 2–3 while keeping blind indexes in `infra.md`; preferring `eventsalsa-choreo` MCP tools with non-strict linting and visual renders, or CLI fallback with `-level loose`) and `domain.md` files under `event_storming/YYYY-MM-DD-<topic-slug>/` |
| `watermill` | `eventsalsa-watermill` | Event-Sourced `consumer.Reactor` relays vs mandatory State-Based `watermillsql.NewPublisher` (`TxFromPgx`) + `forwarder.NewPublisher`/`NewForwarder` (`DefaultPostgreSQLSchema` per-topic tables vs `GenerateMessagesTableName` single-table `watermill_outbox`, adapting `[]byte` payload/metadata to text with `pgx.QueryExecModeExec`), shared `Router` (`PoisonQueueWithFilter -> Retry -> Recoverer`; `watermill v1.5.3` `AddNoPublisherHandler` expects `func(*message.Message) error`), topic-per-event `public/events` Inbound ACLs -> domain policy -> `command.Bus`, broker-routed intra-BC option, and causation propagation |
