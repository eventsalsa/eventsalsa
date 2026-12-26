---
name: eventsalsa-configure
description: Configure and bootstrap repository structure, tooling, .go-arch-lint.yml, add-on wiring, and a concise AGENTS.md Project Profile on Day-0 greenfield setup or Day-2 add-on additions before eventsalsa-spec-workflow.
---

# Repository Configuration & Add-On Bootstrapping (`eventsalsa-configure`)

Re-entrant, idempotent workflow for setting up repository structure, tooling, and add-on configuration before domain specification and feature implementation begin. Re-invoke it whenever the repository adopts a new add-on or changes environment tooling.

## Scope & Boundaries

- **`eventsalsa-configure` owns** repository structure, tooling pins, `.go-arch-lint.yml`, add-on starter configuration, the unmanaged `AGENTS.md` Project Profile, and minimal skeleton verification.
- **`eventsalsa-spec-workflow` owns** `.choreo` / `domain.md` / `infra.md` specification freeze, domain and infrastructure implementation, and full clean-room Oracle verification.
- **`specs/**/infra.md` remains the single source of truth** for runtime and architecture choices (persistence style, broker routing, pools, DLQs, partitioning, KMS). Link to it from `AGENTS.md` instead of copying runtime decisions into `AGENTS.md`.

## 1. Inspect Current State & Active Add-Ons

Before asking questions or modifying files, inspect what already exists in the repository:

- `go.mod` (module path, Go version, existing `tool` directives, workspace layout if multi-module)
- `.go-arch-lint.yml` (existing component boundaries and layout conventions)
- Buf configuration (if `proto-buf` is used or already configured)
- `Makefile` or task runner files and `.github/workflows/` CI definitions
- `migrations/` and `cmd/` entrypoints
- `specs/` (whether a `specs/` bundle and `specs/infra.md` already exist)
- `AGENTS.md` — both the active add-ons marker (`<!-- eventsalsa-kit-addons: ... -->`) and any existing unmanaged **Project Profile** notes outside `<!-- eventsalsa-kit:begin -->` / `<!-- eventsalsa-kit:end -->`

Classify the run as either:

- **Day-0 (greenfield):** Core repository skeleton or tooling files are missing.
- **Day-2 (delta / add-on bootstrap):** Base skeleton already exists, and a new add-on was added (e.g., via `eventsalsa init -addons <new>`) or an environment/tooling choice changed.

## 2. Ask Only Missing or Ambiguous Choices

Do not guess missing environment decisions or overwrite existing team choices. Ask the user **only** for unresolved items relevant to the current Day-0 or Day-2 delta, such as:

- **Repository layout:** Single-service vs. monorepo (`eventsalsa-monorepo`), root `go.mod` vs. service-scoped module directory.
- **Migrations & schema isolation:** Global `migrations/` vs. per-BC migrations, migration runner (e.g., `goose`, `golang-migrate`), defaulting to **distinct PostgreSQL schemas per bounded context (recommended)**.
- **Local dev environment:** Whether to scaffold a local development setup with Docker Compose (PostgreSQL and any selected broker/dependency).
- **Edge, transport, observability & MCP:** HTTP/gRPC stack (if known), structured logging (`slog` vs. wrapper), OpenTelemetry opt-in, and whether to expose an MCP server surface.
- **Codegen & tool pins:** Which generators to pin via `go.mod` `tool` directives for the active add-ons and persistence style.
- **Automation & CI:** Whether to scaffold a `Makefile` and/or `.github/workflows/ci.yml` (when `github-ci` is enabled).
- **Project-specific verification gates:** Any repository-specific verification commands (e.g., live E2E suites, containerized broker stacks, integration build tags) that Oracle verification should execute alongside baseline gates.
- **Existing overrides:** On Day-2 runs, confirm only the new add-on's configuration gaps—leave already-configured components untouched.

When running interactively and a required decision is missing, pause and ask before scaffolding.

## 3. Scaffold Day-0 Skeleton or Day-2 Add-On Delta

Apply only the minimal files needed to satisfy the confirmed choices and active add-ons:

### Day-0 Greenfield Skeleton

- **Canonical directories:** Create minimal empty package structure matching the chosen layout (`internal/<ctx>/{domain,public,infra}/` or the `monorepo` layout), `contracts/` by default for cross-surface schemas (`.proto`, OpenAPI) when contract add-ons are active, migrations directory matching the chosen global or per-BC layout, and minimal runnable `cmd/` stub(s) (leave `specs/` omitted or empty until `eventsalsa-spec-workflow`—do not place non-spec files such as `specs/README.md` inside `specs/`, because `eventsalsa check-specs` enforces a `specs/` allowlist in both strict and loose modes). Defer business logic, domain events, and concrete SQL migrations to `eventsalsa-spec-workflow`.
- **Architecture boundaries:** Create `.go-arch-lint.yml` (`version: 3`) reflecting the chosen folder layout and test exclusions (`_test\.go$`) per `eventsalsa-boundaries`.
- **Module tool pins:** Pin selected codegen/migration CLIs via Go `tool` directives in `go.mod` (see `eventsalsa-event-sourcing`, `eventsalsa-proto-buf`, and `eventsalsa-openapi-ogen` for module paths). Verify pinned `go.mod` `tool` directives resolve strictly to stable releases (no `-rc`, `-alpha`, or `-beta` versions, including transitive dependencies), stepping back to the latest compatible stable release if `@latest` pulls a pre-release.
- **Optional local dev, task runner & CI:** Create a minimal Docker Compose file for local development, `Makefile`, and/or `.github/workflows/ci.yml` when requested (following `eventsalsa-github-ci` when active).

### Day-2 Add-On Delta Checklist

Re-run this skill after `eventsalsa init -addons <new>` (or `-packs recommended`) and apply only the missing delta for newly active add-ons (deferring detailed rules to each add-on's own `SKILL.md`):

| Add-on | Minimal Configuration Delta |
| :--- | :--- |
| `proto-buf` | Buf config / Buf generator config under `contracts/` (default), `go.mod` `tool` pins for `buf` and `protoc-gen-go`, `gosec -exclude-generated` note |
| `openapi-ogen` | OpenAPI contracts under `contracts/` (default), `go.mod` `tool` pin for `ogen`, `//go:generate` target package |
| `github-ci` | `.github/workflows/ci.yml` (SHA-pinned actions, least privilege, lint/test/arch/spec/event/security gates) |
| `fx` | Composition-root module package location and test override convention |
| `monorepo` | Top-level directory tree (`specs/`, `services/backend/`, `contracts/`, etc.) and `--project-path` / `working-directory` conventions |
| `pr-workflows` | PR template/checklist reference for `choreo diff` and `choreo check -diff` |
| `storming` | Discovery workspace convention (`event_storming/`) separate from locked `specs/` |
| `ux` | Optional `specs/_ux/` (or `clients/<client>/`) directory convention for `DESIGN.md` and `ux.md` |

Preserve all existing configuration outside the newly added delta.

## 4. Update the Unmanaged `AGENTS.md` Project Profile

Maintain a concise **Project Profile** section **outside** the managed `<!-- eventsalsa-kit:begin -->` / `<!-- eventsalsa-kit:end -->` block in `AGENTS.md` so `eventsalsa sync` preserves it safely:

- Repository layout, module path(s), and migrations/schema convention (global vs. per-BC, distinct schemas per BC)
- Active command shortcuts (`Makefile` targets, `go generate`, migration runner, Docker Compose local dev, `go-arch-lint` invocation)
- Project-specific verification gates (e.g., live E2E suites, containerized broker stacks, integration build tags) executed by Oracle verification alongside baseline gates
- Active add-on wiring paths (`contracts/`, CI workflow path, Buf config path) and chosen edge/observability/MCP basics
- Link to `specs/infra.md` (and any `specs/<ctx>/infra.md`) as the single source of truth for runtime and architecture choices

Keep this profile short (repository and tooling mechanics only). **Spawn a project-local skill sparingly**—only when the project genuinely has a recurring custom workflow that cannot fit cleanly in a few lines of `AGENTS.md`.

## 5. Mini-Oracle Skeleton Verification & Handoff

Before handing off to `eventsalsa-spec-workflow`, run the baseline checks applicable to the current skeleton:

1. `test -z "$(gofmt -l .)"` and `go vet ./...`
2. `go build ./...`
3. `go test -race -count=1 ./...`
4. `go-arch-lint check` (when `.go-arch-lint.yml` is configured)
5. `buf lint` (when `proto-buf` is active and Buf config exists)
6. `eventsalsa check-specs -dir .` (when `specs/` exists; use `-level loose` only if specs are still in discovery)

For greenfield repositories or significant Day-2 tooling changes, optionally run a fast, small-scope **mini-Oracle** check confirming the empty/minimal skeleton, `.go-arch-lint.yml`, tool pins, CI config, and `AGENTS.md` Project Profile match the confirmed choices without duplicating `specs/infra.md`.

Once the skeleton gate passes:

- **Day-0:** Hand off to `eventsalsa-spec-workflow` to negotiate and freeze `.choreo`, `domain.md`, and optional `infra.md` before implementing business logic.
- **Day-2:** Return to normal development or `eventsalsa-spec-workflow` for the next specification transition.
