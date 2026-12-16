---
name: eventsalsa-factory
addon: factory
summary: Architect-led AI Factory operational workflow enforcing Step-1 spec negotiation, role-isolated execution, and clean-room Oracle verification across greenfield builds and spec evolution
description: Run an architect-led AI Factory workflow for greenfield builds, spec changes, and feature eliminations—negotiating and locking .choreo specs first before dispatching isolated build and clean-room Oracle stages.
---

# Architect-Led DDD AI Factory (`eventsalsa-factory`)

Operational workflow for running `eventsalsa` projects as a disciplined, spec-first AI Factory rather than ad-hoc single-pass coding. Invoke this mode explicitly when initiating a service or bounded context, modifying requirements or schemas, or retiring capabilities; routine maintenance and localized bugfixes follow `AGENTS.md` directly without factory ceremony.

## Lifecycle Scope

Treat every factory run uniformly as a **specification transition** relative to the repository baseline (`main`):

- **Greenfield:** Establish bounded contexts, actors, commands, events, policies, read models, published contracts, and core scenarios from business intent before initializing code or schemas.
- **Change / Evolution:** Update `.choreo` specs and numbered Domain Brief rules first, inspect `choreo diff` (between materialized base/head specs) to identify touched contexts, broken invariants, or required contract/event versions (`vN -> v(N+1)`), then propagate the locked delta downstream.
- **Elimination / Deprecation:** Reflect retired commands, policies, projections, or contracts in `.choreo` first and surface removed contracts via `choreo diff` (explicitly reviewing intentional retirements against `choreo check` policy and immutable event-history constraints) before removing handlers, routes, or adapters.

## Conceptual Roles & Sequential Gates

Assign distinct, isolated roles and advance sequentially across gates—never collapsing specification, implementation, and verification into one un-gated coding pass:

### 1. Spec Architect (Negotiate & Lock Specification First)
- **Inputs:** Stakeholder request or change brief, plus existing `specs/` and Domain Briefs.
- **Outputs:** Updated `.choreo` specifications (`choreo fmt -w`, `choreo lint -strict [-base <base-specs>]`), numbered Domain Brief rules, and on modifications/eliminations a spec-level `choreo diff -base <base-specs> -head <specs>` against a materialized baseline.
- **Gate 1 (Spec Freeze):** Complete and freeze specifications before creating or modifying `go.mod`, contracts, schemas, or `domain/`/`infra/` code. Present the `.choreo` model (or spec diff) for architect confirmation when working interactively before dispatching build stages; in unattended execution, verify completeness and zero ambiguity against requirements before locking Step 1.

### 2. Domain Builders (Scoped per Touched Bounded Context)
- **Inputs:** Locked `.choreo` spec and Domain Brief delta alongside that context's `domain/`.
- **Outputs:** Pure domain models (`Decider`, domain policies, exported sentinels, versioned event definitions) and 1:1 `spectest` unit coverage for every added, changed, or retained brief rule.
- **Gate 2:** Unit suites (`go test -race -count=1 ./...`) and event schema compatibility (`forge check-events [-against main]`) pass before infrastructure wiring begins.

### 3. Integration & Contract Builders
- **Inputs:** Locked `.choreo` contracts/topologies and verified domain APIs.
- **Outputs:** Immutable public contracts, infrastructure adapters, schema migrations, composition root wiring, delivery edges, and architecture/security checks (`go-arch-lint check`, static linters, build).
- **Gate 3:** Static verification, architecture boundaries, contract linters, and build checks pass cleanly.

### 4. Integration Verifier & Clean-Room Oracle (`eventsalsa-oracle`)
- **Inputs:** For **Holdout Probes**, strictly `.choreo` specs, Domain Brief, and public surfaces (isolated from domain/infra internals); for **Semantic Fidelity**, the full diff, tests, migrations, and live trace (`CHOREO_TRACE_OUT`).
- **Outputs:** Passing conformance (`choreo verify`, and `choreo diff -base <base-trace> -head <head-trace>` when comparing against a materialized baseline) and a clean-room Oracle `PASS` verdict. Any `FAIL` cycles defects back to the relevant Builder role rather than waiving rules during verification.
