---
name: eventsalsa-factory
addon: factory
summary: Architect-led workflow enforcing Step-1 spec negotiation, cohesive building, and clean-room Oracle verification
description: Run an architect-led multi-stage workflow for greenfield builds, spec changes, and feature eliminations—negotiating and locking .choreo specs first before cohesive implementation and clean-room Oracle verification.
---

# Architect-Led DDD Workflow (`eventsalsa-factory`)

Operational workflow for developing `eventsalsa` projects as a disciplined, spec-first pipeline rather than ad-hoc single-pass coding. Invoke this workflow explicitly when initiating a service or bounded context, modifying requirements or schemas, or retiring capabilities; routine maintenance and localized bugfixes follow `AGENTS.md` directly without multi-stage ceremony.

## Lifecycle Scope

Treat every workflow run uniformly as a **specification transition** relative to the repository baseline (`main`):

- **Greenfield:** Establish bounded contexts, actors, commands, events, policies, read models, published contracts, and core scenarios from business intent before initializing code or schemas.
- **Change / Evolution:** Update `.choreo` specs and numbered Domain Brief rules first, inspect `choreo diff` (between materialized base/head specs) to identify touched contexts, broken invariants, or required contract/event versions (`vN -> v(N+1)`), then propagate the locked delta downstream.
- **Elimination / Deprecation:** Reflect retired commands, policies, projections, or contracts in `.choreo` first and surface removed contracts via `choreo diff` (explicitly reviewing intentional retirements against `choreo check` policy and immutable event-history constraints) before removing handlers, routes, or adapters.

## Conceptual Roles & Sequential Gates

Assign distinct, isolated roles and advance sequentially across gates—never collapsing specification, implementation, and verification into one un-gated coding pass:

### 1. Spec Architect (Negotiate & Lock Specification First)
- **Inputs:** Stakeholder request or change brief, plus existing `specs/` and Domain Briefs.
- **Outputs:** Updated `.choreo` specifications (`choreo fmt -w`, `choreo lint -strict [-base <base-specs>]`), numbered Domain Brief rules, and on modifications/eliminations a spec-level `choreo diff -base <base-specs> -head <specs>` against a materialized baseline (`choreo diff` accepts both `.choreo` spec paths and compiled snapshot JSONs).
- **Gate 1 (Spec Freeze):** Complete and freeze specifications before creating or modifying `go.mod`, contracts, schemas, or application code. Present the `.choreo` model (or spec diff) for architect confirmation when working interactively before dispatching build work; in unattended execution, verify completeness and zero ambiguity against requirements before locking Step 1.

### 2. Builder (Domain, Public Contracts, Infra & Entrypoints)
- **Inputs:** Locked `.choreo` spec and Domain Brief delta (parallelizing builders across touched bounded contexts only when independent module scope warrants it).
- **Outputs:** Pure domain models (`Decider`, domain policies, exported sentinels, versioned event definitions) with 1:1 `spectest` unit coverage, immutable `*/public` contracts, infrastructure adapters, schema migrations, composition roots, delivery adapters (anchoring deterministic generated codecs, contract stubs, and transport servers with committed `//go:generate` directives), and entrypoint-aligned integration suites.
- **Gate 2 (Build & Static Integrity):** Deterministic code generation (`go generate ./...` where installed generators exist), unit tests (`go test -race -count=1 ./...`), integration suite compilation and execution (`-tags=integration` when configured), event schema compatibility (`eventsalsa check-events [-against main]`), architecture boundaries (`go-arch-lint check`), security/lint checks, and builds pass before verification begins.

### 3. Verifier & Clean-Room Oracle (`eventsalsa-oracle`)
- **Inputs:** For **Blind Acceptance Probes**, strictly `.choreo` specs, Domain Brief, and public surfaces (isolated from domain/infra internals); for **Semantic Fidelity**, the full diff, tests, migrations, and live trace (`CHOREO_TRACE_OUT`).
- **Outputs:** Passing conformance (`choreo verify`, and `choreo diff -base <base-trace> -head <head-trace>` when comparing against a materialized baseline) and a clean-room Oracle `PASS` verdict. Any `FAIL` cycles defects back to the Builder stage rather than waiving rules during verification.
