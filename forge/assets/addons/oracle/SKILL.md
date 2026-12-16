---
name: eventsalsa-oracle
addon: oracle
summary: Clean-room verification oracle enforcing Brief-to-spectest traceability, holdout acceptance probes, semantic fidelity audits, and choreo diff checks
description: Run independent verification passes (symbolic gates, holdout acceptance tests, Brief-to-spectest traceability, and clean-room semantic fidelity audits) isolated from implementation builders.
---

# AI Factory Oracle Verification (`eventsalsa-oracle`)

Independent verification stage bundled with the `ai-factory` workflow. Run oracle passes in clean-room contexts isolated from builder implementation sessions, treating specifications (`.choreo`, Domain Brief `.md`, and `*/public` contracts) as the source of truth.

## 1. Symbolic Verification Gates (Prerequisite)

Confirm zero warnings or failures across deterministic project gates before behavioral auditing:

1. `test -z "$(gofmt -l .)"` and `go vet ./...`
2. `go test -race -count=1 ./...`
3. `go-arch-lint check` (confirming `allow.deepScan` is enabled—flag `deepScan: false` downgrades)
4. `forge check-events -dir . [-against main]`
5. `choreo lint -strict ./specs`
6. `CHOREO_TRACE_OUT=<path> go test -p 1 -race -count=1 -tags=integration ./integration_test` (or your integration test package), `choreo verify -spec ./specs -trace <path>`, and (when comparing against a baseline) `choreo diff -base <base.json> -head <path> -json-out <diff.json> -md-out <diff.md> -html-out <diff.html>` followed by `choreo check -diff <diff.json> -fail-on-removed-contracts`

## 2. Specification Traceability Audit

Verify two 1:1 mappings across specs and tests:

1. **Domain Brief -> `spectest` (1:1):** Every numbered invariant, threshold, formula, and refusal reason documented in the Domain Brief must map to an explicit `spectest` transition, boundary, or `ThenErrorIs` assertion.
2. **`.choreo` Scenario -> `WithFlowKey` (1:1):** Every declared `scenario "<slug>"` in `.choreo` must execute through public delivery entrypoints tagged via test-only context/header middleware (`choreo.WithFlowKey(ctx, "<slug>")` or equivalent `choreo.WithTraceState(ctx, choreo.TraceState{FlowKey: "<slug>", ...})` inside `*_test.go`) so `choreo verify` proves live behavioral conformance.

## 3. Holdout Acceptance Probes (Spec-Only, Blind to Domain & Infra Internals)

Author or audit holdout integration suites reading **only** `.choreo` specs, the Domain Brief, and `*/public` contracts/endpoints (without reading `<ctx>/domain` or `<ctx>/infra`):

- Exercise boundary payloads (including empty/nil required IDs ensuring `persistence.ErrEmptyTargetID` returns `4xx` rather than `500`), unauthorized or unauthenticated callers (`401`/`403`), optimistic concurrency conflicts (`Exact(n)` / row-version races confirming losers return `409`/clean rejection and never HTTP `500`), duplicate delivery idempotency, and poison/DLQ handling.
- Flag any failure exposed through public HTTP/gRPC endpoints or broker contracts even when the builder's own tests passed.

## 4. Clean-Room Semantic Fidelity & Diff Audit

Inspect `<ctx>/domain/**` (`Decide`, `Evolve`, pure policies) and `<ctx>/infra/**` alongside production `migrations/` and rendered choreography diffs (`choreo diff [-base <base.json>] -head <path> -md-out <diff.md> -html-out <diff.html>`) from a cold-start context:

1. **Predicate & formula fidelity:** Verify `Decide` guards and domain policy calculations enforce the Domain Brief's exact rules rather than shallow stubs or test-specific shortcuts that mechanically pass `choreo verify`.
2. **Test & migration authenticity:** Verify suites exercise real repositories, brokers, and boundaries without mocks bypassing transactional or concurrency checks, and confirm all inline/async projection tables exist in production `migrations/` rather than test-only DDL.
3. **Choreography diff sanity:** Confirm rendered `choreo diff` flows show only intended causal steps, ACL hops, policies, and contracts with no accidental fan-out or orphaned declarations.

## Verdict Output

Emit a strict **`PASS`** or **`FAIL`** verdict listing exact file paths, scenario names, or brief rule numbers for every gap rather than editing implementation code during the oracle pass.
