---
title: AI Kit
description: Clean Architecture rules, coding-agent skills, specs/ and event schema linters, and workflow guidance for Go services via eventsalsa.dev/kit.
---

AI coding agents write Go code quickly. What keeps a codebase healthy over months is clear boundaries, readable specs, and deterministic checks instead of repeating the same architectural prompt every session.

**AI Kit** (`eventsalsa.dev/kit`, CLI binary `eventsalsa`) installs those guardrails directly into your repository so humans and agents share the same rules, skills, and automated checks.

:::tip[New to eventsalsa?]
Start with the visual walkthrough in [Take a tour](../../../tour/) or follow the end-to-end setup in [Getting started](../../getting-started/), then use this page to configure AI Kit and look up detailed CLI references.
:::

*(Note: throughout this guide, **domain** means the problem space your software models, which is often broader than or distinct from a commercial business.)*

## What AI Kit gives you

Running `eventsalsa init` adds a small, version-controlled baseline alongside three pure-Go checks:

- **Shared rules (`AGENTS.md`):** Tactical Definition vs. Implementation Interpretation, universal architectural guardrails (including fail-loud determinism, single-aggregate commands, explicit transactions, trust boundaries, and migration-owned schemas), fenced between `<!-- eventsalsa-kit:begin -->` and `<!-- eventsalsa-kit:end -->` so your own team notes stay untouched.
- **14 core skills (`.agents/skills/`):** Pure, timeless architectural guardrails in `SKILL.md` paired with optional offline idiomatic examples in `references/*.md`, organized across Tactical Definition (`eventsalsa-tactical`), 9 Implementation Interpretations (`eventsalsa-boundaries`, `eventsalsa-runtime-config`, `eventsalsa-cqrs`, `eventsalsa-event-sourcing`, `eventsalsa-state-based`, `eventsalsa-query-builder`, `eventsalsa-messaging`, `eventsalsa-encryption`, `eventsalsa-choreo-trace`), and 4 Delivery/Maintenance Lifecycle skills (`eventsalsa-configure`, `eventsalsa-sdd`, `eventsalsa-oracle`, `eventsalsa-refactoring`).
- **Optional add-ons and packs (`-packs`, `-addons`):** Enable integrations like `dlq`, `storming`, `ux`, `pr-workflows`, `github-ci`, `proto-buf`, `fx`, `openapi-ogen`, `monorepo`, `schema-isolation`, or `testing-e2e` only when your project uses them so context windows stay lean.
- **Deterministic CLI gates:** Validate your `specs/` bundle (`eventsalsa check-specs`) and guard persisted Go domain events against breaking edits or `.choreo` drift (`eventsalsa check-events`), paired with `go-arch-lint check` for import boundaries.

All modern tools that read `AGENTS.md` and `.agents/skills/` natively (`Antigravity`, `Zed`, `Cursor`, `Codex`, etc.) pick up the baseline automatically. Pass `-targets claude` when you also want Claude Code compatibility symlinks (`CLAUDE.md` and `.claude/skills/`).

## Quick start

Install the `eventsalsa` CLI (pure Go standard library, Go `1.27.4+`), or grab a [prebuilt release binary](#prebuilt-release-binaries) below:

```bash
go install eventsalsa.dev/kit/cmd/eventsalsa@latest
```

Then initialize your repository:

```bash
# 1. Universal baseline: AGENTS.md + 14 core skills (+ references/) in .agents/skills/
eventsalsa init

# 2. Also add Claude Code symlinks (CLAUDE.md and .claude/skills/)
eventsalsa init -targets claude

# 3. Add the recommended bundle (dlq, fx, github-ci, pr-workflows, proto-buf, schema-isolation, testing-e2e)
eventsalsa init -packs recommended

# 4. Layer individual add-ons (for example Event Storming + OpenAPI)
eventsalsa init -addons storming,openapi-ogen

# 5. Combine pack, extra add-ons, and Claude symlinks
eventsalsa init -targets claude -packs recommended -addons monorepo,openapi-ogen

# 6. Preview every planned file write without touching disk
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
[dry-run] created   CLAUDE.md
```

Editors that read `AGENTS.md` and `.agents/skills/` natively (`Antigravity`, `Zed`, `Cursor`, `Codex`) pick up the baseline without tool-specific target flags. Run `eventsalsa list` at any time to see the exact baseline, pack, and add-ons compiled into your installed binary.

## How a typical workflow runs

When you pair AI Kit with [Choreography](../choreo/), humans and coding agents work inside one closed 4-step loop where the same `.choreo` spec acts as both the **input design contract** and the **output verification oracle**:

<div class="diagram-light diagram-transparent">

![How AI Kit works schematic showing the 4-step closed loop: 1. Specify (.choreo), 2. Build, 3. Check and Integrate, and 4. Verify and Diff closing back against .choreo](../../../../assets/diagrams/kit-architecture.png)

</div>

<div class="diagram-dark diagram-transparent">

![How AI Kit works schematic showing the 4-step closed loop: 1. Specify (.choreo), 2. Build, 3. Check and Integrate, and 4. Verify and Diff closing back against .choreo](../../../../assets/diagrams/kit-architecture-dark.png)

</div>

1. **Discover and lock the spec (`eventsalsa-storming` → `specs/`):** Explore events, actors, commands, policies, and read models before writing Go code. With the `storming` add-on, workshop drafts land in `event_storming/YYYY-MM-DD-<topic-slug>/`. Once agreed, promote the locked behavioral model into `specs/<context>/<context>.choreo` and present-tense numbered rules in `specs/<context>/domain.md` (plus optional `infra.md` overrides), checked with `choreo fmt`, `choreo lint -strict`, and `eventsalsa check-specs -dir .` with zero open decisions.
2. **Build with an isolated Builder (`eventsalsa-sdd`):** Invoke `eventsalsa-sdd` to orchestrate the locked spec slice through a fresh Builder subagent (pure `domain/` deciders with `Decider[S, E]` and `spectest`, versioned `*/public` contracts, `infra/` adapters for Event-Sourced or State-Based storage, migrations, and integration tests), passing static checks (`gofmt`, `go vet`, `go test -race`, `go-arch-lint check`, `eventsalsa check-events`) before handoff.
3. **Verify live traces (`choreo verify` & `choreo diff`):** Run integration tests against real PostgreSQL with test-only `choreo/trace` wrappers exporting `CHOREO_TRACE_OUT`. `choreo verify` confirms the live execution trace matches `.choreo`, and `choreo diff` shows reviewers exactly what shifted in the domain flow before reading every line of Go.
4. **Independent Oracle review (`eventsalsa-oracle`):** A clean-room Oracle subagent, isolated from the Builder session, runs symbolic gates, blind acceptance probes against public entrypoints, and a semantic fidelity audit against the governing spec closure, emitting a strict `PASS` or `FAIL`. Any `FAIL` cycles back to the Builder rather than loosening checks.

### What `.choreo` intentionally leaves out

`.choreo` is a **behavioral contract and verification oracle**, not a code generator:

- It never compiles into Go domain code, Protobuf contracts, or SQL DDL.
- It excludes runtime boolean guards (`when ...`), nested value-object structs, HTTP/gRPC route shapes, and concrete storage mechanics. Model conditional branches as distinct domain events (such as `PaymentCaptured` vs. `PaymentDeclined`), command `rejects` reasons, and separate scenarios. Keep predicates, nested types, transport contracts, and SQL in Go, Protobuf, and SQL.

## Core skills & add-ons

Every table below matches `eventsalsa list` and the files embedded in `kit/assets/`.

### Baseline rule and 14 core skills (always installed)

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
| `eventsalsa-choreo-trace` | Interpretation | Test-only `eventsalsa.dev/choreo/trace` wrapping real production adapters, 1:1 `WithFlowKey` tagging, `CHOREO_TRACE_OUT` export, and flat real-PostgreSQL `integration_test/` suites (+ `references/choreo-trace.md`) |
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
| `monorepo` | `eventsalsa-monorepo` | Monolith-first monorepo layout (`specs/`, `services/backend/`, `contracts/`, `clients/`, `infra/`, `testing/`), scoped shared kernels, manifest releases, and trunk-based hotfixes |
| `openapi-ogen` | `eventsalsa-openapi-ogen` | Thin contract-first REST handlers via `ogen` delegating to `command.Bus.Dispatch` and `query.Execute[R]` without `domain`/`infra` coupling |
| `pr-workflows` | `eventsalsa-pr-workflows` | Fit `choreo diff`, `choreo check`, and visual choreography previews into standard pull request descriptions without tracking generated artifacts |
| `proto-buf` | `eventsalsa-proto-buf` | Protobuf public contracts with `*pb.Msg` pointer discipline (`copylocks`), `timestamppb` guards, `protojson`, `buf lint`/`breaking`, and `gosec -exclude-generated` |
| `schema-isolation` | `eventsalsa-schema-isolation` | Enforce bounded-context PostgreSQL schema isolation via `LOGIN NOINHERIT` `app_rw`/`app_ro` roles, transaction-scoped `SET LOCAL ROLE`, `app_migrator` ownership, colocated infra tables, and per-BC worker pools (+ `references/pg-roles.md`) |
| `storming` | `eventsalsa-storming` | Interactive Event Storming workshops writing session-scoped `.choreo` specs and `domain.md` files under `event_storming/YYYY-MM-DD-<topic-slug>/` (also fetchable raw at `https://eventsalsa.dev/kit@latest/addons/storming/SKILL.md`) |
| `testing-e2e` | `eventsalsa-testing-e2e` | Black-box E2E testing against real PostgreSQL and brokers with ephemeral cold-start isolation, bounded eventual-consistency polling, canary checks, DLQ durability, and Venom / Bruno OpenCollection references (+ `references/venom.md`, `references/opencollection.md`) |
| `ux` | `eventsalsa-ux` | Optional client UI/UX spec separation (`DESIGN.md` visual system + `ux.md` behavioral flows) under `specs/_ux/` (reserved pass-through in `eventsalsa check-specs`) or `clients/<client>/` |

---

## Deep-dive reference

Everything below covers installation alternatives, safe upgrades, automated gate rules, schema evolution, and a full walkthrough on a real example repository.

### Prebuilt release binaries

Download static binaries and Debian `.deb` packages for Linux (`amd64`, `arm64`), macOS (`darwin` Apple Silicon `arm64` and Intel `amd64`), and Windows (`amd64`, `arm64`) from [GitHub Releases](https://github.com/eventsalsa/eventsalsa/releases) under `kit/v*` tags alongside `checksums.txt`. Substitute the latest `kit/v*` release version below (current release: `kit/v0.0.14`):

| OS / Package | Architecture | Asset |
| :--- | :--- | :--- |
| Linux | `amd64` / `arm64` | `eventsalsa_<version>_linux_amd64.tar.gz`, `eventsalsa_<version>_linux_arm64.tar.gz` |
| Debian / Ubuntu (`.deb`) | `amd64` / `arm64` | `eventsalsa_<version>_linux_amd64.deb`, `eventsalsa_<version>_linux_arm64.deb` |
| macOS (`darwin`) | Apple Silicon (`arm64`) / Intel (`amd64`) | `eventsalsa_<version>_darwin_arm64.tar.gz`, `eventsalsa_<version>_darwin_amd64.tar.gz` |
| Windows | `amd64` / `arm64` | `eventsalsa_<version>_windows_amd64.zip`, `eventsalsa_<version>_windows_arm64.zip` |

Verify the download against `checksums.txt`, make the binary executable on Linux/macOS, and place it on your `PATH`:

```bash
# Example for Linux amd64 (use `shasum -a 256 -c -` on macOS and substitute latest kit/v* tag)
VERSION="0.0.14"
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
VERSION="0.0.14"
DEB="eventsalsa_${VERSION}_linux_amd64.deb"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/kit/v${VERSION}/${DEB}"
curl -fsSLO "https://github.com/eventsalsa/eventsalsa/releases/download/kit/v${VERSION}/checksums.txt"
grep "${DEB}" checksums.txt | sha256sum -c -
sudo apt install "./${DEB}"
eventsalsa --version
```

On Windows (PowerShell):

```powershell
$Version = "0.0.14"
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

### Safe customization & upgrades (`eventsalsa sync`)

Upgrading AI Kit never overwrites your project-specific notes or custom agent skills:

- **Fenced rules (`AGENTS.md`) & symlinks (`CLAUDE.md`):** Managed rules sit between `<!-- eventsalsa-kit:begin -->` and `<!-- eventsalsa-kit:end -->` (plus an active add-ons marker `<!-- eventsalsa-kit-addons: ... -->`). Text outside those markers is left intact during `eventsalsa init` and `eventsalsa sync`. With `-targets claude`, `CLAUDE.md` symlinks directly to `AGENTS.md`.
- **Managed skills (`.agents/skills/`, `.claude/skills/`):** Managed skill files carry `<!-- managed-by: eventsalsa.dev/kit -->`. Your own custom skills lack that marker and are never modified or removed.
- **Upgrade cleanup:** `eventsalsa sync` automatically removes stale legacy rule files (`.rules`, `.agents/rules/eventsalsa.md`, `.cursor/rules/eventsalsa.mdc`), retired skills (`eventsalsa-choreo`, `eventsalsa-consumer`, `eventsalsa-ddd`, `eventsalsa-domain`, `eventsalsa-factory`, `eventsalsa-go-arch-lint`, `eventsalsa-package-layout`, `eventsalsa-postgres`, `eventsalsa-spec-workflow`, `eventsalsa-testcontainers`, `eventsalsa-watermill`), and obsolete managed `references/*.md` files while preserving user-created files.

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

### Walkthrough: `with-event-sourcing`

To see the full 4-step loop in real Go code, inspect [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing). It wires two bounded contexts (`ordering` and `payments`) over PostgreSQL (`store`, `snapshot`, `consumer`, `cqrs/persistence/postgres`) and Watermill using Protobuf contracts and HTTP bearer authentication.

#### 1. Design and lint `.choreo` specs (`specs/`)

Each bounded context declares its model (including context-scoped `actor` and `external` triggers with forward `dispatches`) inside `specs/<context>/<context>.choreo`, and scenarios live under `specs/<context>/scenarios/`:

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

  actor Customer {
    dispatches CreateOrder, AddOrderItem, PlaceOrder
  }

  actor SupportAgent {
    dispatches PlaceOrder
  }

  command PlaceOrder {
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

  policy PaymentPolicy {
    on contract payments.integration.payment_captured.v1 via "PaymentCaptured Inbound ACL" {
      dispatches ConfirmOrder
    }
    on contract payments.integration.payment_declined.v1 via "PaymentDeclined Inbound ACL" {
      dispatches CancelOrder
    }
  }

  policy FulfillmentPolicy {
    on OrderConfirmed {
      dispatches RequestFulfillment
    }
  }
}
```

Scenarios in [`specs/ordering/scenarios/fulfillment.choreo`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/specs/ordering/scenarios/fulfillment.choreo) specify the initiating actor and expected downstream outcomes:

```choreo
scenario "happy-order" {
  step ordering.CreateOrder by Customer
  step ordering.AddOrderItem by Customer
  step ordering.PlaceOrder by Customer
}
```

Format and statically lint specs before writing Go code:

```bash
choreo fmt -w ./specs
choreo lint -strict ./specs
# Choreography spec lint passed (2 context(s), 4 scenario(s))
```

:::note[Markdown companion specs (`domain.md` & optional `infra.md`)]
While `eventsalsa.dev/choreo` validates strictly `.choreo` syntax and runtime traces, AI Kit pairs `.choreo` inside `specs/` with two cleanly separated Markdown files:
- **`domain.md` (required in strict mode):** Keep `specs/<context>/domain.md` (terms, invariants, plain numbered rules `1.`, `2.`, `3.` mapped 1:1 to `spectest`, and read SLAs) and optional `specs/journeys/<journey>.md` in present tense without PR changelogs, SQL/Go snippets, or open decisions. Split large contexts by vertical capability (`specs/<context>/<capability>.md` alongside `<capability>.choreo`) linked from `domain.md`.
- **`infra.md` (optional):** Add `specs/infra.md` or `specs/<context>/infra.md` only when overriding runtime defaults or pinning non-traceable parameters (Event-Sourced vs. State-Based choice, broker-routed intra-context policies, `pg_partman`/snapshot retention, `pgxpool`/PgBouncer sizing, DLQ/partitioning, or KMS profiles).
:::

#### 2. Implement pure domain deciders and `spectest`

Domain packages stay 100% pure Go stdlib. In [`internal/ordering/domain/place_order.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/internal/ordering/domain/place_order.go), `DecidePlaceOrder` enforces invariants without touching SQL or brokers:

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

[`internal/ordering/domain/decider_test.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/internal/ordering/domain/decider_test.go) checks each command path and sentinel refusal in memory using [`eventsalsa.dev/spectest`](../spectest/):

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

#### 3. Wire infra, `bootstrap/`, `http/`, and run gates

Keep persistence, inline projections (`OrderSummaryProjection`), `consumer.Reactor` relays, and Watermill subscribers inside `internal/<module>/infra/`. In [`bootstrap/cqrs.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/bootstrap/cqrs.go), the composition root wires buses and middlewares outermost-first without owning delivery endpoints or importing test tracing packages.

Thin edge handlers in [`http/orders.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/http/orders.go) depend only on `public/commands`, `public/queries`, `cqrs/command`, and `cqrs/query`, never `domain` or `infra`:

```go
func newCommandBus(innerMiddleware ...command.Middleware) (*command.Bus, error) {
	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		return nil, err
	}
	retryMW, err := command.RetryMiddleware(command.RetryConfig{
		MaxAttempts: 3,
		BaseBackoff: 5 * time.Millisecond,
		MaxBackoff:  25 * time.Millisecond,
		RetryIf:     cqrspostgres.IsConcurrencyConflict,
	})
	if err != nil {
		return nil, err
	}
	middlewares := []command.Middleware{
		rejectionClassifierMiddleware(),
		obsMW,
	}
	for _, mw := range innerMiddleware {
		if mw != nil {
			middlewares = append(middlewares, mw)
		}
	}
	middlewares = append(middlewares, retryMW)
	return command.NewBus(command.WithMiddleware(middlewares...))
}
```

```bash
# Enforce per-context & layer boundaries via .go-arch-lint.yml
go-arch-lint check

# Verify domain event compatibility & .choreo spec parity (auto-sniffs eventmap-gen)
eventsalsa check-events -dir .
# Event schema check passed (.)

# Or restrict strictly to eventmap-gen discovery without folder-name heuristics
eventsalsa check-events -dir . -discovery eventmap-gen
```

#### 4. Capture live traces and verify conformance

Integration tests in `integration_test/` start PostgreSQL via `testcontainers-go` and attach `eventsalsa.dev/choreo/trace` wrappers strictly inside test helpers, exporting `CHOREO_TRACE_OUT` on exit:

```bash
CHOREO_TRACE_OUT="$PWD/artifacts/choreography-trace.json" \
  go test -p 1 -race -count=1 -tags=integration ./integration_test

choreo verify -spec ./specs -trace ./artifacts/choreography-trace.json
# Choreography verification passed (2 context(s), 99 trace node(s))
```

Committed [`spec_conformance_test.go`](https://github.com/eventsalsa/eventsalsa/blob/main/choreo/examples/with-event-sourcing/spec_conformance_test.go) then locks spec parity directly into fast unit tests (`go test -race -count=1 ./...`):

```go
ws, parseDiags, err := spec.LoadPath("specs")
// ... assert len(parseDiags) == 0, err == nil, and len(lintDiags) == 0 from lint.Analyze(ws, lint.Config{})
live, err := choreo.ReadSnapshotFile(filepath.Join("artifacts", "choreography-trace.json"))
report, err := spec.Verify(ws, live, spec.VerifyConfig{})
if !report.OK {
	t.Fatalf("spec conformance failed with %d mismatch(es): %+v", len(report.Mismatches), report.Mismatches)
}
```

From the captured trace, `choreo render` and `choreo diff` produce offline interactive HTML maps and PR behavioral diffs without touching production code:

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

### Architecture verification (`go-arch-lint`)

AI Kit leaves static Go import checks to [`go-arch-lint`](https://github.com/fe3dback/go-arch-lint) (`.go-arch-lint.yml`, `version: 3`) rather than imposing one folder tree. Whether your repository uses top-level `internal/<module>/{domain,public,infra}`, nested `internal/component/<ctx>` + `internal/delivery/http`, or a monorepo (`--project-path` beside each `go.mod`, or `workdir:` when `go.mod` sits at root), the same dependency rules apply:

- **Explicit per-context components (`ordering/domain`, `ordering/public`, `ordering/infra`, `payments/domain`, etc.):** Keep each context's `<ctx>/infra` as one outer adapter layer while blocking cross-imports into sibling `*/domain` or `*/infra` packages. Keep any optional shared kernel tiny (immutable value primitives only).
- **Exclude test files on production components** (`excludeFiles: ["_test\\.go$"]`) so `eventsalsa.dev/choreo` and `choreo/trace` stay strictly inside `integration_test/` and `*_test.go`, and `spectest` stays inside `*_test.go`.

| Component | Allowed Project Imports | Allowed External SDKs |
| :--- | :--- | :--- |
| `<ctx>/domain` (`<ctx>/domain/**`) | Own `<ctx>/domain` *(optional tiny `shared` kernel primitives only)* | Stdlib (`spectest` in `*_test.go`) |
| `<ctx>/public` (`<ctx>/public/**`) | Own `<ctx>/public` | Stdlib + serialization (`protobuf`) |
| `<ctx>/infra` (`<ctx>/infra/**`) | Own `<ctx>/domain`, own `<ctx>/public`, external `*/public` *(events/contracts)* | Persistence (`store`, `snapshot`, `pgx`, `encryption`, `cqrs`), async consumers (`consumer`), `protobuf`, broker SDKs |
| `transport` (`http/**`, `delivery/http/**`, `grpc/**`) | `*/public` *(commands, queries)* | Transport & codec frameworks (`net/http`, `grpc`, `cqrs/{command,query}`, `protojson`/`ogen`) |
| `bootstrap` (`bootstrap/**`) | Modules' `*/domain`, `*/infra`, `*/public` | Lifecycle, pools & DI (`pgxpool`, `store/postgres`, `snapshot/postgres`, `cqrs`, `consumer`, broker SDK, `fx`) |
| `entrypoints` (`cmd/**`) | `bootstrap`, `transport`, `*/public` | Lifecycle/runtime flags |

Declare `<ctx>/domain: { mayDependOn: [<ctx>/domain] }` in `deps:` whenever `<ctx>/domain` imports versioned subpackages such as `events/v1`.

```yaml
# .go-arch-lint.yml (excerpt)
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

### Event schema verification (`eventsalsa check-events`)

[`eventsalsa.dev/kit/eventcheck`](https://pkg.go.dev/eventsalsa.dev/kit/eventcheck) provides `buf breaking`-style compatibility checks for Go domain events across single-service, nested `internal/component/<ctx>`, monorepo, or standalone `events/` layouts using `store/eventmap`'s directory versioning rules (`v<N>/` → `vN`, flat `events/*.go` → `v1`).

Discovery is controlled via `-discovery` (`auto` by default, or `eventmap-gen`):

- **`-discovery auto` (default):** Sniffs `eventmap-gen` usages (both `//go:generate ... eventmap-gen -input ...` directives and `// Code generated by eventmap-gen` codec imports resolved via local or ancestor `go.mod` files) and unions them with `**/domain/events` directories so un-migrated packages are still checked. Falls back to non-`public` `**/events` directories only when neither exists.
- **`-discovery eventmap-gen`:** Restricts discovery strictly to sniffed `eventmap-gen` directives and generated codec imports without folder-name guessing (returns zero violations when none exist).

```bash
# Check .choreo spec & encryption codec parity only (EVENT005-EVENT006)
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

### Specs bundle verification (`eventsalsa check-specs`)

[`eventsalsa.dev/kit/speccheck`](https://pkg.go.dev/eventsalsa.dev/kit/speccheck) keeps `specs/` directories organized using explicit path allowlists and two strictness levels (`-level strict|loose`, defaulting to `strict`):

- **`-level strict` (default):** Enforces the canonical `specs/` allowlist (`specs/infra.md`, `specs/<ctx>/<ctx>.choreo`, `specs/<ctx>/<capability>.choreo`, `specs/<ctx>/scenarios/*.choreo`, `specs/journeys/*.choreo`, `specs/<ctx>/domain.md`, `specs/<ctx>/infra.md`, linked `specs/<ctx>/<capability>.md`, `specs/journeys/<journey>.md`), context parity with `.choreo` (with `actor`/`external` declared inside `context { ... }`), valid local links, and zero `Open Decisions` headings.
- **`-level loose`:** Suited for active Event Storming workshops (`storming`), early prototypes, or `.choreo`-only repositories such as [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing/specs). Relaxes `.choreo` folder layout, per-context `domain.md` requirements, and `Open Decisions` sections while still enforcing the Markdown allowlist and local link validity.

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

### Schema & contract evolution (`v1` → `v2`)

Once a domain event or public contract has been committed and persisted, editing its fields or wire keys in place breaks event stream replay (`EVENT001`–`EVENT004`) and downstream consumers. Add a new version side-by-side instead:

#### 1. Keep `events/v1` immutable and add `events/v2`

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

Declare the version chain in `.choreo` (keeping `v1 frozen` so `CHOREO006` guards it and adding `upcasts v1` so `CHOREO005` passes):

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

#### 2. Regenerate `eventmap-gen` and upcast in persistence

Run `go generate` on your `infra/persistence` package (see [`store/examples/eventmap-codegen`](https://github.com/eventsalsa/eventsalsa/tree/main/store/examples/eventmap-codegen) and [Store](../store/#mapping-domain-events-with-eventmap-gen)):

```go
package persistence

//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output . -package persistence
```

`eventmap-gen` inspects the `v1/` and `v2/` directories, emits `EventVersion: 1` for `v1.OrderPlaced` and `EventVersion: 2` for `v2.OrderPlaced`, and generates `MarshalEvent` and `FromESEventAs` (or typed `FieldCodec` / `CustomCodecs` / `NewCodec` when `-custom` is passed for `@encrypt` fields). In your persistence adapter and projection readers, wrap `FromESEventAs[any]` (or `(*Codec[D]).Decode`, decrypting before upcasting) to normalize historical `v1` events into `v2` before calling pure `domain.EvolveOrder`:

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

If you also bump `Snapshot.SchemaVersion` (for example `1 -> 2`), register sequential `Upcasters` (`map[int]snapshot.Upcaster`) on `postgres.SnapshotConfig[S]` so cached `v1` snapshot rows transform in memory on `Load` instead of forcing full stream replays (see [Snapshot](../snapshot/#schema-evolution-and-rolling-deploys)).

#### 3. Version public contracts and verify against `main`

Treat all `public/` contracts (`public/commands`, `public/queries`, `public/events`, topic constants such as `ordering.integration.order_placed.v1` -> `.v2`, `.proto` messages, and REST/gRPC routes) as immutable once released. Introduce `v2` side-by-side with a relay/ACL translation period and guard every PR against your base branch:

```bash
# Guard committed domain events (EVENT001-EVENT004), .choreo field parity (EVENT005), & @encrypt codec parity (EVENT006)
eventsalsa check-events -dir . -against main

# Verify .proto compatibility + .choreo spec & live trace diff
buf breaking --against '.git#branch=main'
choreo lint -strict -base /path/to/main/specs ./specs
choreo diff -base /path/to/main/trace.json -head ./artifacts/choreography-trace.json -html-out diff.html
choreo check -diff diff.json -fail-on-removed-contracts
```
