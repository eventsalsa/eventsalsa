---
name: eventsalsa-configure
description: Configure and bootstrap repository structure, tooling, .go-arch-lint.yml, add-on wiring, and a concise AGENTS.md Project Profile on Day-0 greenfield setup or Day-2 add-on additions before eventsalsa-sdd.
---

# Repository Configuration & Add-On Bootstrapping (`eventsalsa-configure`)

Re-entrant, idempotent Day-0/Day-2 workflow establishing repository structure, tooling pins, and add-on configuration before specification and implementation begin.

## Scope & Source of Truth

- **`eventsalsa-configure` owns** repository layout, `go.mod` `tool` pins, `.go-arch-lint.yml`, add-on starter config, the unmanaged `AGENTS.md` **Project Profile**, and minimal skeleton checks (runtime app env/secrets configuration lives in `eventsalsa-runtime-config`).
- **`eventsalsa-sdd` owns** `.choreo` / `domain.md` / `infra.md` specs, implementation, and clean-room Oracle verification.
- **`specs/**/infra.md` records non-default operational and topology choices** (persistence style, broker/DLQ wiring, pool budgets, opt-in partitioning, KMS scopes—see `eventsalsa-tactical` §3; omit untouched defaults and never mirror `migrations/`, `contracts/`, or `config/`). Link to it from `AGENTS.md` instead of copying topology choices into `AGENTS.md`.

## 1. Inspect First & Classify

Before asking questions or writing files, inspect `go.mod`, `.go-arch-lint.yml`, contract/Buf config, task runners (`Makefile`), `.github/workflows/`, `migrations/`, `cmd/`, `specs/`, `.eventsalsa` (installed style and add-ons), and any existing unmanaged **Project Profile** in `AGENTS.md`.

- **Day-0 (greenfield):** Core skeleton or tooling is missing.
- **Day-2 (delta):** Skeleton exists; a new add-on was added or environment tooling changed.

## 2. Ask Only Unresolved Choices

Never guess missing environment decisions or overwrite existing team choices. Pause and ask only for unresolved items:

- Repository layout and Go module path (single-service vs. `monorepo`).
- Migrations location (global vs. per-BC), runner, and schema isolation (default: distinct PostgreSQL schemas per bounded context; recommend `<bc>/infra/migrations` per `eventsalsa-schema-isolation`).
- Local dev environment (Compose / PostgreSQL / broker) and port constraints.
- Edge transport, structured logging, OpenTelemetry opt-in, and MCP server exposure.
- Codegen/migration `tool` pins relevant to baseline capabilities and active add-ons.
- Automation (`Makefile` and CI workflow checks matching the repository's host platform).
- **Project-specific verification gates** (live E2E suites, containerized broker stacks, integration build tags) that Oracle verification must run alongside baseline gates. Under `eventsalsa-testing-e2e`, ask whether the user wants **Venom**, **Bruno OpenCollection** (`opencollection.yml` + `bru run`), or both. Under `eventsalsa-dlq`, ask whether the user wants an optional dedicated `cmd/dlq` operator management CLI (`stats`, `list`, `redrive`, `resolve`, `discard`, `scrub`, `purge`).

## 3. Scaffold Minimal Skeleton or Day-2 Delta

- **Day-0 skeleton:** Create minimal package directories matching the chosen layout (keep `specs/` omitted or empty—never place placeholders like `specs/README.md` inside `specs/`, which fails `eventsalsa check-specs` in both strict and loose modes), `.go-arch-lint.yml` (`version: 3`, per `eventsalsa-boundaries`), minimal `cmd/` stub(s), and requested local dev / task runner / CI files. Ensure local task-runner and linter configurations share the exact same build-tag scope (such as integration build tags) as CI so tagged suites are never silently skipped locally. Defer business logic, events, and concrete SQL migrations to `eventsalsa-sdd`.
- **Stable tool pins:** Pin selected CLIs via `go.mod` `tool` directives strictly to stable releases (no `-rc`, `-alpha`, or `-beta` versions, including transitive dependencies); step back to the latest compatible stable release when `@latest` resolves to a pre-release.
- **Day-2 delta:** Apply only missing configuration for newly enabled add-ons (`fx`, `guided-review`, `monorepo`, `openapi-ogen`, `pr-workflows`, `storming`, `ux`) and leave existing config intact. As baseline `timba` capabilities, scaffold `infra/e2e/` + `testing/e2e/` and register the E2E command in the **Project Profile** verification gates per `eventsalsa-testing-e2e`, and scaffold the `cmd/dlq` operator management CLI entrypoint when confirmed per `eventsalsa-dlq`.

## 4. Maintain Unmanaged `AGENTS.md` Project Profile

Record a concise **Project Profile** outside `<!-- eventsalsa-kit:begin -->` / `<!-- eventsalsa-kit:end -->` so `eventsalsa upgrade` preserves it:

- Layout, module path(s), and migration/schema convention.
- Command shortcuts (task runner, codegen, migrations, local dev, `go-arch-lint`).
- **Project-specific verification gates** executed by Oracle verification alongside baseline gates.
- Active add-on wiring paths, edge/observability/MCP choices, and a link to `specs/infra.md` (and any `specs/<ctx>/infra.md`).

Keep the profile short; spawn a project-local skill only for recurring workflows that cannot fit concisely in `AGENTS.md`.

## 5. Skeleton Verification & Handoff

Run applicable baseline checks before handing off: `gofmt -l .`, `go vet ./...`, `go build ./...`, `go test -race -count=1 ./...`, `go-arch-lint check`, `buf lint` (when configured), and `eventsalsa check-specs -dir .` (when `specs/` exists). On greenfield or major tooling changes, run a quick mini-Oracle check confirming skeleton, boundaries, tool pins, CI, and Project Profile match confirmed choices. Hand off Day-0 repos to `eventsalsa-sdd`.
