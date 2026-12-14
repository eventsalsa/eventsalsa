---
title: Forge (AI Kit)
description: Official Eventsalsa AI Factory rules, editor skills, optional context add-ons, and Go Clean Architecture checker via eventsalsa/forge.
---

AI coding assistants work much better when every project shares clear guardrails and consistent conventions instead of reinventing architecture on every prompt.

`eventsalsa/forge` gives both human teams and AI agents a concise, stack-agnostic base for Go services—plus opt-in add-ons and curated bundle packs as your stack grows:

- **Slim universal base (`forge init`):** Installs lightweight architectural rules (`FORGE001`–`FORGE006`, CQRS separation with presentation-only `query.Bus`, atomic write boundaries) plus 2 core skills (`eventsalsa-domain`, `eventsalsa-cqrs`) cleanly into Zed (`.rules`), Antigravity (`.agents/`), Claude Code (`CLAUDE.md` + `.claude/skills/`), Cursor (`.cursor/rules/`), and shared `AGENTS.md`.
- **Opt-in add-ons & curated packs (`-packs` / `-addons`):** Enable only the component and ecosystem guides your service actually uses—via individual add-ons (`postgres`, `event-sourcing`, `consumer`, `watermill`, `encryption`, `choreo`, `proto-buf`, `openapi-ogen`, `testcontainers`, `go-arch-lint`, `github-ci`) or single-flag bundle packs (`cqrs-postgres`, `event-sourcing`, `ai-factory`).
- **Keep your custom notes intact:** Shared markdown rule files use fenced markers (`<!-- eventsalsa-forge:begin -->` / `<!-- eventsalsa-forge:end -->`), so `forge sync` updates only managed sections while preserving your team's own notes.
- **Check architecture boundaries mechanically (`forge check-arch`):** A pure-stdlib Go AST checker verifies that domain packages stay free of infrastructure, modules communicate strictly through `public/events`, bootstrap stays decoupled from HTTP, and `choreo` stays inside tests.
- **Lint domain event evolution & spec parity (`forge check-events`):** A `buf breaking`-style Go AST checker guards committed `v1`/`vN` domain event structs against breaking deletions, field removals, wire-type changes, and in-place mutations (`EVENT001`–`EVENT004`) while verifying parity with `.choreo` event schemas (`EVENT005`).

## How the AI Factory workflow works

When opting into the `ai-factory` pack (or enabling the `choreo` + `event-sourcing` add-ons), `.choreo` specs, `forge`, `spectest`, and `choreo verify` form a closed loop where AI accelerates coding while compilers and architectural gates catch drift early:

```mermaid
flowchart LR
    Spec["1. Author or update .choreo"] --> Lint["choreo fmt & choreo lint"]
    Lint --> Domain["2. Pure domain + spectest"]
    Domain --> Infra["3. Wire infra, http & bootstrap"]
    Infra --> Arch["forge check-arch & check-events"]
    Arch --> Live["4. Run integration tests"]
    Live --> Verify["choreo verify & choreo diff"]
```

1. **Design (`choreo fmt` + `choreo lint`):** Capture actors, commands, events, rejections, contracts, projections, reactors, and scenarios across structured `.choreo` specs before writing application code.
2. **Domain (`spectest`):** Implement pure functional `Decider`s (`Initial`, `Evolve`, `Decide`) under `internal/<module>/domain/` and verify invariants in microseconds without touching a database.
3. **Architecture & event gates (`forge check-arch` + `forge check-events`):** Wire PostgreSQL adapters (`store`, `snapshot`, `consumer`, `cqrs`) and thin edge handlers within single atomic write boundaries, then run the AST checkers (`FORGE001`–`FORGE006` and `EVENT001`–`EVENT005`) to confirm zero dependency or event-schema violations.
4. **Live proof (`choreo verify` + `choreo diff`):** Export a runtime trace from scenario integration tests via `CHOREO_TRACE_OUT` (keeping replay/upcast edge tests untraced) and verify the running system matches the `.choreo` specification.

## Installation & commands

```bash
# Install the forge CLI (pure Go standard library, zero external dependencies)
go install eventsalsa.dev/forge/cmd/forge@latest

# Optional: import eventsalsa.dev/forge, arch, or eventcheck in Go tools/tests
go get eventsalsa.dev/forge
```

### Install & sync AI rules, skills, packs, and add-ons

```bash
# Install only the slim universal base (all supported AI tools, or specific -targets)
forge init -targets zed,antigravity,agents-md

# Enable a curated pack (cqrs-postgres, event-sourcing, or ai-factory) plus extra add-ons
forge init -targets zed,antigravity,agents-md -packs event-sourcing -addons proto-buf

# Preview planned writes without modifying disk
forge init -dry-run

# Refresh previously installed targets and active packs/add-ons after upgrading forge
forge sync

# Clear active optional add-ons cleanly (keeps custom user skills untouched)
forge sync -addons none

# Inspect supported targets, core skills, curated packs, and optional add-ons
forge list
```

## Core embedded base

Always installed across projects, keeping every rule stack-agnostic and concise:

| Artifact | Focus |
| --- | --- |
| `rules/eventsalsa.md` | Vertical slicing, single-responsibility modularity, `FORGE001`–`FORGE006`, immutable versioned public contracts & domain events, presentation-only `query.Bus`, atomic write boundaries (Tx safety), and baseline verification gates |
| `eventsalsa-domain` | Pure functional `Decider[S, E]` (`Initial`, `Evolve`, `Decide`), empty-event no-ops, plain sentinel rejections/policies, immutable versioned domain events (`events/vN`), and deterministic `spectest` |
| `eventsalsa-cqrs` | Strict write/read split (`command.Bus` vs `query.Execute[R]`), `WithErrorClassifier` vs `RetryMiddleware` ordering, passthrough defaults, `Observability` causation, and versioned public contracts across commands/queries/events |

## Curated packs (`-packs`) and opt-in add-ons (`-addons`)

Instead of forcing every project to carry Event Sourcing, Watermill, KMS, and `.choreo` rules unconditionally—or hardcoding brittle boilerplate—`forge` groups component and ecosystem rules into focused opt-in add-ons and single-flag bundle packs:

### Curated Packs (`-packs`)

| Pack ID | Included Add-Ons | Target Stack |
| --- | --- | --- |
| `cqrs-postgres` | `postgres`, `testcontainers` | Relational CQRS on PostgreSQL (`cqrs/persistence/postgres` + integration harness) |
| `event-sourcing` | `consumer`, `event-sourcing`, `postgres`, `testcontainers`, `watermill` | Schema-isolated Event Sourcing (`store`/`snapshot`), async consumers, and Watermill relays |
| `ai-factory` | `choreo`, `consumer`, `encryption`, `event-sourcing`, `github-ci`, `postgres`, `proto-buf`, `testcontainers`, `watermill` | Full spec-driven DDD AI Factory workflow with `.choreo`, Protobuf contracts, crypto-shredding, and CI gates |

### Component & Ecosystem Add-Ons (`-addons`)

| Add-On ID | Focus |
| --- | --- |
| `postgres` | `cqrs/persistence/postgres` narrow vs wide `pgx.Tx` ownership, inline `postgres.Projection`s, pre-`InTx` `Encode` timing, PgBouncer modes |
| `event-sourcing` | `store` OCC & `global_position` partitioning, directory-versioned `events/vN` + `eventmap-gen`, self-contained domain events, `check-events`, and `snapshot` safeguards |
| `consumer` | Projectors (`WithStartFromBeginning`) vs `Reactor`s (`WithStartFromHead`, `WaitReady`), `WithFailurePolicy`, DLQs, pool sizing, PgBouncer leases |
| `watermill` | Outbox-free `consumer.Reactor` relays vs `watermill-sql/v4` `TxFromPgx` outboxes, shared `Router` DLQ filtering, `ContextWithEventCausation` vs `cqrs.WithObservability` |
| `encryption` | Envelope DEKs (`defer session.Close()`), AAD scope, pre-upcast `pe.EventVersion` decryption, keyed HMAC blind indexes, KMS, and `DestroyKeys`/`RotateKey` |
| `choreo` | 4-step `.choreo` loop, context-scoped multi-file spec layout (`actors.choreo`, `<context>/`, `<context>/scenarios/`, `journeys/`), strict `actor` / `projection` / `reactor` modeling (`CHOREO004`, `CHOREO101`–`CHOREO104`), and test-only `trace` traps |
| `proto-buf` | `.proto` pointers (`*pb.Msg`), `timestamppb` nil guards, `protojson`, `buf lint`, `gosec -exclude-generated` |
| `openapi-ogen` | Thin OpenAPI + `ogen` handlers under `http/` delegating to `command.Bus.Dispatch` & `query.Execute[R]` |
| `testcontainers` | `//go:build integration`, `TestMain` PostgreSQL lifecycle, `pgxpool` sizing headroom, scenario purity |
| `go-arch-lint` | Granular `.go-arch-lint.yml` module & vendor matrix complementing `forge check-arch` |
| `github-ci` | GitHub Actions CI & Security gates (`gofmt`, `golangci-lint`, `check-arch`, `check-events`, `choreo verify`/`diff`, `gosec`, `govulncheck`, SHA pinning) |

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
