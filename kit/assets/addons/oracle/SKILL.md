---
name: eventsalsa-oracle
addon: oracle
summary: Clean-room verification oracle enforcing Brief-to-spectest traceability, blind acceptance probes, semantic fidelity audits, and choreo diff checks
description: Run independent verification passes (symbolic gates, blind acceptance tests, Brief-to-spectest traceability, and clean-room semantic fidelity audits) isolated from implementation builders.
---

# Clean-Room Oracle Verification (`eventsalsa-oracle`)

Independent verification stage bundled with the `recommended` pack. Run oracle passes isolated from builder implementation sessions, treating `.choreo` specifications and the Domain Brief as the behavioral source of truth against which `*/public` contracts, adapters, and delivery surfaces are verified.

## 1. Symbolic Verification Gates (Prerequisite)

Confirm zero warnings or failures across deterministic project gates before behavioral auditing:

1. `test -z "$(gofmt -l .)"` and `go vet ./...`
2. Where deterministic `//go:generate` directives exist and their generators are installed, `go generate ./...` completes cleanly without introducing generated-file drift
3. `go test -race -count=1 ./...`
4. `go-arch-lint check` (when `.go-arch-lint.yml` is configured)
5. `eventsalsa check-events -dir . [-against main]`
6. `choreo lint -strict [-base <base-specs>] <specs>`
7. Run integration suites (for example `CHOREO_TRACE_OUT=<path> go test -p 1 -race -count=1 -tags=integration ./...`), `choreo verify -spec <specs> -trace <path>`, and when comparing against a materialized baseline run `choreo diff -base <base.json> -head <path> -json-out <diff.json> -md-out <diff.md> -html-out <diff.html>` followed by `choreo check -diff <diff.json> -fail-on-removed-contracts` (unless intentional contract retirements are declared in the locked spec delta).

## 2. Specification Traceability Audit

Verify two 1:1 mappings across specs and tests:

1. **Domain Brief -> `spectest` (1:1):** Every numbered invariant, threshold, formula, and refusal reason documented in the Domain Brief must map to an explicit `spectest` transition, boundary, or `ThenErrorIs` assertion.
2. **`.choreo` Scenario -> `WithFlowKey` (1:1):** Every declared `scenario "<slug>"` in `.choreo` must execute through public delivery entrypoints and external system boundaries tagged via test-only context/header/transport wrappers (`choreo.WithFlowKey(ctx, "<slug>")`, `choreo.WithTraceState`, `trace.WrapHTTPClient`, `trace.ExternalWebhookMiddleware` inside `*_test.go`) so `choreo verify` proves live behavioral conformance.

## 3. Blind Acceptance Probes (Isolated Session From Domain & Infra Internals)

Run this stage in a **separate clean-room session** that reads **only** `.choreo` specs, the Domain Brief, public contracts/endpoints, and wiring entrypoints—strictly without reading `<ctx>/domain` (including `domain/*_test.go` `spectest` files) or `<ctx>/infra` internals:

- Exercise boundary payloads, unauthorized or unauthenticated callers, optimistic concurrency conflicts under parallel requests, duplicate delivery idempotency, and poison/DLQ handling against wired public entrypoints.
- Run probes ephemerally during verification or—when promoting lasting acceptance regressions into the repository—place them inside the shared flat integration package organized by API component and public CQRS command or query (reusing the existing `TestMain` container fixture, and keeping failure or stress probes untraced unless tagged to a declared `.choreo` scenario).
- Report any defect exposed through public delivery or broker boundaries as a **`FAIL`** finding even when existing developer tests passed.

## 4. Clean-Room Semantic Fidelity & Diff Audit

Inspect `<ctx>/domain/**` (`Decide`, `Evolve`, pure policies), `<ctx>/infra/**`, composition wiring, and transport entrypoints alongside rendered choreography diffs (`choreo diff [-base <base.json>] -head <path> -md-out <diff.md> -html-out <diff.html>`):

1. **Predicate & formula fidelity:** Verify `Decide` guards and domain policy calculations enforce the Domain Brief's exact rules rather than shallow stubs or test-specific shortcuts that mechanically pass `choreo verify`.
2. **Test authenticity:** Verify suites exercise real repositories, brokers, authenticated webhook edge handlers, and `<ctx>/infra` external gateway adapters against protocol stubs (`httptest.Server`) without mocks bypassing transactional, concurrency, signature verification, or ACL translation checks.
3. **Choreography diff sanity:** Confirm rendered `choreo diff` flows show only intended causal steps, outbound/inbound ACL hops, external systems, policies, and contracts with no accidental fan-out or orphaned declarations.
4. **Command & query isolation fidelity:** Verify `command.DisallowNestedCommandMiddleware()` is mounted on `command.Bus` (outside `RetryMiddleware` and transaction middlewares) and `query.DisallowInCommandMiddleware()` is mounted on `query.Bus` (outside read-transaction middlewares). Inspect `command.Handler`s, inline projections, `consumer.Reactor` / ACL subscribers, and write transport endpoints (prior to `command.Bus.Dispatch`) to confirm none invoke `query.Execute`, and confirm `command.Handler`s never dispatch another command.
5. **Package decomposition & codegen reproducibility:** When `eventsalsa-package-layout` is active, verify `<ctx>/domain`, `<ctx>/infra` (separating persistence, CQRS bus handlers, projections, and subscribers/ACLs), and transport adapters organize concerns into cohesive single-responsibility files rather than monolithic catch-all files, and confirm persisted integration suites (including any promoted blind acceptance probes) live in one flat package organized per API component and public CQRS command or query. Where generated Go code exists, verify idempotent `//go:generate` directives are committed inside the owning package (or module root for shared multi-context schemas) rather than produced by unrecorded manual commands (keeping one-off timestamped SQL migration scaffolds manual), and verify re-running `go generate ./...` (where generators are installed) introduces zero drift.

## Verdict Output

Emit a strict **`PASS`** or **`FAIL`** verdict listing exact file paths, scenario names, or brief rule numbers for every gap rather than editing implementation code during the oracle pass.
