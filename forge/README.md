# eventsalsa/forge

`eventsalsa.dev/forge` packages the official Eventsalsa AI Factory kit (architecture rules, workflow skills for Zed, Antigravity, Claude Code, Cursor, and shared `AGENTS.md`) alongside a pure-stdlib Go AST Clean Architecture verifier (`forge check-arch`).

## Installation

```bash
go install eventsalsa.dev/forge/cmd/forge@latest
```

## Quick Start

```bash
# Install rules and skills for Zed, Antigravity, and AGENTS.md
forge init -targets zed,antigravity,agents-md

# Refresh installed managed blocks without overwriting custom prose
forge sync

# Inspect embedded targets and skills
forge list

# Enforce Clean Architecture boundaries (FORGE001-FORGE006)
forge check-arch -dir .
```

## Enforced Architecture Rules

| Code | Rule | Check |
| :--- | :--- | :--- |
| `FORGE001` | `domain-purity` | `internal/<mod>/domain/**` imports only Go stdlib and local `domain/...` (`eventsalsa.dev/spectest` allowed in `*_test.go`) |
| `FORGE002` | `cross-module-boundary` | Cross-module imports across `internal/<mod>` are limited to `public/events/...` |
| `FORGE003` | `bootstrap-transport-separation` | `bootstrap/**` must not import `net/http` or `<module>/http/**` |
| `FORGE004` | `transport-encapsulation` | `http/**` and `grpc/**` must not import `internal/<mod>/domain/**` or `internal/<mod>/infra/**` |
| `FORGE005` | `choreo-isolation` | Production files must not import `eventsalsa.dev/choreo/**` |
| `FORGE006` | `persistence-isolation` | `internal/<mod>/infra/persistence/**` must not import sibling `projections`, `reactors`, `messaging`, or `subscribers` |
