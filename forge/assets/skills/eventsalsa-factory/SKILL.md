---
name: eventsalsa-factory
description: End-to-end spec-driven AI Factory workflow combining .choreo specs, spectest, anti-stacking file granularity, Clean Architecture checks, and live choreo verify gates.
---

# Eventsalsa Spec-Driven AI Factory Workflow

Execute feature changes in four deterministic gates so specifications, domain logic, Clean Architecture boundaries, and live runtime traces stay locked in sync. Keep every file focused and single-purpose (anti-stacking: one command/policy/handler/ACL/event per file, split `http/<resource>.go`, `bootstrap/*`, and purpose-driven `integration_test/*`).

## Stage 1 — Evolve the Specification (`.choreo`)

1. Update or author `.choreo` specifications (`specs/actors.choreo`, `specs/<module>.choreo`, `specs/scenarios.choreo`, or colocated `internal/<module>/*.choreo`) including external `actor` declarations, `public by <Actor>` bindings, separate `projection ... { on ... }` read-model projectors, and `reactor ... { on ... }` side-effecting relays.
2. Format and lint against `main`:
   ```bash
   choreo fmt -w ./specs
   choreo lint -strict -base /path/to/base/specs ./specs
   ```
3. Preview structural changes visually with `choreo render` / `choreo diff` before writing application code.

## Stage 2 — Pure Domain & `spectest`

1. Put immutable `v1` and evolved `v2` domain events in `internal/<module>/domain/events/v<N>/<event>.go`, and split deciders, policies, and sentinel errors under `internal/<module>/domain/` with zero infra imports.
2. Add comprehensive `eventsalsa.dev/spectest` Given/When/Then tests covering valid state transitions and sentinel rejections.

## Stage 3 — Infrastructure, Transport & Boundary Gate

1. Wire `internal/<module>/infra/...` (`persistence/upcast.go`, one CQRS handler per file, separate deterministic `projections/` vs side-effecting `reactors/`, one Inbound ACL subscriber per contract), split `http/` handlers with real edge authentication (`401`/`403` before `command.Bus`, zero `X-Test-Actor` backdoors), and `bootstrap/` DI (classifying domain rejection sentinels in bus middleware).
2. Enforce Clean Architecture boundaries (`FORGE001`–`FORGE006`):
   ```bash
   forge check-arch -dir .
   ```

## Stage 4 — Integration Scenarios & Live Conformance Proof

1. Run end-to-end scenario tests driving real authenticated entrypoints (plus negative `401`/`403` tests and `trace.WithActorExtractor(...)` in `integration_test/` only) with `CHOREO_TRACE_OUT=artifacts/choreography-trace.json` (keeping historical replay/upcasting tests untraced).
2. Prove the running PostgreSQL + broker system matches the `.choreo` specification with zero undeclared flows, missing contracts, or event version drift:
   ```bash
   choreo verify -spec ./specs -trace ./artifacts/choreography-trace.json
   ```
3. Generate visual PR review artifacts (`choreo diff -base ... -head ... -md-out ... -html-out ...` and `choreo check -diff ... -fail-on-removed-contracts`) outside the test suite.

## Event Evolution Checklist

When evolving a frozen `v1` domain event to `v2`:

1. Keep `v1` frozen in `.choreo` and add `event <Name> v2 frozen upcasts v1`.
2. Add `domain/events/v2/<event>.go` with canonical struct name in `package v2`.
3. Regenerate `store/cmd/eventmap-gen` (`go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output ./generated`).
4. Add `v1 -> v2` upcaster in `infra/persistence/upcast.go` (and `SnapshotConfig.Upcasters` / versioned AAD decryption when applicable).
5. Update `domain.Evolve*`, inline projections, `outbox_relay`, and `consumer.OnEventTypes(...)` filters to emit/handle the new schema cleanly.
6. Verify historical `v1 -> v2` database replay in an untraced PostgreSQL integration test.
