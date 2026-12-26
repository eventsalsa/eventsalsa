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
# Example (Linux amd64 — replace version and OS/arch as needed; use `shasum -a 256 -c -` on macOS)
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

### Install from Source

Requires Go `1.27.4+`:

```bash
go install eventsalsa.dev/kit/cmd/eventsalsa@latest
```

## Quick Start

```bash
# Install the universal AGENTS.md + .agents/skills/ baseline (rules + 13 baseline skills)
eventsalsa init

# Optionally add Claude Code compatibility symlinks (CLAUDE.md -> AGENTS.md, .claude/skills/* -> ../../.agents/skills/*)
eventsalsa init -targets claude

# Opt into the recommended pack (github-ci, proto-buf) + extra standalone add-ons
eventsalsa init -packs recommended -addons openapi-ogen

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

Base rules establish Clean Architecture, bounded-context isolation, tactical CQRS (`command.Bus` vs `query.Bus`), single-aggregate transactions, immutable versioned contracts/events, Event-Sourced vs. State-Based selection criteria, and deterministic `//go:generate` reproducibility. Always installed alongside `AGENTS.md`, **13 focused baseline skills** under `.agents/skills/` cover Day-0/Day-2 repo & add-on configuration (`eventsalsa-configure`), tactical DDD (`eventsalsa-tactical`), CQRS pipelines (`eventsalsa-cqrs`), `.go-arch-lint.yml` + anti-stacking file cohesion (`eventsalsa-boundaries`), cohesive refactoring & subpackage placement (`eventsalsa-refactoring`), Event-Sourced persistence/consumers/`testcontainers-go` (`eventsalsa-event-sourcing`), State-Based PostgreSQL CQRS/`testcontainers-go` (`eventsalsa-state-based`), Watermill relays/outboxes/encryption/workers (`eventsalsa-watermill`), `.choreo` specs & `specs/` hygiene (`eventsalsa-choreo`), test-only `choreo/trace` wiring (`eventsalsa-choreo-trace`), envelope encryption (`eventsalsa-encryption`), Gate-1 spec workflow (`eventsalsa-spec-workflow`), and clean-room Oracle verification (`eventsalsa-oracle`). Optional ecosystem integrations live in **8 opt-in add-ons** or **`-packs recommended` (2 add-ons)**:

- **Curated Pack (`-packs recommended`, 2):** `github-ci`, `proto-buf`
- **Individual Add-Ons (`-addons`, 7):**
  - **Recommended (`recommended`, 2):** `github-ci`, `proto-buf`
  - **Standalone (outside `recommended`, 6):** `fx`, `monorepo`, `openapi-ogen`, `pr-workflows`, `storming`, `ux`

```text
$ eventsalsa list
Baseline: AGENTS.md, .agents/skills/ (always installed)
Targets:  claude (optional compatibility symlinks)
Rules:   eventsalsa (Clean Architecture, CQRS & event schema invariants)
Skills (13):
  - eventsalsa-boundaries    .go-arch-lint.yml (v3) dependency boundaries across any layout and generic file cohesion rules preventing taxonomy-based stacking inside Go packages.
  - eventsalsa-choreo        .choreo specification grammar, context-scoped specs/ bundle layout (<ctx>/<ctx>.choreo, domain.md, optional infra.md, scenarios, journeys), choreo CLI (fmt/lint/verify/diff/check), and eventsalsa check-specs/check-events gates.
  - eventsalsa-choreo-trace  Test-only eventsalsa.dev/choreo/trace instrumentation for Event-Sourced and State-Based flows, projections (WrapInlineProjection and RecordProjectionUpdate), reactors, relays, ACLs, external calls, and CHOREO_TRACE_OUT export.
  - eventsalsa-configure     Configure and bootstrap repository structure, tooling, .go-arch-lint.yml, add-on wiring, and a concise AGENTS.md Project Profile on Day-0 greenfield setup or Day-2 add-on additions before eventsalsa-spec-workflow.
  - eventsalsa-cqrs          Write/read bus separation (command.Bus vs. query.Bus), concrete type matching, middleware ordering, rejection classification, causation propagation, versioned public contracts, and ACLs.
  - eventsalsa-encryption    Implement subject-scoped erasable crypto-shredding, rotatable envelope encryption, stateless encryption in transit (SealedPayload, envelope.Seal/Open), eventmap-gen -custom field codecs, encrypted snapshots, and HMAC blind indexes cleanly.
  - eventsalsa-event-sourcing Event-Sourced persistence with eventsalsa/store, migrate-gen, eventmap-gen, snapshot, cqrspostgres (InTx/InReadTx, inline projections, batch EventCodec), async consumer (Projector/Reactor, DLQs), PgBouncer/pools, and testcontainers-go.
  - eventsalsa-oracle        Run independent verification passes (symbolic gates, Spec Closure -> spectest traceability, blind acceptance tests, clean-room semantic fidelity, and whole-system infra.md drift audits) isolated from implementation builders.
  - eventsalsa-refactoring   Refactor stacked or bloated Go files and misplaced <ctx>/infra/ subpackages into cohesive single-concept files and canonical subpackages on touched code.
  - eventsalsa-spec-workflow Run an architect-led multi-stage workflow for greenfield builds, spec changes, and feature eliminations—negotiating and locking .choreo, domain.md, and optional infra.md specs first before cohesive implementation and clean-room Oracle verification.
  - eventsalsa-state-based   State-Based PostgreSQL CQRS with persistence.StateRepository[S], persistence.NewAdapter + pgx.BeginFunc, WHERE version = $N OCC, explicit read-only tx, PgBouncer/pool sizing, and testcontainers-go.
  - eventsalsa-tactical      Tactical DDD concepts (Bounded Context, Aggregate, Command, Event, Policy, Read Model, Contract, ACL, External), functional Decider[S, E], exported sentinels, spectest, and Event-Sourced vs. State-Based selection.
  - eventsalsa-watermill     Implement cross-context contracts, BYTEA SQL outboxes (outbox_messages / outbox_offsets), TxReactor command outboxes, envelope-encrypted queued messages, router/DLQ middleware ordering, causation propagation, and runnable cmd/ worker entrypoints with Watermill.
Packs (1, opt-in via -packs):
  - recommended              Opinionated CI and Protobuf contracts add-ons [github-ci, proto-buf]
Add-ons (8, opt-in via -addons):
  - fx                       Compose Eventsalsa composition root modules with Uber fx while keeping delivery endpoints separate and runtime bindings overridable in integration tests.
  - github-ci                Configure least-privilege GitHub Actions workflows automating lint, tests, architecture/event gates, and security scans.
  - monorepo                 Structure monolith-first monorepos (specs/, services/backend/, contracts/, clients/, infra/, testing/) with scoped shared kernels, independent manifest releases, and trunk-based hotfixes.
  - openapi-ogen             Build contract-first REST handlers via ogen delegating to CQRS command/query boundaries without domain/infra coupling.
  - pr-workflows             Fit eventsalsa choreography verification, diffs, and graph screenshots cleanly into standard pull request workflows.
  - proto-buf                Wire Protobuf public contracts safely across commands, queries, HTTP/protojson, and Watermill integration events.
  - storming                 Guide domain experts and stakeholders from ideas to validated .choreo specs and living domain.md specifications.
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
| `EVENT006` | `encryption-codec-parity` | Verifies `@encrypt(erasable \| rotatable [, by: <field>])` fields match `eventmap-gen -custom` directives and generated `CustomCodecs` fields (confirmed State-Based contexts importing `eventsalsa.dev/cqrs/persistence` without `store`/`cqrspostgres` auto-skip; pass `-skip-encryption-parity` only for custom non-eventsalsa persistence) |

## Enforced `specs/` Bundle Rules (`eventsalsa check-specs`)

`eventsalsa check-specs` supports `-level strict` (default) and `-level loose`:

- **`strict` (default):** Enforces the allowlisted `specs/` layout (`specs/infra.md`, `specs/<ctx>/<ctx>.choreo`, `specs/<ctx>/<capability>.choreo`, `specs/<ctx>/scenarios/*.choreo`, `specs/journeys/*.choreo`, `specs/<ctx>/domain.md`, `specs/<ctx>/infra.md`, linked `specs/<ctx>/<capability>.md`, `specs/journeys/<journey>.md`), context symmetry with `.choreo` `context` declarations (with `actor` and `external` scoped inside `context { ... }`), valid local links, and zero `Open Decisions` headings.
- **`loose`:** Relaxes `.choreo` folder layout, per-context `domain.md` requirements, and `Open Decisions` checks for Event Storming discovery, prototypes, and `.choreo`-only repositories while still enforcing the Markdown allowlist and local link validity.

| Code | Rule | Check |
| :--- | :--- | :--- |
| `SPEC001` | `disallowed-spec-path` | Rejects Markdown files outside the `specs/` allowlist (both levels) and `.choreo` files outside the canonical tree (`strict`) |
| `SPEC002` | `open-decisions-present` | Rejects any committed `Open Decisions` heading in `specs/**/*.md` before build handoff (`strict`) |
| `SPEC003` | `broken-or-orphan-markdown` | Rejects broken relative Markdown links (both levels), unlinked `<ctx>/<capability>.md` splits (`strict`), and `journeys/*.md` without matching `.choreo` (`strict`) |
| `SPEC004` | `context-spec-mismatch` | Enforces 1:1 parity between `.choreo` `context` declarations and `specs/<ctx>/{<ctx>.choreo,domain.md}` directories (`strict`) |
