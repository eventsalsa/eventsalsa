---
title: Forge (AI Kit)
description: Official Eventsalsa AI Factory rules, editor skills, optional context add-ons, and Go Clean Architecture checker via eventsalsa/forge.
---

AI coding assistants work much better when every project shares clear guardrails and consistent conventions instead of reinventing architecture on every prompt.

`eventsalsa/forge` gives both human teams and AI agents a turnkey toolkit for building event-sourced Go systems with `eventsalsa`:

- **Install authoritative rules & workflow skills in one command (`forge init` / `forge sync`):** Embedded guides for pure domain modeling (`v1`/`v2` event directories, anti-stacking single-responsibility files), `spectest`, PostgreSQL projections and relayers, GDPR crypto-shredding, `.choreo` specifications, and Clean Architecture—installed cleanly into Zed (`.rules`), Antigravity (`.agents/`), Claude Code (`CLAUDE.md` + `.claude/skills/`), Cursor (`.cursor/rules/`), and shared `AGENTS.md`.
- **Enable optional context add-ons (`-addons`):** Pull in opt-in guides for `proto-buf`, `openapi-ogen`, `testcontainers`, `go-arch-lint`, and `github-ci` as AI Context/Skill Packs rather than stale hardcoded project templates.
- **Keep your custom notes intact:** Shared markdown rule files use fenced markers (`<!-- eventsalsa-forge:begin -->` / `<!-- eventsalsa-forge:end -->`), so re-syncing updates only managed sections while preserving your team's own notes.
- **Check architecture boundaries mechanically (`forge check-arch`):** A pure-stdlib Go AST checker verifies that domain packages stay free of infrastructure, modules communicate strictly through `public/events`, bootstrap stays decoupled from HTTP, and `choreo` stays inside tests.
- **Lint domain event evolution & spec parity (`forge check-events`):** A `buf breaking`-style Go AST checker guards committed `v1`/`vN` domain event structs against breaking deletions, field removals, wire-type changes, and in-place mutations (`EVENT001`–`EVENT004`) while verifying parity with `.choreo` event schemas (`EVENT005`).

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
2. **Domain (`spectest`):** Implement pure Go state transitions and deciders under `internal/<module>/domain/` (with `events/v1/`, `v2/`, and focused single-command files) and verify invariants in microseconds without touching a database.
3. **Architecture & event gates (`forge check-arch` + `forge check-events`):** Wire SQL-free `infra/subscribers/` and event-derived `infra/reactors/` alongside PostgreSQL `persistence/`/`projections/` adapters and thin handlers in `http/`, then run the AST checkers (`FORGE001`–`FORGE008` and `EVENT001`–`EVENT005`) to confirm zero transactional-boundary or event-schema violations.
4. **Live & replay proof (`choreo verify` + `choreo diff`):** Export a runtime trace from scenario integration tests via `CHOREO_TRACE_OUT`, verify the running system matches the `.choreo` specification, and keep clean `v1 -> vN` replay / projection rebuilds proven in untraced tests.

## Installation & commands

```bash
# Install the forge CLI (pure Go standard library, zero external dependencies)
go install eventsalsa.dev/forge/cmd/forge@latest

# Optional: import eventsalsa.dev/forge, arch, or eventcheck in Go tools/tests
go get eventsalsa.dev/forge
```

### Install & sync AI rules, skills, and add-ons

```bash
# Install core rules into specific targets (agents-md, antigravity, claude, cursor, zed, or all)
forge init -targets zed,antigravity,agents-md

# Opt into specific stack add-on context packs
forge init -targets zed,antigravity,agents-md -addons proto-buf,testcontainers,github-ci

# Preview planned writes without modifying disk
forge init -dry-run

# Refresh previously installed targets and active add-ons after upgrading forge
forge sync

# Clear active optional add-ons cleanly (keeps custom user skills untouched)
forge sync -addons none

# Inspect all supported targets, core skills, and optional add-on packs
forge list
```

## Core embedded skills

| Skill | Focus |
| --- | --- |
| `eventsalsa-architecture` | Clean Architecture layout, single-responsibility file granularity, bus error classification, and `FORGE001`–`FORGE008` |
| `eventsalsa-spec` | Authoring flexible `.choreo` layouts, `frozen` / `upcasts` evolution, `choreo fmt`, `lint`, and `verify` |
| `eventsalsa-domain` | Pure functional Go deciders (`Initial`, `Evolve`, `Decide`), directory-versioned `events/v{1,2}`, and `eventsalsa.dev/spectest` |
| `eventsalsa-postgres` | `store`, directory-versioned `eventmap-gen`, `upcast.go`, `SnapshotConfig.Upcasters`, `consumer`, and `cqrs/persistence/postgres` |
| `eventsalsa-security` | `@pii` crypto-shredding, versioned AAD decryption, KMS wrappers, and HMAC `@blind_index` lookups |
| `eventsalsa-factory` | Step-by-step workflow connecting `.choreo`, `spectest`, `forge check-arch`, integration tests, and `choreo diff` |

## Optional Add-On Context Packs (`-addons`)

Instead of bundling brittle boilerplate templates that hardcode third-party library versions or GitHub Action SHAs, `forge` ships optional tooling guidance as composable AI Context/Skill Packs. Agents learn your architectural invariants while resolving current package versions cleanly from your project:

| Add-On ID | Focus |
| --- | --- |
| `proto-buf` | `protos/` layout, `buf lint`, strict `*pb` pointer discipline (`copylocks`-free), `timestamppb` nil guards, and `gosec -exclude-generated` |
| `openapi-ogen` | Contract-first OpenAPI + `ogen` codegen delegating to thin CQRS handlers without domain/infra coupling |
| `testcontainers` | `testcontainers-go` PostgreSQL lifecycle in `TestMain`, `pgxpool` sizing for concurrent daemons, and scenario-pure `CHOREO_TRACE_OUT` traces |
| `go-arch-lint` | Deeper `.go-arch-lint.yml` component and vendor allowlist rules complementing `forge check-arch` |
| `github-ci` | GitHub Actions CI & Security workflows (`gofmt`, `golangci-lint`, `forge check-arch`, `forge check-events`, `choreo verify`/`diff`, `gosec`, `govulncheck`) |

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
| `FORGE007` | `subscriber-tx-boundary` | `internal/<mod>/infra/subscribers/**` (non-test) must not import `infra/persistence`, `infra/projections`, `infra/reactors`, `store`, `consumer`, `pgx`, or `database/sql`—inbound ACLs stay stateless translators into `command.Bus`. |
| `FORGE008` | `reactor-event-boundary` | `internal/<mod>/infra/reactors/**` (non-test) must not import `infra/projections`, `pgx`, or `database/sql`—relays and reactors derive strictly from settled `PersistedEvent` records. |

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

## Event schema verification (`forge check-events`)

`forge check-events` brings `buf breaking`-style schema protection to Go domain events (`internal/<module>/domain/events/v<N>/*.go` or a single `events/` directory) using `store/eventmap`'s exact versioning rules (`v<N>/` -> `vN`, flat `events/*.go` -> `v1`).

```bash
# Check .choreo spec parity only (EVENT005, auto-detects ./specs or internal/*/*.choreo)
forge check-events -dir .

# Compare working tree against a git branch, ref, tag, or baseline directory (EVENT001-EVENT005)
forge check-events -dir . -against .git#branch=main
forge check-events -dir . -against main
forge check-events -dir . -against HEAD~1 -format json
forge check-events -dir ./internal/ordering/domain/events -against /path/to/baseline/events -specs ./specs
```

`forge check-events` reads git baselines directly via `git ls-tree` and `git cat-file` without mutating your working tree. When `-against` is omitted, git-diff rules (`EVENT001`–`EVENT004`) are skipped while `.choreo` spec parity (`EVENT005`) still runs.

| Code | Rule | What it checks |
| :--- | :--- | :--- |
| `EVENT001` | `event-deleted-or-renamed` | Blocks deleting or renaming any baseline `(module, StructName, vN)` domain event struct. |
| `EVENT002` | `field-removed-or-renamed` | Blocks removing or renaming any persisted JSON wire key on an existing `(module, StructName, vN)` event. |
| `EVENT003` | `incompatible-field-type` | Blocks wire-incompatible Go type or `json:",string"` changes on existing `(module, StructName, vN)` fields. |
| `EVENT004` | `committed-version-immutable` | Blocks mutating committed `vN` structs (new fields, altered `omitempty`/`omitzero`, Go field renames, or compatible type edits) in favor of `v(N+1)/<event>.go` + an upcaster. |
| `EVENT005` | `spec-parity` | Cross-checks `.choreo` `event <Name> v<N>` blocks against Go domain events and validates strict wire-field, type (`string`, `int`, `int64`, `float64`, `bool`, `uuid`, `timestamp`, slices), and `optional`/`@pii`/`@blind_index` trait parity when `fields { ... }` is declared. |

You can also invoke the event linter directly from Go tests using [`eventsalsa.dev/forge/eventcheck`](https://pkg.go.dev/eventsalsa.dev/forge/eventcheck):

```go
violations, err := eventcheck.Check(eventcheck.Options{
	Dir:     ".",
	Against: "main",
})
if err != nil {
	t.Fatal(err)
}
if len(violations) > 0 {
	t.Fatalf("event schema violations: %+v", violations)
}
```
