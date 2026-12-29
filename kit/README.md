# eventsalsa/kit

`eventsalsa.dev/kit` installs a universal `AGENTS.md` + `.agents/skills/` baseline separating tactical DDD/CQRS definitions from runtime implementation interpretations (with optional `-targets claude` compatibility symlinks, opt-in stack `-addons`, and curated `-packs`) alongside a `specs/` bundle linter (`eventsalsa check-specs`) and a layout-agnostic domain event compatibility & `.choreo` spec parity linter (`eventsalsa check-events`).

## Installation

### Prebuilt Release Binaries

Download prebuilt static binaries and Debian packages from [GitHub Releases](https://github.com/eventsalsa/eventsalsa/releases) under `kit/v*` tags:

| OS / Package | Architecture | Asset |
| :--- | :--- | :--- |
| Linux | `amd64` / `arm64` | `eventsalsa_<version>_linux_amd64.tar.gz`, `eventsalsa_<version>_linux_arm64.tar.gz` |
| Debian / Ubuntu (`.deb`) | `amd64` / `arm64` | `eventsalsa_<version>_linux_amd64.deb`, `eventsalsa_<version>_linux_arm64.deb` |
| macOS (`darwin`) | Apple Silicon (`arm64`) / Intel (`amd64`) | `eventsalsa_<version>_darwin_arm64.tar.gz`, `eventsalsa_<version>_darwin_amd64.tar.gz` |
| Windows | `amd64` / `arm64` | `eventsalsa_<version>_windows_amd64.zip`, `eventsalsa_<version>_windows_arm64.zip` |

Verify the archive against the release `checksums.txt`, extract the binary (`eventsalsa` or `eventsalsa.exe`), ensure it is executable on Linux/macOS, and move it onto your `PATH`:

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

### Install from Source

Requires Go `1.27.4+`:

```bash
go install eventsalsa.dev/kit/cmd/eventsalsa@latest
```

## Quick Start

```bash
# Install the universal AGENTS.md + .agents/skills/ baseline (rules + 15 baseline skills + references/)
eventsalsa init

# Optionally add Claude Code compatibility symlinks (CLAUDE.md -> AGENTS.md, .claude/skills/* -> ../../.agents/skills/*)
eventsalsa init -targets claude

# Opt into the recommended pack (7 core production add-ons) + extra standalone add-ons
eventsalsa init -packs recommended -addons openapi-ogen

# Or install the full stack (all 12 add-ons) with Claude Code symlinks
eventsalsa init -addons all -targets claude

# Refresh installed baseline, symlinks, and previously enabled packs/add-ons without overwriting custom prose
eventsalsa sync

# Inspect compatibility targets, baseline skills, curated pack, and optional add-ons
eventsalsa list

# Enforce Clean Architecture boundaries using go-arch-lint across any folder layout
go-arch-lint check

# Enforce specs/ bundle structure and Markdown hygiene (strict default, or loose for prototypes)
eventsalsa check-specs -dir .
eventsalsa check-specs -dir . -level loose

# Enforce domain event compatibility, .choreo spec parity, and encryption codec parity (EVENT001-EVENT006)
eventsalsa check-events -dir .
eventsalsa check-events -dir . -against main
eventsalsa check-events -dir . -against main -discovery eventmap-gen
```

## Baseline & Recommended Pack (`-packs` / `-addons`)

Base rules separate **Tactical Definition** (`.choreo` + `domain.md`) from **Implementation Interpretations** (Go boundaries, runtime config, CQRS, persistence, query building, messaging, encryption, testing, test tracing, and opt-in add-ons), enforcing universal invariants including single-aggregate commands, explicit transactions, fail-loud strictness (no deceptive fallbacks), edge trust boundaries, and schema ownership in migrations. Always installed alongside `AGENTS.md`, **15 focused baseline skills** under `.agents/skills/` pair pure architectural guardrails in `SKILL.md` with optional offline idiomatic examples under `references/`:

- **Tactical Definition (1):** `eventsalsa-tactical` (+ `references/choreo-grammar.md`)
- **Implementation Interpretations (10):** `eventsalsa-boundaries` (+ `references/go-arch-lint.md`), `eventsalsa-runtime-config` (+ `references/env-config.md`, `references/caarlos0-env.md`), `eventsalsa-cqrs` (+ `references/cqrs.md`), `eventsalsa-event-sourcing` (+ `references/event-sourcing.md`), `eventsalsa-state-based` (+ `references/state-based.md`), `eventsalsa-query-builder` (+ `references/squirrel.md`), `eventsalsa-messaging` (+ `references/watermill.md`), `eventsalsa-encryption` (+ `references/encryption.md`), `eventsalsa-testing`, `eventsalsa-choreo-trace` (+ `references/choreo-trace.md`)
- **Delivery & Maintenance Lifecycle (4):** `eventsalsa-configure`, `eventsalsa-sdd`, `eventsalsa-oracle`, `eventsalsa-refactoring`

Optional ecosystem integrations live in **12 opt-in add-ons** or **`-packs recommended` (7 add-ons)**:

- **Curated Pack (`-packs recommended`, 7):** `dlq`, `fx`, `github-ci`, `pr-workflows`, `proto-buf`, `schema-isolation`, `testing-e2e`
- **Individual Add-Ons (`-addons`, 12):**
  - **Recommended (`recommended`, 7):** `dlq` (+ `references/dlq.md`), `fx`, `github-ci`, `pr-workflows`, `proto-buf` (+ `references/proto-buf.md`), `schema-isolation` (+ `references/pg-roles.md`), `testing-e2e` (+ `references/venom.md`, `references/opencollection.md`)
  - **Standalone (outside `recommended`, 5):** `guided-review` (+ `references/cli-review.md`), `monorepo`, `openapi-ogen`, `storming`, `ux`

```text
$ eventsalsa list
Baseline: AGENTS.md, .agents/skills/ (always installed)
Targets:  claude (optional compatibility symlinks)
Rules:   eventsalsa (Tactical definition, implementation interpretation & verification invariants)
Skills (15):
  - eventsalsa-boundaries    Interpret bounded-context isolation into layout-neutral .go-arch-lint.yml rules, canonical <ctx>/infra subpackages, one-concept-per-file cohesion, and runnable cmd/ entrypoints.
  - eventsalsa-choreo-trace  Instrument test-only eventsalsa.dev/choreo/trace decorators around real production adapters and export CHOREO_TRACE_OUT from integration flows.
  - eventsalsa-configure     Configure and bootstrap repository structure, tooling, .go-arch-lint.yml, add-on wiring, and a concise AGENTS.md Project Profile on Day-0 greenfield setup or Day-2 add-on additions before eventsalsa-sdd.
  - eventsalsa-cqrs          Interpret commands, events, policies, queries, rejections, causation, ACLs, and versioned public contracts in Go using pure Decider models, spectest, command.Bus, and query.Bus.
  - eventsalsa-encryption    Interpret @encrypt(erasable|rotatable [, by: <field>]) annotations into subject-scoped crypto-shredding, rotatable DEKs, encrypted snapshots, HMAC blind indexes, and stateless transit sealing.
  - eventsalsa-event-sourcing Interpret aggregates, versioned events, projections, and reactors as append-only Event-Sourced streams using eventsalsa/store, snapshot, cqrs/persistence/postgres, and consumer.
  - eventsalsa-messaging     Interpret cross-context contracts, transactional outboxes, broker-routed policies, durable dead-lettering, causal metadata, and supervised async workers cleanly.
  - eventsalsa-oracle        Run independent two-session clean-room verification (symbolic gates, Spec Closure traceability, blind acceptance probes, semantic fidelity, and whole-system infra.md drift audits) isolated from builders.
  - eventsalsa-query-builder Interpret complex or dynamic SQL queries safely on both read-side query.Bus handlers and write-side State-Based repositories using parameterized query builders (Squirrel recommended).
  - eventsalsa-refactoring   Refactor stacked or bloated Go files and misplaced <ctx>/infra subpackages incrementally into cohesive single-concept files and canonical subpackages on touched code.
  - eventsalsa-runtime-config Load, validate, and isolate typed runtime application configuration from environment variables with fail-fast startup errors and redacted secrets.
  - eventsalsa-sdd           Run the thin architect-led spec-driven development pipeline (Gate 1 Spec Freeze, Gate 2 fresh delegated Builder, Gate 3 mandatory clean-room Oracles) for greenfield builds, spec changes, and retirements.
  - eventsalsa-state-based   Interpret aggregates as relational PostgreSQL state using eventsalsa.dev/cqrs/persistence, explicit pgx transactions, version-checked OCC, read-only queries, and transactional outboxes.
  - eventsalsa-tactical      Define bounded contexts, aggregates, commands, events, policies, projections, contracts, actors, external systems, scenarios, and living specs in .choreo and domain.md, and verify them with choreo and eventsalsa CLI gates.
  - eventsalsa-testing       Structure test tiers, flat real-PostgreSQL integration suites, business-purpose naming, and entrypoint prefixes across unit, integration, and E2E tests.
Packs (1, opt-in via -packs):
  - recommended              Opinionated production service add-ons (DI, Protobuf, schema isolation, DLQ, E2E, CI, PR workflows) [dlq, fx, github-ci, pr-workflows, proto-buf, schema-isolation, testing-e2e]
Add-ons (12, opt-in via -addons):
  - dlq                      Operate a decoupled PostgreSQL dead-letter queue (eventsalsa.dev/dlq) with migration-owned hot and partitioned archive tables, non-dropping capture, two-phase Redrive vs. atomic RedriveTx, subject payload scrubbing, zero-payload-leak telemetry, and an optional operator CLI.
  - fx                       Compose eventsalsa bootstrap modules with Uber fx while keeping delivery separate and runtime seams overridable in integration tests.
  - github-ci                Configure least-privilege GitHub Actions workflows automating lint, tests, architecture/spec/event gates, security scans, and single-workflow releases.
  - guided-review            Guide reviewers locally through single PRs and stacked PR chains using non-destructive worktrees, filtered diffs, choreography context, sandbox-aware MCP fallbacks, and optional confirmed review posting.
  - monorepo                 Structure monolith-first monorepos with scoped shared kernels, independent manifest releases, and trunk-based hotfixes.
  - openapi-ogen             Interpret REST actor/external edges as contract-first ogen handlers delegating cleanly to CQRS buses with fail-closed auth and opaque 4xx responses.
  - pr-workflows             Fit eventsalsa choreography verification, diffs, and graph screenshots cleanly into standard pull request workflows without git bloat.
  - proto-buf                Interpret versioned public commands, queries, and integration events as Protobuf contracts generated reproducibly with Buf.
  - schema-isolation         Enforce bounded-context PostgreSQL schema isolation using LOGIN NOINHERIT CQRS base roles, transaction-scoped SET LOCAL ROLE, app_migrator ownership, colocated infra tables, and per-BC worker pools.
  - storming                 Guide domain experts and stakeholders from ideas to validated .choreo specs and living domain.md specifications inside event_storming/.
  - testing-e2e              Validate running API and worker binaries black-box against real PostgreSQL and broker instances with ephemeral cold-start isolation, bounded eventual-consistency polling, and zero test bypasses.
  - ux                       Organize optional client visual design systems (DESIGN.md) and behavioral UX specs (ux.md) cleanly under specs/_ux/ (or clients/<client>/) without coupling to backend domain.md or infra.md.
```

## Enforced Event Schema Rules (`eventsalsa check-events`)

`eventsalsa check-events` supports `-discovery auto` (default) and `-discovery eventmap-gen`:

- **`auto` (default):** Unions sniffed `eventmap-gen` targets (`//go:generate ... eventmap-gen -input ...` directives and `// Code generated by eventmap-gen` codec imports) with `**/domain/events` directories (retaining un-migrated `domain/events` in mixed repositories), falling back to non-`public` `**/events` only when neither exists.
- **`eventmap-gen`:** Uses strictly sniffed `eventmap-gen` directives and generated codec imports with zero folder-name guessing (returns zero events cleanly when no `eventmap-gen` targets exist).

| Code | Rule | Check |
| :--- | :--- | :--- |
| `EVENT001` | `event-deleted-or-renamed` | Blocks deleting or renaming any baseline `(module, StructName, vN)` domain event struct |
| `EVENT002` | `field-removed-or-renamed` | Blocks removing or renaming any persisted JSON wire key on an existing `(module, StructName, vN)` |
| `EVENT003` | `incompatible-field-type` | Blocks wire-incompatible field type or `json:",string"` changes on existing `(module, StructName, vN)` fields |
| `EVENT004` | `committed-version-immutable` | Blocks mutating committed `vN` structs (new fields, `omitempty`/`omitzero` changes, field renames) in favor of `v(N+1)/<event>.go` + upcaster |
| `EVENT005` | `spec-parity` | Cross-checks `.choreo` `event` declarations (`-specs`, auto-detecting `.choreo` specs under `-dir`) against Go structs, wire fields, types, and optionality |
| `EVENT006` | `encryption-codec-parity` | Verifies `@encrypt(erasable \| rotatable [, by: <field>])` fields match `eventmap-gen -custom` directives and generated `CustomCodecs` fields (applies deterministically only to contexts using `eventmap-gen`; verify confidentiality across all persistence styles at runtime via canary checks) |

## Enforced `specs/` Bundle Rules (`eventsalsa check-specs`)

`eventsalsa check-specs` supports `-level strict` (default) and `-level loose`:

- **`strict` (default):** Enforces the allowlisted `specs/` layout (`specs/infra.md`, `specs/<ctx>/<ctx>.choreo`, `specs/<ctx>/<capability>.choreo`, `specs/<ctx>/scenarios/*.choreo`, `specs/journeys/*.choreo`, `specs/<ctx>/domain.md`, `specs/<ctx>/infra.md`, linked `specs/<ctx>/<capability>.md`, `specs/journeys/<journey>.md`), context symmetry with `.choreo` `context` declarations (with `actor` and `external` scoped inside `context { ... }`), valid local links, zero `Open Decisions` headings, and zero non-living-spec headings (`SPEC006`).
- **`loose`:** Relaxes `.choreo` folder layout, per-context `domain.md` requirements, `Open Decisions`, and non-living-spec heading checks for Event Storming discovery, prototypes, and `.choreo`-only repositories while still enforcing the Markdown allowlist and local link validity.

| Code | Rule | Check |
| :--- | :--- | :--- |
| `SPEC001` | `disallowed-spec-path` | Rejects Markdown files outside the `specs/` allowlist (both levels) and `.choreo` files outside the canonical tree (`strict`) |
| `SPEC002` | `open-decisions-present` | Rejects any committed `Open Decisions` heading in `specs/**/*.md` before build handoff (`strict`) |
| `SPEC003` | `broken-or-orphan-markdown` | Rejects broken relative Markdown links (both levels), unlinked `<ctx>/<capability>.md` splits (`strict`), and `journeys/*.md` without matching `.choreo` (`strict`) |
| `SPEC004` | `context-spec-mismatch` | Enforces 1:1 parity between `.choreo` `context` declarations and `specs/<ctx>/{<ctx>.choreo,domain.md}` directories (`strict`) |
| `SPEC006` | `non-living-spec-heading` | Rejects non-living-spec headings (`Out of Scope`, `Non-Goals`, `Deferred`, `Future Work`, `Rejected Decisions`/`Alternatives`, `Alternatives Considered`, `Decision Log`, `Changelog`, `Revision History`, `Migration Notes`, `Session Notes`, `Agent Notes`) in `specs/**/*.md` (`strict`) |
