---
title: Forge (AI Kit)
description: Official Eventsalsa AI Factory rules, editor skills, and Go Clean Architecture checker via eventsalsa/forge.
---

AI coding assistants work much better when every project shares clear guardrails and consistent conventions instead of reinventing architecture on every prompt.

`eventsalsa/forge` gives both human teams and AI agents a turnkey toolkit for building event-sourced Go systems with `eventsalsa`:

- **Install authoritative rules & workflow skills in one command (`forge init` / `forge sync`):** Embedded guides for pure domain modeling, `spectest`, PostgreSQL projections and relayers, GDPR crypto-shredding, `.choreo` specifications, and Clean Architecture—installed cleanly into Zed (`.rules`), Antigravity (`.agents/`), Claude Code (`CLAUDE.md` + `.claude/skills/`), Cursor (`.cursor/rules/`), and shared `AGENTS.md`.
- **Keep your custom notes intact:** Shared markdown rule files use fenced markers (`<!-- eventsalsa-forge:begin -->` / `<!-- eventsalsa-forge:end -->`), so re-syncing updates only managed sections while preserving your team's own notes.
- **Check architecture boundaries mechanically (`forge check-arch`):** A pure-stdlib Go AST checker verifies that domain packages stay free of infrastructure, modules communicate strictly through `public/events`, bootstrap stays decoupled from HTTP, and `choreo` stays inside tests.

## How the AI Factory workflow works

Together, `.choreo` specs, `forge`, `spectest`, and `choreo verify` form a deterministic closed loop where AI accelerates coding while compilers and architectural gates catch drift early:

```mermaid
flowchart LR
    Spec["1. Author or update .choreo"] --> Lint["choreo fmt & choreo lint"]
    Lint --> Domain["2. Pure domain + spectest"]
    Domain --> Infra["3. Wire infra, http & bootstrap"]
    Infra --> Arch["forge check-arch"]
    Arch --> Live["4. Run integration tests"]
    Live --> Verify["choreo verify & choreo diff"]
```

1. **Design (`choreo fmt` + `choreo lint`):** Capture commands, events, rejections, contracts, projections, and scenarios in `.choreo`, checking cross-context coupling, frozen `v1` schemas, and PII encryption traits up front.
2. **Domain (`spectest`):** Implement pure Go state transitions and deciders under `internal/<module>/domain/` and verify invariants in microseconds without touching a database.
3. **Architecture gate (`forge check-arch`):** Wire PostgreSQL adapters (`store`, `snapshot`, `consumer`, `cqrs`) in `infra/` and thin handlers in `http/`, then run the AST checker (`FORGE001`–`FORGE006`) to confirm zero boundary violations.
4. **Live proof (`choreo verify` + `choreo diff`):** Export a runtime trace from integration tests via `CHOREO_TRACE_OUT` and verify that the running system matches the `.choreo` specification.

## Installation & commands

```bash
# Install the forge CLI (pure Go standard library, zero external dependencies)
go install eventsalsa.dev/forge/cmd/forge@latest

# Optional: import eventsalsa.dev/forge or eventsalsa.dev/forge/arch in Go tools/tests
go get eventsalsa.dev/forge
```

### Install & sync AI rules and skills

```bash
# Install into specific targets (agents-md, antigravity, claude, cursor, zed, or all)
forge init -targets zed,antigravity,agents-md

# Preview planned writes without modifying disk
forge init -dry-run

# Refresh previously installed targets after upgrading forge
forge sync

# Inspect all supported targets and embedded skills
forge list
```

## Embedded skills

| Skill | Focus |
| --- | --- |
| `eventsalsa-architecture` | Clean Architecture package layout, error classification in `bootstrap/`, and `FORGE001`–`FORGE006` rules |
| `eventsalsa-spec` | Authoring flexible `.choreo` layouts, `frozen` / `upcasts` evolution, `choreo fmt`, `lint`, and `verify` |
| `eventsalsa-domain` | Pure functional Go deciders (`Initial`, `Evolve`, `Decide`), sentinel errors, and `eventsalsa.dev/spectest` |
| `eventsalsa-postgres` | `store`, `eventmap-gen`, `snapshot`, `consumer` inline projections & relays, and `cqrs/persistence/postgres` |
| `eventsalsa-security` | `@pii` crypto-shredding, `encryption/envelope`, AWS/GCP KMS KEK wrappers, and HMAC `@blind_index` lookups |
| `eventsalsa-factory` | Step-by-step workflow connecting `.choreo`, `spectest`, `forge check-arch`, integration tests, and `choreo diff` |

## Architecture verification (`forge check-arch`)

Run `forge check-arch -dir .` locally or in CI (with `-format json` for machine-readable output):

| Code | Rule | What it checks |
| :--- | :--- | :--- |
| `FORGE001` | `domain-purity` | `internal/<mod>/domain/**` may import only Go standard library packages and local `domain/...` packages (`eventsalsa.dev/spectest` is allowed in `*_test.go`). |
| `FORGE002` | `cross-module-boundary` | Code inside `internal/<modA>` may import another module only through `internal/<modB>/public/events/...`. |
| `FORGE003` | `bootstrap-transport-separation` | `bootstrap/**` must not import `net/http` or top-level `http/**`. |
| `FORGE004` | `transport-encapsulation` | `http/**` and `grpc/**` handlers must not import `internal/<mod>/domain/**` or `internal/<mod>/infra/**`. |
| `FORGE005` | `choreo-isolation` | Production files outside `integration_test/` and `*_test.go` must not import `eventsalsa.dev/choreo/**`. |
| `FORGE006` | `persistence-isolation` | `internal/<mod>/infra/persistence/**` must not import sibling `projections`, `reactors`, `messaging`, or `subscribers`. |

You can also run the same checks directly from your Go test suite using [`eventsalsa.dev/forge/arch`](https://pkg.go.dev/eventsalsa.dev/forge/arch):

```go
violations, err := arch.CheckDir(".")
if err != nil {
	t.Fatal(err)
}
if len(violations) > 0 {
	t.Fatalf("architecture violations: %+v", violations)
}
```
