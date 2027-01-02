---
title: AI Kit
description: Signed architecture styles, independently versioned coding-agent add-ons, .eventsalsa lockfile management, and specs/ and event schema linters via eventsalsa.dev/kit.
---

AI coding agents write Go code quickly. What keeps a codebase healthy over months is clear boundaries, readable specs, and deterministic checks instead of repeating the same architectural prompt every session.

**AI Kit** (`eventsalsa.dev/kit`, CLI binary `eventsalsa`) installs cryptographically verified [styles](../../../../styles/) and independently versioned [add-ons](../../../../addons/) directly into your repository, records exact SHA-256 pins in `.eventsalsa`, and provides deterministic static gates.

:::tip[New to eventsalsa?]
Start with the visual walkthrough in [Take a tour](../../../tour/) or follow the end-to-end setup in [Getting started](../../getting-started/), then use this page as a reference for AI Kit installation, upgrades, styles, add-ons, and CLI checks.
:::

*(Note: throughout this guide, **domain** means the problem space your software models, which is often broader than or distinct from a commercial business.)*

## Styles and add-ons

`eventsalsa` separates opinionated architectural guidance from the CLI binary itself into two versioned, signed bundle types:

- **Styles (required baseline):** A style bundles foundational `AGENTS.md` rules, a cohesive set of baseline skills, and optional `workflow/*.md` stage hooks for one architecture profile. Every project picks one style on `init`. **`timba`** is the first-party Go **modular monolith** style for DDD, CQRS, and Event Sourcing (shipping 16 baseline skills including `dlq`, `proto-buf`, `schema-isolation`, and `testing-e2e`, plus 5 `workflow/*.md` hooks).
- **Add-ons (optional extensions):** An add-on delivers one focused capability (such as `storming`, `openapi-ogen`, `fx`, `monorepo`, `ux`, `pr-workflows`, or `guided-review`) with optional `workflow/*.md` stage hooks that layer onto any style and version independently.

Browse published bundles at [Styles](../../../../styles/) and [Add-ons](../../../../addons/), or read [Contributing](../../project/contributing/) to author a new style or add-on.

## What AI Kit gives you

Running `eventsalsa init -style <name>` downloads a signed bundle from GitHub Releases, verifies its Ed25519 manifest signature and SHA-256 archive digest against the trust root embedded in `eventsalsa`, caches it locally, and writes:

- **Shared rules (`AGENTS.md`):** Tactical Definition vs. Implementation Interpretation and universal architectural invariants (fail-loud determinism, single-aggregate commands, explicit transactions, trust boundaries, and migration-owned schemas), fenced between `<!-- eventsalsa-kit:begin -->` and `<!-- eventsalsa-kit:end -->` so team notes stay untouched.
- **Canonical CLI-managed workflow skills (`.agents/skills/`):** The `eventsalsa` CLI compiles three core methodology skills (`eventsalsa-configure`, `eventsalsa-sdd`, and `eventsalsa-oracle`) from embedded base shells plus any `workflow/*.md` stage hooks contributed by the active style (taking precedence) and enabled add-ons (sorted alphabetically).
- **Style baseline skills (`.agents/skills/`):** The [`timba` style](../../../../styles/) (Go modular monolith) ships **16 baseline skills** (including `dlq`, `proto-buf`, `schema-isolation`, and `testing-e2e`) and **5 `workflow/*.md` hooks**, pairing conceptual guardrails in `SKILL.md` with offline idiomatic examples in `references/*.md`.
- **Optional add-ons (`.agents/skills/`):** Install any of the **7 independently versioned add-ons** (`fx`, `guided-review`, `monorepo`, `openapi-ogen`, `pr-workflows`, `storming`, `ux`) only when your repository needs them. Add-ons contribute both skills and optional `workflow/*.md` hooks (`fx`, `monorepo`, `openapi-ogen`).
- **Lockfile (`.eventsalsa`):** Commits the exact installed style, add-ons, versions, SHA-256 digests, and compatibility targets (`claude`).
- **Deterministic CLI gates:** Validate `specs/` bundles (`eventsalsa check-specs`) and guard persisted Go domain events against breaking edits or `.choreo` drift (`eventsalsa check-events`), paired with `go-arch-lint check` for import boundaries.

All modern tools that read `AGENTS.md` and `.agents/skills/` natively (`Antigravity`, `Zed`, `Cursor`, `Codex`) pick up the baseline automatically. Pass `-targets claude` to add Claude Code compatibility symlinks (`CLAUDE.md` and `.claude/skills/`).

## Design model: Tactical Definition vs. Implementation Interpretation

AI Kit separates **what** the system does from **how** Go implements it:

- **Tactical Definition (`specs/` and `eventsalsa-tactical`):** Describes bounded contexts, aggregates, commands, events, policies, projections, contracts, actors, external systems, scenarios, and `@encrypt` sensitivity annotations independently from storage, transport, or broker choices.
- **Implementation Interpretation (style skills, add-ons, and optional `specs/**/infra.md`):** Maps each tactical element onto Go packages, persistence adapters, messaging pipelines, encryption lifecycles, and delivery edges.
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

Initialize your repository with a signed style (omit `-targets claude` for tools that read `AGENTS.md` and `.agents/skills/` natively):

```bash
# Required -style flag: install timba with Claude Code compatibility symlinks
eventsalsa init -style timba -targets claude

# Include optional add-ons during init
eventsalsa init -style timba -addons storming,openapi-ogen -targets claude

# Pin an exact version (skips eventsalsa.dev catalog lookup completely)
eventsalsa init -style timba@0.0.1 -addons guided-review@0.0.1

# Preview every planned file write (including .eventsalsa) without touching disk
eventsalsa init -style timba -targets claude -dry-run

# Local development mode (unsigned, skips network)
eventsalsa init -style ./styles/timba -addons ./addons/fx
```

### Manage add-ons and upgrades

```bash
# Query the live style and add-on catalogs (supports -json)
eventsalsa list
eventsalsa list -json

# Add an add-on later (updates .agents/skills/, symlinks, and .eventsalsa)
eventsalsa add guided-review
eventsalsa add openapi-ogen@0.0.1
eventsalsa add ./addons/ux

# Remove an add-on cleanly (prunes managed skill files and symlinks)
eventsalsa remove guided-review

# Upgrade style and all add-ons within their current major version
eventsalsa upgrade

# Upgrade a single add-on, switch styles, or jump major version
eventsalsa upgrade guided-review
eventsalsa upgrade -style timba@1

# Reconcile managed files (including canonical workflow skills) strictly from .eventsalsa without bumping versions
eventsalsa sync

# Preview sync or upgrade changes safely first
eventsalsa sync -dry-run
eventsalsa upgrade -dry-run
```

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

## Signing, cache, and `.eventsalsa` lockfile

Every official style and add-on release ships three assets on GitHub Releases: `manifest.json`, `manifest.json.sig` (detached Ed25519 signature), and `<name>-<version>.tar.gz`.

- **Strict transport & trust root:** `eventsalsa` enforces HTTPS with TLS 1.2+, a hardcoded host allowlist (`eventsalsa.dev`, `github.com`, `release-assets.githubusercontent.com`, `objects.githubusercontent.com`), bounded downloads, and an embedded Ed25519 public key (`2026-01`) with revocation support.
- **Verified local cache:** Downloaded bundles are stored atomically in `<UserCacheDir>/eventsalsa/<styles|addons>/<name>/<version>/`. Every cache hit re-verifies the Ed25519 signature and archive SHA-256 before extraction, failing closed on any corruption or tampering.
- **Local dev mode:** Pass `./path`, `../path`, `/abs/path`, or `~/path` to load an unsigned local bundle directory without network access. Arbitrary URL selectors (`http://`, `https://`) are rejected.
- **`.eventsalsa` lockfile (`schema_version: 1`):** Records exact versions and SHA-256 digests so teammates and CI reproduce identical instructions:

```json
{
  "schema_version": 1,
  "style": {
    "name": "timba",
    "version": "0.0.1",
    "sha256": "..."
  },
  "addons": [
    {
      "name": "guided-review",
      "version": "0.0.1",
      "sha256": "..."
    }
  ],
  "targets": ["claude"]
}
```

## Styles and add-ons

Browse full manifests, raw Markdown files, and `llms.txt` indexes in the [Styles catalog](../../../../styles/) and [Add-ons catalog](../../../../addons/).

### Canonical workflow skills (CLI-managed)

The `eventsalsa` CLI compiles and manages these three skills directly in `.agents/skills/` (and links them in `.claude/skills/` when `-targets claude` is enabled), merging `workflow/*.md` stage hooks from the active style (taking precedence) and enabled add-ons (sorted alphabetically):

| Skill | Compiled `workflow/*.md` Hooks | Focus |
| :--- | :--- | :--- |
| `eventsalsa-configure` | `workflow/configure.md` | Re-entrant Day-0 skeleton & Day-2 add-on delta bootstrap |
| `eventsalsa-sdd` | `workflow/gate1.md`, `workflow/gate2.md` | Architect-led spec-driven pipeline (Gate 1 Spec Freeze, Gate 2 Builder, Gate 3 Oracles) |
| `eventsalsa-oracle` | `workflow/gate3-probe.md`, `workflow/gate3-audit.md` | Clean-room two-session verification (blind probes, symbolic gates, Spec Closure, `infra.md` audit) |

### `timba` style (16 baseline skills + 5 workflow hooks)

| Artifact | Focus |
| :--- | :--- |
| `rules/eventsalsa.md` (`AGENTS.md`) | Tactical Definition vs. Implementation Interpretation, universal invariants, and baseline verification gates |
| `workflow/*.md` | Style-specific `configure`, `gate1`, `gate2`, `gate3-probe`, and `gate3-audit` hooks compiled into canonical workflow skills |
| `eventsalsa-boundaries` | Clean Architecture dependency direction, `.go-arch-lint.yml`, canonical `<ctx>/infra/` subpackages (+ `references/go-arch-lint.md`) |
| `eventsalsa-choreo-trace` | Test-only `eventsalsa.dev/choreo/trace` instrumentation and `CHOREO_TRACE_OUT` export (+ `references/choreo-trace.md`) |
| `eventsalsa-cqrs` | Pure `Decider[S, E]` + `spectest`, `command.Bus`, `query.Bus`, ACLs, and `public/` contracts (+ `references/cqrs.md`) |
| `eventsalsa-dlq` | Durable PostgreSQL dead-letter queue (`eventsalsa.dev/dlq`) with redrive leases and GDPR scrubbing (+ `references/dlq.md`) |
| `eventsalsa-encryption` | `@encrypt(erasable\|rotatable [, by: <field>])` lifecycles, blind indexes, and canary checks (+ `references/encryption.md`) |
| `eventsalsa-event-sourcing` | Event-Sourced persistence, immutable `events/vN/`, snapshots, and reactors (+ `references/event-sourcing.md`) |
| `eventsalsa-messaging` | Transactional outboxes, `cqrs/messaging` envelopes, forwarder isolation, and supervised workers (+ `references/watermill.md`) |
| `eventsalsa-proto-buf` | Protobuf public contracts with `buf lint`/`breaking` and pointer discipline (+ `references/proto-buf.md`) |
| `eventsalsa-query-builder` | Parameterized SQL builders (Squirrel recommended) for dynamic reads and OCC updates (+ `references/squirrel.md`) |
| `eventsalsa-refactoring` | Incremental extraction playbook pointing to `eventsalsa-boundaries` |
| `eventsalsa-runtime-config` | Typed env-backed runtime config with fail-fast validation and secret redaction (+ `references/env-config.md`, `references/caarlos0-env.md`) |
| `eventsalsa-schema-isolation` | Bounded-context PostgreSQL schema isolation with `SET LOCAL ROLE` and `app_migrator` (+ `references/pg-roles.md`) |
| `eventsalsa-state-based` | State-Based PostgreSQL CQRS with OCC and explicit transactions (+ `references/state-based.md`) |
| `eventsalsa-tactical` | `.choreo` tactical elements, `specs/` bundle layout, and CLI gates (+ `references/choreo-grammar.md`) |
| `eventsalsa-testing` | Test tiers, shared `TestMain` PostgreSQL harness, and entrypoint prefixes |
| `eventsalsa-testing-e2e` | Black-box E2E testing against real PostgreSQL and brokers (+ `references/venom.md`, `references/opencollection.md`) |

### Independently versioned add-ons (7)

| Add-On | Installed Skill | Workflow Hooks | Focus |
| :--- | :--- | :--- | :--- |
| `fx` | `eventsalsa-fx` | `configure`, `gate3-audit` | Uber `fx` DI composition root boundaries with decoratable runtime bindings |
| `guided-review` | `eventsalsa-guided-review` | — | Local AI-assisted review walkthroughs for single and stacked PRs (+ `references/cli-review.md`) |
| `monorepo` | `eventsalsa-monorepo` | `configure`, `gate2`, `gate3-audit` | Monolith-first monorepo layout, scoped shared kernels, and manifest releases |
| `openapi-ogen` | `eventsalsa-openapi-ogen` | `configure`, `gate1`, `gate2`, `gate3-probe`, `gate3-audit` | Contract-first OpenAPI + `ogen` REST handlers delegating to CQRS buses |
| `pr-workflows` | `eventsalsa-pr-workflows` | — | Integrate choreography diffs, checks, and visual previews into PR workflows |
| `storming` | `eventsalsa-storming` | — | Event Storming workshops writing session-scoped `.choreo` specs and `domain.md` files |
| `ux` | `eventsalsa-ux` | — | Optional client UI/UX spec separation (`DESIGN.md` + `ux.md` under `specs/_ux/`) |

## Safe customization and dynamic cleanup

Upgrading AI Kit preserves your project-specific notes and custom agent skills:

- **Fenced rules (`AGENTS.md`) and symlinks (`CLAUDE.md`):** Managed rules sit between `<!-- eventsalsa-kit:begin -->` and `<!-- eventsalsa-kit:end -->` with no add-on metadata comments inside `AGENTS.md`. Text outside those markers stays intact across every `init`, `add`, `remove`, and `upgrade`. With `-targets claude`, `CLAUDE.md` symlinks directly to `AGENTS.md`.
- **Managed skills (`.agents/skills/`, `.claude/skills/`):** Managed skill files carry `<!-- managed-by: eventsalsa.dev/kit -->`. When you remove an add-on or upgrade to a style version that drops a skill, `eventsalsa` scans `.agents/skills/` and prunes only stale managed skills (and their matching Claude symlinks). User-authored custom skills lack that header and are left untouched.

## CLI reference: deterministic checks

### `eventsalsa check-specs`

[`eventsalsa.dev/kit/speccheck`](https://pkg.go.dev/eventsalsa.dev/kit/speccheck) keeps `specs/` directories organized with explicit path allowlists and two strictness levels (`-level strict|loose`, defaulting to `strict`):

- **`-level strict` (default):** Enforces the canonical `specs/` allowlist (`specs/infra.md`, `specs/<ctx>/<ctx>.choreo`, `specs/<ctx>/<capability>.choreo`, `specs/<ctx>/scenarios/*.choreo`, `specs/journeys/*.choreo`, `specs/<ctx>/domain.md`, `specs/<ctx>/infra.md`, linked `specs/<ctx>/<capability>.md`, `specs/journeys/<journey>.md`), context parity with `.choreo` (with `actor`/`external` declared inside `context { ... }`), valid local links, zero `Open Decisions` headings, and zero non-living-spec headings (`SPEC006`).
- **`-level loose`:** Suited for active Event Storming workshops (`storming`), early prototypes, or `.choreo`-only repositories such as [`choreo/examples/with-event-sourcing`](https://github.com/eventsalsa/eventsalsa/tree/main/choreo/examples/with-event-sourcing/specs). Relaxes `.choreo` folder layout, per-context `domain.md` requirements, `Open Decisions`, and non-living-spec heading checks while keeping the Markdown allowlist and local link validity enforced.
- **Pass-through namespaces (`specs/_*/`):** Top-level underscore-prefixed directories directly under `specs/` (excluding bare `specs/_/`) are ignored as non-BC spec namespaces for add-on or auxiliary specifications (such as `specs/_openapi/` or `specs/_ux/`). Relative links from `domain.md` into those namespaces are still validated against broken targets and escaping symlinks.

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

`eventsalsa check-events` resolves git baselines directly via `git ls-tree` and `git cat-file --batch` without modifying your working tree. It also recursively resolves referenced intra-module Value Objects, `go.work` workspace sibling modules, local `replace` targets, generic type arguments, anonymous struct embedding, and custom marshalers across both filesystem and Git baselines (with zero network access and no `go list` calls). When `-against` is omitted, git comparison rules (`EVENT001`–`EVENT004`) are skipped while `EVENT005`–`EVENT006` still run. On zero violations with `-format json`, it prints `[]`.

To acknowledge a wire-compatible `MarshalJSON`, `UnmarshalJSON`, `MarshalText`, or `UnmarshalText` addition or removal, add `//eventcheck:ignore=custom-marshaler` on the method or type declaration (optional trailing rationale is allowed).

| Code | Rule | What it checks |
| :--- | :--- | :--- |
| `EVENT001` | `event-deleted-or-renamed` | Blocks deleting or renaming any baseline `(module, StructName, vN)` domain event struct. |
| `EVENT002` | `field-removed-or-renamed` | Blocks removing or renaming any persisted JSON wire key on an existing `(module, StructName, vN)` struct or referenced Value Object (`json:"-"` is ignored; `json:"-,"` preserves literal `"-"`). |
| `EVENT003` | `incompatible-field-type` | Blocks wire-incompatible Go type changes (narrowing ints, pointer removal, `[]byte` changes, toggling `json:",string"`, or adding/removing `MarshalJSON`/`MarshalText`) on existing `(module, StructName, vN)` fields or referenced Value Objects. |
| `EVENT004` | `committed-version-immutable` | Blocks mutating committed `vN` structs or referenced Value Objects (new fields, altered `omitempty`/`omitzero`, Go field renames, widening type edits like `int32 -> int64`, or adding/removing `UnmarshalJSON`/`UnmarshalText`) so you introduce `v(N+1)/<event>.go` instead. |
| `EVENT005` | `spec-parity` | Cross-checks `.choreo` `event <Name> v<N>` declarations against Go domain events and validates exact wire-field, type (including resolved cross-package scalar aliases/definitions; `string`/`text`, `int`/`int32`/`int64` where `.choreo` `int64` requires an exact `int64` Go field, `uint`/`uint32`/`uint64`, `float`/`float32`/`float64`, `bool`/`boolean`, `bytes`, `uuid`, `timestamp`/`datetime`/`time`, `any`/`json` matching maps, raw JSON, or composite struct VOs, slices `[]T` / `list<T>` / `array<T>`), and optionality (`*T` / `omitempty` / `omitzero` matching `T?` / `optional<T>` / `@optional` / `@nullable`) parity when `fields { ... }` is declared. |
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
