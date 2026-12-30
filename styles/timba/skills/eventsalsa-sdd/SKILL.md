---
name: eventsalsa-sdd
description: Run the thin architect-led spec-driven development pipeline (Gate 1 Spec Freeze, Gate 2 fresh delegated Builder, Gate 3 mandatory clean-room Oracles) for greenfield builds, spec changes, and retirements.
---

# Spec-Driven Development (`eventsalsa-sdd`)

Architect-led pipeline for initiating services or bounded contexts, evolving specifications/schemas, and retiring capabilities. Routine localized bugfixes and maintenance follow `AGENTS.md` directly. Run `eventsalsa-configure` first for Day-0/Day-2 tooling setup.

## Thin Orchestrator Rule

When subagent delegation is available, **the Spec Architect is a thin orchestrator owning `specs/` and gate transitions only**. Do **not** load implementation skills or write application code inside the Spec Architect session—delegate Gate 2 to a **fresh Builder subagent** and Gate 3 to **two fresh read-only Oracle subagents** per round. When delegation is unavailable, pause to hand off each gate into a fresh session.

## Lifecycle Scope

Treat every run as a **specification transition** relative to the baseline (e.g., `main`):

- **Greenfield:** Establish contexts, actors, commands, events, policies, projections, contracts, and scenarios in `.choreo`, numbered present-tense rules in `domain.md`, and optional `infra.md` overrides before writing code or schemas.
- **Change / Evolution:** Update `.choreo`, `domain.md`, and optional `infra.md` first; inspect baseline `choreo diff` to identify touched contexts, broken invariants, and required version bumps (`vN -> v(N+1)`) before implementation.
- **Elimination / Deprecation:** Retire declarations in `.choreo`, prune `domain.md`/`infra.md`, and review removed contracts via `choreo diff`/`choreo check` alongside immutable event-history constraints before deleting code.

## Sequential Gates

### Gate 1 — Spec Freeze (Spec Architect)
- Author and validate the full spec delta: `choreo fmt -w ./specs`, `choreo lint -strict [-base <base-specs>] ./specs`, `eventsalsa check-specs -dir .`, and spec-level `choreo diff` on changes/retirements.
- Rewrite touched `specs/**/*.md` to minimal present-tense current state before freezing—prune rejected alternatives, removed-symbol history, deferred/out-of-scope sections, language internals in `domain.md`, untouched `timba` defaults, root-vs-BC `infra.md` duplication, agent/test-runner instructions, and anything already canonically owned by `.choreo`, `migrations/`, `contracts/`, `delivery/`, or `config/` (strict `check-specs` rejects disallowed non-living headings via `SPEC002`/`SPEC006`).
- Resolve **all open decisions** before locking Gate 1—never dispatch Builder work while ambiguity remains.
- When working interactively, present the `.choreo` model/diff and non-default `infra.md` choices for confirmation, explicitly stating that after approval Gate 2 runs in a fresh delegated Builder session followed by mandatory Gate 3 clean-room Oracles.

### Gate 2 — Implementation & Static/Live Integrity (Fresh Builder)
- Spawn a **fresh Builder subagent for every specification transition** (never reuse an earlier release's Builder across transitions). Pass the locked `specs/` closure and explicitly require:
  1. **Checkpoint 1 — Contracts, Domain & `spectest`:** Immutable `*/public` contracts, versioned events, sentinels, pure `Decider`s/policies, and 1:1 `spectest` coverage passing before persistence/transport work.
  2. **Checkpoint 2 — Persistence, Migrations & Codegen:** Storage adapters, SQL migrations, committed `//go:generate` directives (`go generate ./...` clean), and `eventsalsa check-events [-against main]` passing before wiring entrypoints.
  3. **Checkpoint 3 — CQRS, Messaging, Delivery, `bootstrap` & Live Verification:** Wire buses, policies, projections, messaging, delivery edges, and runnable `cmd/` entrypoints; instrument test-only `eventsalsa-choreo-trace` around real production adapters, run live integration tests following `eventsalsa-testing` with `CHOREO_TRACE_OUT`, verify `choreo verify` and `choreo diff -base ./specs -head <trace>` (`+0 / -0 / ~0`, plus baseline diff on evolutions), execute all `AGENTS.md` **Project Profile** verification gates, and pass `gofmt`, `go vet`, `go test -race`, `go-arch-lint`, and configured lint/security checks.

### Gate 3 — Mandatory Clean-Room Verification (`eventsalsa-oracle`)
- **Gate 3 is mandatory before reporting completion—never ask the user whether they want an Oracle pass.**
- Spawn two fresh, isolated read-only subagents per round instructed to read `.agents/skills/eventsalsa-oracle/SKILL.md`:
  - **Session A:** Blind Acceptance Probes (isolated from `<ctx>/domain` and `<ctx>/infra`).
  - **Session B:** Symbolic Gates, Spec Closure & Clean-Room Semantic Fidelity.
- Both Session A and Session B must return **`PASS`**. On any **`FAIL`**, return verbatim findings to the Builder, re-verify Gate 2, and spawn fresh Oracle sessions for the next round (never reusing a prior round's Oracle context). Escalate to the user if blocked after repeated rounds.

## Completion Contract

Never declare a spec-driven task complete until Gate 1, Gate 2, and Gate 3 all clear. Include a concise **Gate 3 Verification Summary** in the final handoff:

- **Rounds executed** (and defects fixed between rounds).
- **Session A verdict** (`PASS`/`FAIL`) with key black-box probes exercised.
- **Session B verdict** (`PASS`/`FAIL`) with `choreo verify` and `choreo diff` (`+N / -N / ~N`) results.
