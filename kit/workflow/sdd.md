---
name: eventsalsa-sdd
summary: Architect-led 3-gate spec-driven pipeline (Spec Freeze, fresh Builder, clean-room Oracles)
description: Run the thin architect-led spec-driven development pipeline (Gate 1 Spec Freeze, Gate 2 fresh delegated Builder, Gate 3 mandatory clean-room Oracles) for greenfield builds, spec changes, and retirements.
---

# Spec-Driven Development (`eventsalsa-sdd`)

Architect-led pipeline for initiating services or bounded contexts, evolving specifications/schemas, and retiring capabilities. Routine localized bugfixes and maintenance follow `AGENTS.md` directly. Run `eventsalsa-configure` first for Day-0/Day-2 tooling setup.

## Thin Orchestrator Rule

When subagent delegation is available, **the Spec Architect is a thin orchestrator owning `specs/` and gate transitions only**. Do **not** load implementation skills or write application code inside the Spec Architect session—delegate Gate 2 to a **fresh Builder subagent** and Gate 3 to **two fresh read-only Oracle subagents** per round. When delegation is unavailable, pause to hand off each gate into a fresh session.

## Precedence Rule

Active style hooks take precedence over add-on hooks (including checkpoint ordering). Layout add-ons may scope command execution paths for the repository layout. Project-specific gates live in the unmanaged `AGENTS.md` **Project Profile**.

## Lifecycle Scope

Treat every run as a **specification transition** relative to the baseline (e.g., `main`):

- **Greenfield:** Establish bounded contexts, actors, commands, events, policies, projections, contracts, and scenarios in `.choreo`, living rules in `domain.md`, optional `infra.md` overrides, and any Gate 1 external API contracts before writing code or schemas.
- **Change / Evolution:** Update `.choreo`, `domain.md`, optional `infra.md`, and any Gate 1 external API contracts first; inspect baseline `choreo diff` to identify touched contexts, broken invariants, and required version bumps (`vN -> v(N+1)`) before implementation.
- **Elimination / Deprecation:** Retire declarations in `.choreo`, prune `domain.md`/`infra.md`, and review removed contracts via `choreo diff`/`choreo check` alongside immutable event-history constraints before deleting code.

## Sequential Gates

### Gate 1 — Spec Freeze (Spec Architect)

- Resolve **all open decisions** before locking Gate 1—never dispatch Builder work while ambiguity remains.
- Validate the full spec delta (and any Gate 1 external API contracts contributed by enabled add-ons) before freezing.
- When working interactively, present the `.choreo` model/diff, non-default `infra.md` choices, and any frozen external API contracts for confirmation, explicitly stating that after approval Gate 2 runs in a fresh delegated Builder session followed by mandatory Gate 3 clean-room Oracles.

<!-- HOOK:gate1 -->

### Gate 2 — Implementation & Static/Live Integrity (Fresh Builder)

- Spawn a **fresh Builder subagent for every specification transition** (never reuse an earlier release's Builder across transitions). Pass the locked Gate 1 artifacts (`specs/` and any frozen external API contracts).
- **Locked Gate 1 artifacts are immutable during Gate 2.** Do not edit `specs/` or frozen external API contracts inside the Builder session; if implementation uncovers a missing, ambiguous, or infeasible requirement, stop and escalate back to Gate 1.
- Execute every active style and add-on checkpoint, all `AGENTS.md` **Project Profile** verification gates, and all baseline static, test, and security checks.

<!-- HOOK:gate2 -->

### Gate 3 — Mandatory Clean-Room Verification (`eventsalsa-oracle`)

- **Gate 3 is mandatory before reporting completion—never ask the user whether they want an Oracle pass, and never skip either Oracle session on any round.**
- Spawn two fresh, isolated read-only subagents per round instructed to read `.agents/skills/eventsalsa-oracle/SKILL.md`:
  - **Session A:** Blind Acceptance Probes (isolated from internal domain and infrastructure packages). Pass only the transition mode (`Greenfield`, `Evolution`, or `Round N` with prior verdict) and public/behavioral context (never internal file paths or implementation details).
  - **Session B:** Symbolic Gates, Spec Closure & Clean-Room Semantic Fidelity. Pass the transition mode and prior-round findings when applicable; Session B derives touched files directly from the repository diff and specs rather than trusting a narrow allowlist.
- Both Session A and Session B must return **`PASS`**. On any **`FAIL`**, return verbatim findings to the Builder, re-verify Gate 2, and spawn fresh Oracle sessions for the next round (never reusing a prior round's Oracle context). Escalate to the user if blocked after repeated rounds.

## Completion Contract

Never declare a spec-driven task complete until Gate 1, Gate 2, and Gate 3 all clear. Include a concise **Gate 3 Verification Summary** in the final handoff:

- **Rounds executed** (and defects fixed between rounds).
- **Session A verdict** (`PASS`/`FAIL`) with key black-box probes exercised.
- **Session B verdict** (`PASS`/`FAIL`) with `choreo verify` and `choreo diff` (`+N / -N / ~N`) results.
