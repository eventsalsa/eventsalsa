# eventsalsa/forge

`eventsalsa.dev/forge` packages the official Eventsalsa AI Factory kit (architecture rules, workflow skills, and optional add-on context packs for Zed, Antigravity, Claude Code, Cursor, and shared `AGENTS.md`) alongside a pure-stdlib Go AST Clean Architecture verifier (`forge check-arch`) and a buf-breaking style Go domain event linter (`forge check-events`).

## Installation

```bash
go install eventsalsa.dev/forge/cmd/forge@latest
```

## Quick Start

```bash
# Install core rules and skills for Zed, Antigravity, and AGENTS.md
forge init -targets zed,antigravity,agents-md

# Opt into optional stack add-on context packs (proto-buf, testcontainers, etc.)
forge init -targets zed,antigravity,agents-md -addons proto-buf,testcontainers,github-ci

# Refresh installed targets & previously enabled add-ons without overwriting custom prose
forge sync

# Inspect embedded targets, core skills, and optional add-on packs
forge list

# Enforce Clean Architecture & transactional boundaries (FORGE001-FORGE008)
forge check-arch -dir .

# Enforce domain event compatibility and .choreo spec parity (EVENT001-EVENT005)
forge check-events -dir .
forge check-events -dir . -against main
```

## Optional Add-On Context Packs (`-addons`)

Optional add-ons ship as **composable AI context/skill packs** rather than hardcoded scaffolding templates so your service always pulls current dependency versions and GitHub Action SHAs:

- `proto-buf`: Protobuf contracts (`protos/`, `buf lint`, `*pb` pointer discipline, `timestamppb` guards, `gosec -exclude-generated`).
- `openapi-ogen`: Contract-first REST handlers via `ogen` delegating to `cqrs/command` and `cqrs/query`.
- `testcontainers`: Shared `testcontainers-go` PostgreSQL harness, `MaxConns` pool sizing, and scenario-pure `CHOREO_TRACE_OUT` traces.
- `go-arch-lint`: Granular `.go-arch-lint.yml` component & vendor allowlist matrix complementing `forge check-arch`.
- `github-ci`: GitHub Actions CI & Security checks (`gofmt`, `golangci-lint`, `forge check-arch`, `forge check-events`, `choreo verify`/`diff`, `gosec`, `govulncheck`, dynamic SHA pinning).

## Enforced Architecture Rules

| Code | Rule | Check |
| :--- | :--- | :--- |
| `FORGE001` | `domain-purity` | `internal/<mod>/domain/**` imports only Go stdlib and local `domain/...` (`eventsalsa.dev/spectest` allowed in `*_test.go`) |
| `FORGE002` | `cross-module-boundary` | Cross-module imports across `internal/<mod>` are limited to `public/events/...` |
| `FORGE003` | `bootstrap-transport-separation` | `bootstrap/**` must not import `net/http` or `<module>/http/**` |
| `FORGE004` | `transport-encapsulation` | `http/**` and `grpc/**` must not import `internal/<mod>/domain/**` or `internal/<mod>/infra/**` |
| `FORGE005` | `choreo-isolation` | Production files must not import `eventsalsa.dev/choreo/**` |
| `FORGE006` | `persistence-isolation` | `internal/<mod>/infra/persistence/**` must not import sibling `projections`, `reactors`, `messaging`, or `subscribers` |
| `FORGE007` | `subscriber-tx-boundary` | `internal/<mod>/infra/subscribers/**` (non-test) must not import `infra/persistence`, `infra/projections`, `infra/reactors`, `store`, `consumer`, `pgx`, or `database/sql` |
| `FORGE008` | `reactor-event-boundary` | `internal/<mod>/infra/reactors/**` (non-test) must not import `infra/projections`, `pgx`, or `database/sql` |

## Enforced Event Schema Rules (`forge check-events`)

| Code | Rule | Check |
| :--- | :--- | :--- |
| `EVENT001` | `event-deleted-or-renamed` | Blocks deleting or renaming any baseline `(module, StructName, vN)` domain event struct |
| `EVENT002` | `field-removed-or-renamed` | Blocks removing or renaming any persisted JSON wire key on an existing `(module, StructName, vN)` |
| `EVENT003` | `incompatible-field-type` | Blocks wire-incompatible field type or `json:",string"` changes on existing `(module, StructName, vN)` fields |
| `EVENT004` | `committed-version-immutable` | Blocks mutating committed `vN` structs (new fields, `omitempty`/`omitzero` changes, field renames) in favor of `v(N+1)/<event>.go` + upcaster |
| `EVENT005` | `spec-parity` | Cross-checks `.choreo` `event` declarations (`-specs`, auto-detecting `./specs` and `internal/*/*.choreo`) against Go structs, wire fields, types, and traits |
