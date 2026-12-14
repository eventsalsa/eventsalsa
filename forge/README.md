# eventsalsa/forge

`eventsalsa.dev/forge` packages a slim universal base of Eventsalsa architectural rules and skills (`eventsalsa-domain`, `eventsalsa-cqrs`) paired with opt-in stack add-ons (`-addons`) and curated bundle packs (`-packs`) for Zed, Antigravity, Claude Code, Cursor, and shared `AGENTS.md`—alongside a pure-stdlib Go AST Clean Architecture verifier (`forge check-arch`) and a domain event compatibility linter (`forge check-events`).

## Installation

```bash
go install eventsalsa.dev/forge/cmd/forge@latest
```

## Quick Start

```bash
# Install the slim universal base (Clean Architecture + CQRS + Decider/spectest)
forge init -targets zed,antigravity,agents-md

# Opt into a curated stack pack (cqrs-postgres, event-sourcing, or ai-factory) + extra add-ons
forge init -targets zed,antigravity,agents-md -packs ai-factory -addons openapi-ogen

# Refresh installed targets & previously enabled packs/add-ons without overwriting custom prose
forge sync

# Inspect embedded targets, core skills, curated packs, and optional add-ons
forge list

# Enforce Clean Architecture boundaries (FORGE001-FORGE006)
forge check-arch -dir .

# Enforce domain event compatibility and .choreo spec parity (EVENT001-EVENT005)
forge check-events -dir .
forge check-events -dir . -against main
```

## Core Base & Curated Packs (`-packs` / `-addons`)

Base rules cover vertical slicing, Clean Architecture (`FORGE001`–`FORGE006`), immutable versioned public contracts and domain events, atomic write safety, presentation-only `query.Bus` reads (`cqrs/query`), `Decider[S, E]` / `spectest`, and error classification (`eventsalsa-domain`, `eventsalsa-cqrs`). Stack-specific nuances stay opt-in:

- **Curated Packs (`-packs`):**
  - `cqrs-postgres`: `postgres`, `testcontainers`
  - `event-sourcing`: `consumer`, `event-sourcing`, `postgres`, `testcontainers`, `watermill`
  - `ai-factory`: `choreo`, `consumer`, `encryption`, `event-sourcing`, `github-ci`, `postgres`, `proto-buf`, `testcontainers`, `watermill`
- **Individual Add-Ons (`-addons`):**
  - Components: `postgres`, `event-sourcing`, `consumer`, `watermill`, `encryption`, `choreo`
  - Ecosystem & CI: `proto-buf`, `openapi-ogen`, `testcontainers`, `go-arch-lint`, `github-ci`

## Enforced Architecture Rules

| Code | Rule | Check |
| :--- | :--- | :--- |
| `FORGE001` | `domain-purity` | `internal/<mod>/domain/**` imports only Go stdlib and local `domain/...` (`eventsalsa.dev/spectest` allowed in `*_test.go`) |
| `FORGE002` | `cross-module-boundary` | Cross-module imports across `internal/<mod>` are limited to `public/events/...` |
| `FORGE003` | `bootstrap-transport-separation` | `bootstrap/**` must not import `net/http` or `<module>/http/**` |
| `FORGE004` | `transport-encapsulation` | `http/**` and `grpc/**` must not import `internal/<mod>/domain/**` or `internal/<mod>/infra/**` |
| `FORGE005` | `choreo-isolation` | Production files must not import `eventsalsa.dev/choreo/**` |
| `FORGE006` | `persistence-isolation` | `internal/<mod>/infra/persistence/**` must not import sibling `projections`, `reactors`, `messaging`, or `subscribers` |

## Enforced Event Schema Rules (`forge check-events`)

| Code | Rule | Check |
| :--- | :--- | :--- |
| `EVENT001` | `event-deleted-or-renamed` | Blocks deleting or renaming any baseline `(module, StructName, vN)` domain event struct |
| `EVENT002` | `field-removed-or-renamed` | Blocks removing or renaming any persisted JSON wire key on an existing `(module, StructName, vN)` |
| `EVENT003` | `incompatible-field-type` | Blocks wire-incompatible field type or `json:",string"` changes on existing `(module, StructName, vN)` fields |
| `EVENT004` | `committed-version-immutable` | Blocks mutating committed `vN` structs (new fields, `omitempty`/`omitzero` changes, field renames) in favor of `v(N+1)/<event>.go` + upcaster |
| `EVENT005` | `spec-parity` | Cross-checks `.choreo` `event` declarations (`-specs`, auto-detecting `./specs` and `internal/*/*.choreo`) against Go structs, wire fields, types, and traits |
