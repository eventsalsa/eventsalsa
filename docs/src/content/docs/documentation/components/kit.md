---
title: AI Kit
description: Clean Architecture rules, coding-agent skills, specs/ and event schema linters, and workflow guidance for Go services via eventsalsa.dev/kit.
---

AI coding agents write Go code quickly. What keeps a codebase healthy over months is clear boundaries, readable specs, and deterministic checks instead of repeating the same architectural prompt every session.

**AI Kit** (`eventsalsa.dev/kit`, CLI binary `eventsalsa`) installs those guardrails directly into your repository so humans and agents share the same rules, skills, and automated checks.

:::tip[New to eventsalsa?]
Start with the visual walkthrough in [Take a tour](../../../tour/) or follow the end-to-end setup in [Getting started](../../getting-started/), then use this page as a reference for AI Kit installation, upgrades, skills, add-ons, and CLI checks.
:::

*(Note: throughout this guide, **domain** means the problem space your software models, which is often broader than or distinct from a commercial business.)*

## What AI Kit gives you

Running `eventsalsa init` adds a small, version-controlled baseline alongside two pure-Go CLI gates:

- **Shared rules (`AGENTS.md`):** Tactical Definition vs. Implementation Interpretation and universal architectural invariants (fail-loud determinism, single-aggregate commands, explicit transactions, trust boundaries, and migration-owned schemas), fenced between `<!-- eventsalsa-kit:begin -->` and `<!-- eventsalsa-kit:end -->` so team notes stay untouched.
- **15 core skills (`.agents/skills/`):** Architectural guardrails in `SKILL.md` paired with offline idiomatic examples in `references/*.md`, spanning Tactical Definition (`eventsalsa-tactical`), 10 Implementation Interpretations (`eventsalsa-boundaries`, `eventsalsa-runtime-config`, `eventsalsa-cqrs`, `eventsalsa-event-sourcing`, `eventsalsa-state-based`, `eventsalsa-query-builder`, `eventsalsa-messaging`, `eventsalsa-encryption`, `eventsalsa-testing`, `eventsalsa-choreo-trace`), and 4 Delivery/Maintenance Lifecycle skills (`eventsalsa-configure`, `eventsalsa-sdd`, `eventsalsa-oracle`, `eventsalsa-refactoring`).
- **Optional packs and add-ons (`-packs`, `-addons`):** Enable integrations such as `dlq`, `storming`, `ux`, `pr-workflows`, `guided-review`, `github-ci`, `proto-buf`, `fx`, `openapi-ogen`, `monorepo`, `schema-isolation`, or `testing-e2e` only when your repository needs them so context windows stay lean.
- **Deterministic CLI gates:** Validate `specs/` bundles (`eventsalsa check-specs`) and guard persisted Go domain events against breaking edits or `.choreo` drift (`eventsalsa check-events`), paired with `go-arch-lint check` for import boundaries.

All modern tools that read `AGENTS.md` and `.agents/skills/` natively (`Antigravity`, `Zed`, `Cursor`, `Codex`) pick up the baseline automatically. Pass `-targets claude` to add Claude Code compatibility symlinks (`CLAUDE.md` and `.claude/skills/`).

## Design model: Tactical Definition vs. Implementation Interpretation

AI Kit separates **what** the system does from **how** Go implements it:

- **Tactical Definition (`specs/` and `eventsalsa-tactical`):** Describes bounded contexts, aggregates, commands, events, policies, projections, contracts, actors, external systems, scenarios, and `@encrypt` sensitivity annotations independently from storage, transport, or broker choices.
- **Implementation Interpretation (baseline skills, add-ons, and optional `specs/**/infra.md`):** Maps each tactical element onto Go packages, persistence adapters, messaging pipelines, encryption lifecycles, and delivery edges.
- **Concise `SKILL.md` vs. offline `references/*.md`:** Each `SKILL.md` stays conceptual and architectural so agents apply stable design laws across repositories and libraries, while companion `references/*.md` files hold idiomatic, offline concrete examples that load only when needed.

### What `.choreo` intentionally leaves out

`.choreo` is a **behavioral contract and verification oracle**, not a code generator:

- It never compiles into Go domain code, Protobuf contracts, or SQL DDL.
- It supports declarative `when "<label>"` guard labels on policies and `publishes` rules (activated in scenarios via `<ctx>.<Policy> when "<label>"` or `<ctx>.<Event> when "<label>"`), while excluding executable runtime boolean expressions, nested value-object structs, HTTP/gRPC route shapes, and concrete storage mechanics. Model conditional business outcomes as distinct domain events (such as `PaymentCaptured` vs. `PaymentDeclined`), command `rejects` reasons, and scenarios. Keep predicates, nested types, transport contracts, and SQL in Go, Protobuf, and SQL.

## High-level lifecycle overview

Paired with [Choreography](../choreo/), AI Kit anchors work in a 4-stage loop where one `.choreo` spec acts as both the input design contract and the output verification oracle (follow [Getting started](../../getting-started/) for the step-by-step walkthrough):

<div class="diagram-light diagram-transparent">

![How AI Kit works schematic showing the 4-step closed loop: 1. Specify (.choreo), 2. Build, 3. Check and Integrate, and 4. Verify and Diff closing back against .choreo](../../../../assets/diagrams/kit-architecture.png)

</div>

<div class="diagram-dark diagram-transparent">

![How AI Kit works schematic showing the 4-step closed loop: 1. Specify (.choreo), 2. Build, 3. Check and Integrate, and 4. Verify and Diff closing back against .choreo](../../../../assets/diagrams/kit-architecture-dark.png)

</div>

1. **Configure (`eventsalsa-configure`):** Set up repository layout, tooling pins, `.go-arch-lint.yml`, local infrastructure, and the unmanaged `AGENTS.md` Project Profile on Day-0 (and rerun on Day-2 add-on changes).
2. **Discover and promote (`eventsalsa-storming` → `specs/`):** Draft workshops inside `event_storming/YYYY-MM-DD-<topic-slug>/`, then promote the agreed slice into canonical `specs/<context>/` (plus optional `infra.md` overrides) with zero open decisions.
3. **Build and verify (`eventsalsa-sdd`):** Advance through Gate 1 (Spec Freeze by a thin Spec Architect) and Gate 2 (fresh delegated Builder across three checkpoints: domain/`spectest`, persistence/migrations/codegen, and wiring/live `choreo verify` + `choreo diff`).
4. **Clean-room Oracle (`eventsalsa-oracle`):** Run mandatory Gate 3 with two fresh read-only Oracle sessions per round (Session A blind acceptance probes; Session B symbolic gates, Spec Closure, semantic fidelity, and whole-system `infra.md` audit).

## Install and quick start

Install the `eventsalsa` CLI from source (Go `1.27.4+`, pure standard library) or grab a [prebuilt release binary](#prebuilt-release-binaries) below:

```bash
go install eventsalsa.dev/kit/cmd/eventsalsa@latest
```

Initialize your repository with the full stack and Claude Code symlinks (omit `-targets claude` for tools that read `AGENTS.md` and `.agents/skills/` natively):

```bash
eventsalsa init -addons all -targets claude
```

Leaner alternatives when you want a smaller context footprint:

```bash
# 1. Universal baseline only: AGENTS.md + 15 core skills (+ references/) in .agents/skills/
eventsalsa init

# 2. Recommended production pack (dlq, fx, github-ci, pr-workflows, proto-buf, schema-isolation, testing-e2e)
eventsalsa init -packs recommended

# 3. Pick individual add-ons (for example Event Storming + OpenAPI)
eventsalsa init -addons storming,openapi-ogen

# 4. Combine pack, extra add-ons, and Claude Code symlinks
eventsalsa init -targets claude -packs recommended -addons monorepo,openapi-ogen

# 5. Preview every planned file write without touching disk
eventsalsa init -dry-run -targets claude -packs recommended
```

### Files written by `eventsalsa init`

Running `eventsalsa init -dry-run -targets claude` on a fresh repository creates this exact baseline:

```text
[dry-run] created   .agents/skills/eventsalsa-boundaries/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-boundaries/references/go-arch-lint.md
[dry-run] created   .agents/skills/eventsalsa-choreo-trace/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-choreo-trace/references/choreo-trace.md
[dry-run] created   .agents/skills/eventsalsa-configure/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-cqrs/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-cqrs/references/cqrs.md
[dry-run] created   .agents/skills/eventsalsa-encryption/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-encryption/references/encryption.md
[dry-run] created   .agents/skills/eventsalsa-event-sourcing/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-event-sourcing/references/event-sourcing.md
[dry-run] created   .agents/skills/eventsalsa-messaging/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-messaging/references/watermill.md
[dry-run] created   .agents/skills/eventsalsa-oracle/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-query-builder/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-query-builder/references/squirrel.md
[dry-run] created   .agents/skills/eventsalsa-refactoring/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-runtime-config/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-runtime-config/references/caarlos0-env.md
[dry-run] created   .agents/skills/eventsalsa-runtime-config/references/env-config.md
[dry-run] created   .agents/skills/eventsalsa-sdd/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-state-based/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-state-based/references/state-based.md
[dry-run] created   .agents/skills/eventsalsa-tactical/SKILL.md
[dry-run] created   .agents/skills/eventsalsa-tactical/references/choreo-grammar.md
[dry-run] created   .agents/skills/eventsalsa-testing/SKILL.md
[dry-run] created   AGENTS.md
[dry-run] created   .claude/skills/eventsalsa-boundaries
[dry-run] created   .claude/skills/eventsalsa-choreo-trace
[dry-run] created   .claude/skills/eventsalsa-configure
[dry-run] created   .claude/skills/eventsalsa-cqrs
[dry-run] created   .claude/skills/eventsalsa-encryption
[dry-run] created   .claude/skills/eventsalsa-event-sourcing
[dry-run] created   .claude/skills/eventsalsa-messaging
[dry-run] created   .claude/skills/eventsalsa-oracle
[dry-run] created   .claude/skills/eventsalsa-query-builder
[dry-run] created   .claude/skills/eventsalsa-refactoring
[dry-run] created   .claude/skills/eventsalsa-runtime-config
[dry-run] created   .claude/skills/eventsalsa-sdd
[dry-run] created   .claude/skills/eventsalsa-state-based
[dry-run] created   .claude/skills/eventsalsa-tactical
[dry-run] created   .claude/skills/eventsalsa-testing
[dry-run] created   CLAUDE.md
```

Run `eventsalsa list` at any time to inspect the baseline, pack, and add-ons compiled into your installed binary.

### Prebuilt release binaries

Download static binaries and Debian `.deb` packages for Linux (`amd64`, `arm64`), macOS (`darwin` Apple Silicon `arm64` and Intel `amd64`), and Windows (`amd64`, `arm64`) from [GitHub Releases](https://github.com/eventsalsa/eventsalsa/releases) under `kit/v*` tags alongside `checksums.txt`. The `choreo` CLI (`choreo/v*`) ships with the exact same `.deb`, `.tar.gz`, `.zip`, and `checksums.txt` packaging on GitHub Releases.

| OS / Package | Architecture | Asset |
| :--- | :--- | :--- |
| Linux | `amd64` / `arm64` | `eventsalsa_<version>_linux_amd64.tar.gz`, `eventsalsa_<version>_linux_arm64.tar.gz` |
| Debian / Ubuntu (`.deb`) | `amd64` / `arm64` | `eventsalsa_<version>_linux_amd64.deb`, `eventsalsa_<version>_linux_arm64.deb` |
| macOS (`darwin`) | Apple Silicon (`arm64`) / Intel (`amd64`) | `eventsalsa_<version>_darwin_arm64.tar.gz`, `eventsalsa_<version>_darwin_amd64.tar.gz` |
| Windows | `amd64` / `arm64` | `eventsalsa_<version>_windows_amd64.zip`, `eventsalsa_<version>_windows_arm64.zip` |

Verify the download against `checksums.txt`, make the binary executable on Linux/macOS, and place it on your `PATH`:

```bash
# Example for Linux amd64 (replace OS/arch as needed; use `shasum -a 256 -c -` on macOS).
# Resolves the latest kit/v* release automatically; or set VERSION explicitly to pin one.
VERSION="$(curl -fsSL 'https://api.github.com/repos/eventsalsa/eventsalsa/releases?per_page=100' \
  | grep -oE '"tag_name":\s*"kit/v[0-9]+\.[0-9]+\.[0-9]+"' | head -n1 \
  | sed -E 's/.*"kit\/v([^"]+)".*/\1/')"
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
VERSION="$(curl -fsSL 'https://api.github.com/repos/eventsalsa/eventsalsa/releases?per_page=100' \
  | grep -oE '"tag_name":\s*"kit/v[0-9]+\.[0-9]+\.[0-9]+"' | head -n1 \
  | sed -E 's/.*"kit\/v([^"]+)".*/\1/')"
DEB="eventsalsa_${VERSION}_linux_amd64.deb"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/kit/v${VERSION}/${DEB}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/kit/v${VERSION}/checksums.txt"
grep "${DEB}" checksums.txt | sha256sum -c -
sudo apt install "./${DEB}"
eventsalsa --version
```

On Windows (PowerShell):

```powershell
$Version = (Invoke-RestMethod "https://api.github.com/repos/eventsalsa/eventsalsa/releases?per_page=100" |
  Where-Object { $_.tag_name -match '^kit/v\d+\.\d+\.\d+$' } |
  Select-Object -First 1 -ExpandProperty tag_name) -replace '^kit/v', ''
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
# Install the eventsalsa CLI (zero external dependencies)
go install eventsalsa.dev/kit/cmd/eventsalsa@latest

# Optional: import eventsalsa.dev/kit or eventcheck in Go tests or tools
go get eventsalsa.dev/kit
```

## Core skills, packs, and add-ons

Every table below matches `eventsalsa list` and the files embedded in `kit/assets/`.

### Baseline rule and 15 core skills (always installed)

| Artifact | Plane | Focus |
| :--- | :--- | :--- |
| `rules/eventsalsa.md` (`AGENTS.md`) | Root | Tactical Definition vs. Implementation Interpretation, universal invariants (context autonomy, single-aggregate commands, explicit tx, fail-loud strictness / no deceptive fallbacks, edge trust boundaries, immutable versioned schemas, migration-owned DB schemas, test-only tracing), and baseline verification gates |
| `eventsalsa-tactical` | Tactical | All 10 `.choreo` tactical elements & hard choreography laws, `specs/` bundle layout (`domain.md`, optional `infra.md`, `scenarios/`, `journeys/`), `choreo` / `check-specs` / `check-events` gates (+ `references/choreo-grammar.md`) |
| `eventsalsa-boundaries` | Interpretation | Dependency direction, `.go-arch-lint.yml` (`version: 3`), canonical `<ctx>/infra/` subpackages, one-concept-per-file cohesion, runnable `cmd/` entrypoints, and CQRS boundary (+ `references/go-arch-lint.md`) |
| `eventsalsa-runtime-config` | Interpretation | Typed env-backed runtime config consumed solely by `cmd/` and `bootstrap/`, explicit defaults for operational tuning vs. zero-fallback required secrets/endpoints, fail-fast aggregated validation, and redacted `Secret` logging (+ `references/env-config.md`, `references/caarlos0-env.md`) |
| `eventsalsa-cqrs` | Interpretation | Pure `Decider[S, E]` + `spectest` (1:1 with `domain.md`), `command.Bus` vs. `query.Bus`, pipeline ordering & refusal classification, edge opacity, causation, ACLs, and versioned `public/` contracts (+ `references/cqrs.md`) |
| `eventsalsa-event-sourcing` | Interpretation | Event-Sourced persistence (`store`, `snapshot`, `cqrs/persistence/postgres`, `consumer`), immutable `events/vN/` + typed decoding, snapshots, explicit `DBTX`/tx, inline vs. async projections, `Reactor`/`TxReactor`, per-BC tables, PgBouncer/pools (+ `references/event-sourcing.md`) |
| `eventsalsa-state-based` | Interpretation | State-Based PostgreSQL CQRS (`cqrs/persistence`, `pgx/v5`), zero event-store coupling, OCC, single-tx composition, explicit read-only queries, direct field encryption + canary checks, PgBouncer/pools (+ `references/state-based.md`) |
| `eventsalsa-query-builder` | Interpretation | Complex or dynamic SQL queries on both read-side `query.Bus` handlers and write-side State-Based repositories using parameterized SQL builders (Squirrel recommended), escaped `LIKE`/`ILIKE`, allowlisted identifiers, bounded deterministic pagination, blind-index filtering, and OCC `UPDATE`s (+ `references/squirrel.md`) |
| `eventsalsa-messaging` | Interpretation | Publication & outbox atomicity, isolated fan-out, binary/replica-safe outboxes, `cqrs/messaging` envelopes & topic-independent AAD, causation, wire confidentiality, consumer pipeline order, forwarder isolation, durable non-dropping DLQs, fail-fast supervised `cmd/` workers (+ `references/watermill.md`) |
| `eventsalsa-encryption` | Interpretation | `@encrypt(erasable\|rotatable [, by: <field>])` interpretation: DEK lifecycles (no key resurrection), batch session caching, decrypt-before-upcast, compress-before-encrypt snapshots, canonicalized nullable HMAC blind indexes, scoped-KEK transit sealing, runtime canary checks (+ `references/encryption.md`) |
| `eventsalsa-testing` | Interpretation | Test-tier placement (`spectest`, zero-infra adapter unit tests, flat `integration_test/`, E2E), shared `TestMain` PostgreSQL harness, business-purpose naming, flat `integration_test/` entrypoint prefixes (`cqrs_`, `http_rest_`/`http_`, `cli_`, `msg_`, `grpc_`, `mcp_`), and runner-native E2E organization |
| `eventsalsa-choreo-trace` | Interpretation | Test-only `eventsalsa.dev/choreo/trace` wrapping real production adapters, 1:1 `WithFlowKey` tagging, and `CHOREO_TRACE_OUT` export from integration flows (+ `references/choreo-trace.md`) |
| `eventsalsa-configure` | Lifecycle | Re-entrant Day-0 skeleton & Day-2 add-on delta bootstrap, stable `go.mod` `tool` pins, concise unmanaged `AGENTS.md` Project Profile, and skeleton verification before `eventsalsa-sdd` |
| `eventsalsa-sdd` | Lifecycle | Thin orchestrator pipeline: Gate 1 spec freeze (zero open decisions), Gate 2 fresh delegated Builder (3 checkpoints), and mandatory Gate 3 clean-room Oracles with Completion Contract |
| `eventsalsa-oracle` | Lifecycle | Independent two-session verification (Session A blind acceptance incl. failure/DLQ durability, opacity & canary checks; Session B symbolic gates, Spec Closure, semantic fidelity & whole-system `infra.md` audit) |
| `eventsalsa-refactoring` | Lifecycle | Incremental boy-scout refactoring playbook and behavior-preserving extraction steps pointing to `eventsalsa-boundaries` for target layout |

### Curated pack (`-packs`)

| Pack ID | Included Add-Ons | Purpose |
| :--- | :--- | :--- |
| `recommended` | `dlq`, `fx`, `github-ci`, `pr-workflows`, `proto-buf`, `schema-isolation`, `testing-e2e` | Opinionated production service add-ons (DI, Protobuf, schema isolation, DLQ, E2E, CI, PR workflows) layered on top of the baseline |

### Opt-in add-ons (`-addons`)

| Add-On ID | Installed Skill | Focus |
| :--- | :--- | :--- |
| `dlq` | `eventsalsa-dlq` | Decoupled PostgreSQL dead-letter queue (`eventsalsa.dev/dlq`) with hot/archive tables, non-dropping capture, two-phase `Redrive` vs. atomic `RedriveTx`, GDPR `ScrubBySubject`, zero-payload-leak `Observer`, and optional `cmd/dlq` CLI (+ `references/dlq.md`) |
| `fx` | `eventsalsa-fx` | Compose composition-root modules with Uber `fx` while keeping delivery endpoints separate and runtime bindings overridable (`fx.Decorate`) in integration tests |
| `github-ci` | `eventsalsa-github-ci` | Least-privilege GitHub Actions workflows automating `gofmt`, `go vet`, `-race`, `go-arch-lint`, `go generate` drift, `check-specs`, `check-events`, `buf`, `choreo`, `gosec`, `govulncheck`, and single-workflow `release-please` with SHA-pinned actions |
| `guided-review` | `eventsalsa-guided-review` | Local AI-assisted review walkthroughs for single PRs and stacked PR chains using non-destructive `git worktree` isolation, generated-code diff filters, choreography context, sandbox-aware MCP fallbacks, and optional confirmed GitHub review posting (+ `references/cli-review.md`) |
| `monorepo` | `eventsalsa-monorepo` | Monolith-first monorepo layout (`specs/`, `services/backend/`, `contracts/`, `clients/`, `infra/`, `testing/`), scoped shared kernels, manifest releases, and trunk-based hotfixes |
| `openapi-ogen` | `eventsalsa-openapi-ogen` | Thin contract-first REST handlers via `ogen` delegating to `command.Bus.Dispatch` and `query.Execute[R]` without `domain`/`infra` coupling |
| `pr-workflows` | `eventsalsa-pr-workflows` | Fit `choreo diff`, `choreo check`, and visual choreography previews into standard pull request descriptions without tracking generated artifacts |
| `proto-buf` | `eventsalsa-proto-buf` | Protobuf public contracts with `*pb.Msg` pointer discipline (`copylocks`), `timestamppb` guards, `protojson`, `buf lint`/`breaking`, and `gosec -exclude-generated` |
| `schema-isolation` | `eventsalsa-schema-isolation` | Enforce bounded-context PostgreSQL schema isolation via `LOGIN NOINHERIT` `app_rw`/`app_ro` roles, transaction-scoped `SET LOCAL ROLE`, `app_migrator` ownership, colocated infra tables, and per-BC worker pools (+ `references/pg-roles.md`) |
| `storming` | `eventsalsa-storming` | Interactive Event Storming workshops writing session-scoped `.choreo` specs and `domain.md` files under `event_storming/YYYY-MM-DD-<topic-slug>/` (also fetchable raw at `https://eventsalsa.dev/kit@latest/addons/storming/SKILL.md`) |
| `testing-e2e` | `eventsalsa-testing-e2e` | Black-box E2E testing against real PostgreSQL and brokers with ephemeral cold-start isolation, bounded eventual-consistency polling, canary checks, DLQ durability, and Venom / Bruno OpenCollection references (+ `references/venom.md`, `references/opencollection.md`) |
| `ux` | `eventsalsa-ux` | Optional client UI/UX spec separation (`DESIGN.md` visual system + `ux.md` behavioral flows) under `specs/_ux/` (reserved pass-through in `eventsalsa check-specs`) or `clients/<client>/` |

## Safe customization and upgrades (`eventsalsa sync`)

Upgrading AI Kit preserves your project-specific notes and custom agent skills:

- **Fenced rules (`AGENTS.md`) and symlinks (`CLAUDE.md`):** Managed rules sit between `<!-- eventsalsa-kit:begin -->` and `<!-- eventsalsa-kit:end -->` (plus an active add-ons marker `<!-- eventsalsa-kit-addons: ... -->`). Text outside those markers stays intact during `eventsalsa init` and `eventsalsa sync`. With `-targets claude`, `CLAUDE.md` symlinks directly to `AGENTS.md`.
- **Managed skills (`.agents/skills/`, `.claude/skills/`):** Managed skill files carry `<!-- managed-by: eventsalsa.dev/kit -->`. Custom skills lack that marker and are left untouched.
- **Upgrade cleanup:** `eventsalsa sync` removes stale legacy rule files (`.rules`, `.agents/rules/eventsalsa.md`, `.cursor/rules/eventsalsa.mdc`), retired skills (`eventsalsa-choreo`, `eventsalsa-consumer`, `eventsalsa-ddd`, `eventsalsa-domain`, `eventsalsa-factory`, `eventsalsa-go-arch-lint`, `eventsalsa-package-layout`, `eventsalsa-postgres`, `eventsalsa-spec-workflow`, `eventsalsa-testcontainers`, `eventsalsa-watermill`), and obsolete managed `references/*.md` files while preserving user-created files.

```bash
# Refresh previously installed targets and preserve active packs/add-ons
eventsalsa sync

# Replace active optional add-ons with the recommended pack
eventsalsa sync -packs recommended

# Switch from a pack to explicit add-ons
eventsalsa sync -packs none -addons proto-buf,github-ci

# Remove all optional add-ons cleanly
eventsalsa sync -addons none
# or equivalently:
eventsalsa sync -packs none

# Preview changes safely first
eventsalsa sync -dry-run
```

:::caution
Do not combine `-packs` with `-addons none` in the same invocation (for example `eventsalsa init -packs recommended -addons none`). Use `-packs none` alone or `-packs none -addons <id>` instead.
:::

## CLI reference: deterministic checks

### `eventsalsa check-specs`

[`eventsalsa.dev/kit/speccheck`](https://pkg.go.dev/eventsalsa.dev/kit/speccheck) keeps `specs/` directories organized with explicit path allowlists and two strictness levels (`-level strict|loose`, defaulting to `strict`):

- **`-level strict` (default):** Enforces the canonical `specs/` allowlist (`specs/infra.md`, `specs/<ctx>/<ctx>.choreo`, `specs/<ctx>/<capability>.choreo`, `specs/<ctx>/scenarios/*.choreo`, `specs/journeys/*.choreo`, `specs/<ctx>/domain.md`, `specs/<ctx>/infra.md`, linked `specs/<ctx>/<capability>.md`, `specs/journeys/<journey>.md`), context parity with `.choreo` (with `actor`/`external` declared inside `context { ... }`), valid local links, zero `Open Decisions` headings, and zero non-living-spec headings (`SPEC006`).
- **`-level loose`:** Suited for active Event Storming workshops (`storming`), early prototypes, or `.choreo`-only repositories such as [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing/specs). Relaxes `.choreo` folder layout, per-context `domain.md` requirements, `Open Decisions`, and non-living-spec heading checks while keeping the Markdown allowlist and local link validity enforced.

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
| `SPEC002` | `open-decisions-present` | Rejects any committed `Open Decisions` heading in `specs/**/*.md` (outside fenced code blocks, `strict` only so discovery sessions can capture open questions before Gate 1). |
| `SPEC003` | `broken-or-orphan-markdown` | Rejects broken relative Markdown links (both levels), unlinked `<ctx>/<capability>.md` splits (`strict`), and `specs/journeys/<name>.md` without a matching-basename `specs/journeys/<name>.choreo` (`strict`). |
| `SPEC004` | `context-spec-mismatch` | Enforces 1:1 parity between `.choreo` `context <ctx>` declarations and `specs/<ctx>/{<ctx>.choreo,domain.md}` directories (`strict`). |
| `SPEC006` | `non-living-spec-heading` | Rejects non-living-spec headings (`Out of Scope`, `Non-Goals`, `Deferred`, `Future Work`, `Rejected Decisions`/`Alternatives`, `Alternatives Considered`, `Decision Log`, `Changelog`, `Revision History`, `Migration Notes`, `Session Notes`, `Agent Notes`) in `specs/**/*.md` outside fenced code blocks (`strict` only). |

### `eventsalsa check-events`

[`eventsalsa.dev/kit/eventcheck`](https://pkg.go.dev/eventsalsa.dev/kit/eventcheck) provides `buf breaking`-style compatibility checks for Go domain events across single-service, nested `internal/component/<ctx>`, monorepo, or standalone `events/` layouts using `store/eventmap`'s directory versioning rules (`v<N>/` → `vN`, flat `events/*.go` → `v1`).

Discovery is controlled via `-discovery` (`auto` by default, or `eventmap-gen`):

- **`-discovery auto` (default):** Sniffs `eventmap-gen` usages (both `//go:generate ... eventmap-gen -input ...` directives and `// Code generated by eventmap-gen` codec imports resolved via local or ancestor `go.mod` files) and unions them with `**/domain/events` directories so un-migrated packages are still checked. Falls back to non-`public` `**/events` directories only when neither exists.
- **`-discovery eventmap-gen`:** Restricts discovery strictly to sniffed `eventmap-gen` directives and generated codec imports without folder-name guessing (returns zero violations when none exist).

```bash
# Check .choreo spec and encryption codec parity only (EVENT005-EVENT006)
eventsalsa check-events -dir .

# Compare working tree against a git branch, ref, tag, or baseline directory (EVENT001-EVENT006)
eventsalsa check-events -dir . -against main
eventsalsa check-events -dir . -against .git#branch=main
eventsalsa check-events -dir . -against .git#tag=v1.2.0
eventsalsa check-events -dir . -against HEAD~1 -format json

# Enforce strict eventmap-gen-only discovery
eventsalsa check-events -dir . -against main -discovery eventmap-gen

# Point explicitly at a standalone events/ directory and specs folder
eventsalsa check-events -dir ./internal/ordering/domain/events -against /path/to/baseline/events -specs ./specs
```

`eventsalsa check-events` resolves git baselines directly via `git ls-tree` and `git cat-file --batch` without modifying your working tree. When `-against` is omitted, git comparison rules (`EVENT001`–`EVENT004`) are skipped while `EVENT005`–`EVENT006` still run. On zero violations with `-format json`, it prints `[]`.

| Code | Rule | What it checks |
| :--- | :--- | :--- |
| `EVENT001` | `event-deleted-or-renamed` | Blocks deleting or renaming any baseline `(module, StructName, vN)` domain event struct. |
| `EVENT002` | `field-removed-or-renamed` | Blocks removing or renaming any persisted JSON wire key on an existing `(module, StructName, vN)` struct (`json:"-"` is ignored; `json:"-,"` preserves literal `"-"`). |
| `EVENT003` | `incompatible-field-type` | Blocks wire-incompatible Go type changes (narrowing ints, pointer removal, `[]byte` changes, toggling `json:",string"`) on existing `(module, StructName, vN)` fields. |
| `EVENT004` | `committed-version-immutable` | Blocks mutating committed `vN` structs (new fields, altered `omitempty`/`omitzero`, Go field renames, or widening type edits like `int32 -> int64`) so you introduce `v(N+1)/<event>.go` instead. |
| `EVENT005` | `spec-parity` | Cross-checks `.choreo` `event <Name> v<N>` declarations against Go domain events and validates exact wire-field, type (`string`/`text`, `int`/`int32`/`int64` where `.choreo` `int64` requires an exact `int64` Go field, `uint`/`uint32`/`uint64`, `float`/`float32`/`float64`, `bool`/`boolean`, `bytes`, `uuid`, `timestamp`/`datetime`/`time`, `any`/`json`, slices `[]T` / `list<T>` / `array<T>`), and optionality (`*T` / `omitempty` / `omitzero` matching `T?` / `optional<T>` / `@optional` / `@nullable`) parity when `fields { ... }` is declared. |
| `EVENT006` | `encryption-codec-parity` | Verifies that `@encrypt(erasable \| rotatable [, by: <field>])` fields match `eventmap-gen -custom` directives and generated `CustomCodecs` fields (applies deterministically only to contexts using `eventmap-gen`; verify confidentiality across all persistence styles via runtime canary checks). |

:::note
Keep `.choreo` `fields { ... }` flat and optional; it acts as a wire-parity anchor rather than a nested value-object type system or code-generation schema.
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

## Where to go next

- **End-to-end workflow:** [Getting started](../../getting-started/)
- **Specs, live traces, and visual PR diffs:** [Choreography](../choreo/)
- **In-memory domain tests:** [Spectest](../spectest/)
- **Event sourcing and schema evolution:** [Store](../store/) and [Snapshot](../snapshot/)
- **Command and query buses:** [CQRS](../cqrs/)
- **Field encryption and crypto-shredding:** [Encryption](../encryption/)
- **Runnable reference service:** [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing) on GitHub
