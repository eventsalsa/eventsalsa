---
name: eventsalsa-spec-workflow
description: Run an architect-led multi-stage workflow for greenfield builds, spec changes, and feature eliminations—negotiating and locking .choreo, domain.md, and optional infra.md specs first before cohesive implementation and clean-room Oracle verification.
---

# Architect-Led DDD Workflow (`eventsalsa-spec-workflow`)

Operational workflow for developing `eventsalsa` projects as a disciplined, spec-first pipeline rather than ad-hoc single-pass coding. Invoke this workflow explicitly when initiating a service or bounded context, modifying requirements or schemas, or retiring capabilities; routine maintenance and localized bugfixes follow `AGENTS.md` directly without multi-stage ceremony. For Day-0 repository/tooling setup and Day-2 add-on bootstrapping, run `eventsalsa-configure` first so specs and implementation build on a verified skeleton.

## Lifecycle Scope

Treat every workflow run uniformly as a **specification transition** relative to the repository baseline (e.g., `main`):

- **Greenfield:** Establish bounded contexts, actors, commands, events, policies, read models, published contracts, and core scenarios in `.choreo` alongside present-tense numbered rules in `domain.md` (and optional `infra.md` overrides when deviating from stack defaults) before initializing code or schemas.
- **Change / Evolution:** Treat the stakeholder prompt as an ephemeral change delta and update `.choreo` specs, living `domain.md` rules, and optional `infra.md` overrides first; inspect `choreo diff` (between materialized base/head specs) to identify touched contexts, broken invariants, or required contract/event versions (`vN -> v(N+1)`), then propagate the locked delta downstream.
- **Elimination / Deprecation:** Reflect retired commands, policies, projections, or contracts in `.choreo`, prune stale rules from `domain.md` / `infra.md`, and surface removed contracts via `choreo diff` (explicitly reviewing intentional retirements against `choreo check` policy and immutable event-history constraints) before removing handlers, routes, or adapters.

## Conceptual Roles & Sequential Gates

Assign distinct, isolated roles and advance sequentially across gates—never collapsing specification, implementation, and verification into one un-gated coding pass:

### 1. Spec Architect (Negotiate & Lock Specification First)
- **Inputs:** Stakeholder change prompt, plus existing `specs/` (`.choreo`, `domain.md`, and any `infra.md` files).
- **Outputs:** Updated `.choreo` specifications (`choreo fmt -w`, `choreo lint -strict [-base <base-specs>] <specs>`), present-tense living `domain.md` specifications (`specs/<ctx>/domain.md`, optional linked `specs/<ctx>/<capability>.md` splits and `specs/journeys/<journey>.md`, written with plain Markdown numbered lists and free of PR changelogs, Go/SQL dumps, or open decisions), optional `specs/infra.md` / `specs/<ctx>/infra.md` files solely where overriding runtime defaults or pinning concrete operational parameters, validated via `eventsalsa check-specs -dir .`, and on modifications/eliminations a spec-level `choreo diff -base <base-specs> -head <specs>` against a materialized baseline (`choreo diff` accepts both `.choreo` spec paths and compiled snapshot JSONs).
- **Gate 1 (Spec Freeze & Zero Open Decisions):** Resolve all open decisions before locking Gate 1—never dispatch Builder work while unresolved ambiguity or open decisions remain in the prompt or spec. Complete and freeze `.choreo`, `domain.md`, and any `infra.md` (passing `choreo lint -strict` and `eventsalsa check-specs -dir .`) before creating or modifying `go.mod`, contracts, schemas, or application code. Present the `.choreo` model (or spec diff) and any non-default `infra.md` choices for architect confirmation when working interactively; in unattended execution, verify completeness and zero open decisions against requirements before locking Gate 1.

### 2. Builder (Domain, Public Contracts, Infra & Entrypoints)
- **Inputs:** Locked `.choreo` spec, governing `domain.md` closure, and any applicable `infra.md` overrides (parallelizing builders across touched bounded contexts only when independent module scope warrants it).
- **Outputs:** Pure domain models (`Decider`, domain policies, exported sentinels, versioned event definitions) with 1:1 `spectest` unit coverage, immutable `*/public` contracts, infrastructure adapters honoring `infra.md` overrides (persistence style, broker routing, partitioning, pools, DLQs, KMS), schema migrations, composition roots, delivery adapters (anchoring deterministic generated codecs, contract stubs, and transport servers with committed `//go:generate` directives), and cohesive integration suites.
- **Incremental Checkpoints:** Build sequentially in three verified increments rather than one uninterrupted pass. Validating each layer in turn catches contract and structural mistakes while context is fresh instead of accumulating errors across a massive single-pass build:
  1. **Contracts + Domain + `spectest`:** Define immutable `*/public` contracts, versioned event definitions, exported sentinels, and pure domain models with 1:1 `spectest` coverage. Confirm pure-domain unit tests pass before touching persistence or transport.
  2. **Persistence + Migrations + Codegen:** Implement storage adapters, schema migrations, and deterministic `//go:generate` directives. Confirm `go generate ./...`, schema checks, and `eventsalsa check-events [-against main]` pass before wiring application handlers or entrypoints.
  3. **CQRS + Messaging + Delivery + `bootstrap` + Integration Tests + `choreo verify/diff`:** Wire handlers, policies, projections, messaging, delivery adapters, and composition roots, then run integration tests and `choreo verify` (plus `choreo diff` against a materialized baseline when applicable) to clear Gate 2 before handing off to Oracle.
- **Gate 2 (Build & Static Integrity):** Deterministic code generation (`go generate ./...` where installed generators exist), unit tests (`go test -race -count=1 ./...`), integration suite compilation and execution (`-tags=integration` when configured), specs bundle & event schema verification (`eventsalsa check-specs -dir .`, `eventsalsa check-events [-against main]`), architecture boundaries (`go-arch-lint check`), security/lint checks, and builds pass before verification begins.

### 3. Verifier & Clean-Room Oracle (`eventsalsa-oracle`)
- **Inputs:** For **Blind Acceptance Probes**, strictly the behavioral **Spec Closure** (touched `.choreo` specs and governing `domain.md` closure) plus public contracts/endpoints and wiring entrypoints—isolated from `<ctx>/domain` and `<ctx>/infra` internals; for **Semantic Fidelity & Coherence**, the full diff, governing Spec Closure (`.choreo`, `domain.md` closure, and all `specs/**/infra.md` files as a whole-system picture), tests, migrations, and live trace (`CHOREO_TRACE_OUT`).
- **Outputs:** Passing conformance (`choreo verify`, and `choreo diff -base <base-trace> -head <head-trace>` when comparing against a materialized baseline) and a clean-room Oracle `PASS` verdict. Any `FAIL` cycles defects back to the Builder stage rather than waiving rules during verification.
