---
name: eventsalsa-factory
description: End-to-end spec-driven AI Factory workflow combining .choreo specs, spectest, Clean Architecture checks, and live choreo verify gates.
---

# Eventsalsa Spec-Driven AI Factory Workflow

Execute feature changes in four deterministic gates so specifications, domain logic, Clean Architecture boundaries, and live runtime traces stay locked in sync.

## Stage 1 — Evolve the Specification (`.choreo`)

1. Update or author `.choreo` specifications (`specs/*.choreo`, single file, or `internal/<module>/*.choreo`).
2. Format and lint against `main`:
   ```bash
   choreo fmt -w ./specs
   choreo lint -strict -base /path/to/base/specs ./specs
   ```
3. Preview structural changes visually with `choreo render` / `choreo diff` before writing application code.

## Stage 2 — Pure Domain & `spectest`

1. Implement deciders, events, and policies under `internal/<module>/domain/` with zero infra imports.
2. Add comprehensive `eventsalsa.dev/spectest` Given/When/Then tests covering valid state transitions and sentinel rejections.

## Stage 3 — Infrastructure, Transport & Boundary Gate

1. Wire `internal/<module>/infra/...`, thin `http/` handlers, and `bootstrap/` DI (classifying domain rejection sentinels in bus middleware).
2. Enforce Clean Architecture boundaries (`FORGE001`–`FORGE006`):
   ```bash
   forge check-arch -dir .
   ```

## Stage 4 — Integration Scenarios & Live Conformance Proof

1. Run end-to-end integration tests driving real entrypoints with `CHOREO_TRACE_OUT=artifacts/choreography-trace.json`.
2. Prove the running PostgreSQL + broker system matches the `.choreo` specification with zero undeclared flows, missing contracts, or event version drift:
   ```bash
   choreo verify -spec ./specs -trace ./artifacts/choreography-trace.json
   ```
3. Generate visual PR review artifacts (`choreo diff -base ... -head ... -md-out ... -html-out ...`) outside the test suite.
