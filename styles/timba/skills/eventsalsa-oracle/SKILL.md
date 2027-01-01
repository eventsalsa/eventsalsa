---
name: eventsalsa-oracle
description: Run independent two-session clean-room verification (symbolic gates, Spec Closure traceability, blind acceptance probes, semantic fidelity, and whole-system infra.md drift audits) isolated from builders.
---

# Clean-Room Oracle Verification (`eventsalsa-oracle`)

Independent verification stage treating `.choreo` specs, living `domain.md` rules, and optional `infra.md` overrides as the behavioral and operational source of truth.

## Execution Model

- **Two fresh isolated read-only sessions per round:**
  - **Session A (Blind Acceptance Probes, §3):** Restricted strictly to `AGENTS.md` (including its **Project Profile**), `.agents/`, specs, public contracts, delivery entrypoints, and runtime/test wiring—never read `<ctx>/domain`, `domain/*_test.go`, or `<ctx>/infra`.
  - **Session B (Symbolic Gates, Spec Closure & Semantic Fidelity, §1, §2, §4):** Full repository visibility. Read each referenced owner skill (`eventsalsa-tactical`, `eventsalsa-testing`, `eventsalsa-encryption`, `eventsalsa-cqrs`, `eventsalsa-proto-buf`, `eventsalsa-messaging`, `eventsalsa-boundaries`, `eventsalsa-refactoring`, etc.) when verifying delegated rules rather than checking from memory.
- Run sequentially or with isolated ephemeral service names and ports so probes never collide. Both sessions must return **`PASS`**; never reuse an Oracle session across fix rounds.
- **Read-only workspace hygiene:** Never edit repository source files during an Oracle pass. Check `go generate ./...` drift strictly on an isolated temporary copy, and tear down any ephemeral services started during probing.

## 1. Symbolic Verification Gates

Confirm zero failures across every applicable gate:

1. `gofmt -l .` is empty, `go vet ./...` passes, and `go test -race -count=1 ./...` passes.
2. `go generate ./...` (when generators exist) produces zero drift on a temp copy.
3. `go-arch-lint check` (when configured) and all configured local lint/security checks pass.
4. `eventsalsa check-specs -dir .` (when `specs/` exists) and `eventsalsa check-events -dir . [-against main]` (when domain events exist).
5. `choreo lint -strict [-base <base-specs>] <specs>`.
6. Live integration tests exporting `CHOREO_TRACE_OUT`, `choreo verify -spec <specs> -trace <path>`, and spec-vs-trace `choreo diff -base ./specs -head <path>` (`+0 / -0 / ~0`). When comparing against a materialized baseline, also run `choreo diff -base <base.json> -head <path> -json-out <diff.json>` and `choreo check -diff <diff.json> -fail-on-removed-contracts` (unless intentional retirements are locked in the spec).
7. Every project-specific verification gate declared in the `AGENTS.md` **Project Profile** (Session B verifies the full configured suite; Session A executes live runtime/E2E gates black-box from a clean cold start).

## 2. Spec Closure & Traceability Audit

Resolve the governing **Spec Closure**: touched `specs/<ctx>/*.choreo`, `scenarios/*.choreo`, `specs/journeys/*.choreo`, `specs/<ctx>/domain.md` (plus participating journey contexts and linked capability `.md` files), `specs/journeys/*.md`, and `specs/**/infra.md`.

1. **`domain.md` → `spectest` (1:1):** Every numbered rule, threshold, formula, and refusal maps to an explicit `spectest` case.
2. **`.choreo` scenario → live trace (1:1):** Every `scenario "<slug>"` executes through real public entrypoints and production adapter seams tagged with `choreo.WithFlowKey`.
3. **Spec rot, mirroring bloat & living-spec hygiene:** Flag as **`FAIL`** violations of `eventsalsa-tactical` §3: stale `domain.md` rules, new domain branches lacking numbered rules, `.choreo` restatements or language internals in `domain.md`, `infra.md` mirroring canonical owners/defaults or repeating root `infra.md` rows, and non-living history, rejected-alternative, backlog, or agent-filler prose (active negative business and safety invariants remain valid).

## 3. Blind Acceptance Probes (Session A)

Against a clean cold-start runtime stack exercising Project Profile live/E2E gates and wired public/broker entrypoints, verify behavioral contracts—not just happy paths:

- Happy flows, boundary payloads, invalid/missing auth and RBAC separation, optimistic concurrency conflicts under parallel requests, and duplicate delivery idempotency.
- **Failure & DLQ durability:** Exercise failing, malformed, and metadata-edge messages across live async boundaries and confirm unrecoverable messages durably land in the configured DLQ (never silently dropped or lost) and remain ciphertext/metadata-only when encrypted.
- **Outward error opacity:** Untrusted edge failures (bad credentials/signatures, unknown resources, malformed inputs, infrastructure faults) return uniform, non-disclosing responses.
- **Runtime canary confidentiality:** For `@encrypt(...)` fields, inject plaintext sentinel canaries and verify zero plaintext canary bytes appear in database tables, snapshots, outbox/broker payloads, or logs.

Report any defect exposed across public or broker boundaries as **`FAIL`** even if developer tests pass.

## 4. Clean-Room Semantic Fidelity & Whole-System `infra.md` Audit (Session B)

Audit `<ctx>/domain/**`, `<ctx>/infra/**`, `bootstrap/**`, `delivery/**`, migrations, and rendered `choreo diff` flows against the baseline invariants:

1. **Predicate & formula fidelity:** Guards and policies enforce the governing `domain.md` rules—no stubs or test-specific shortcuts.
2. **Test authenticity & boundary ownership:** Production code owns all gateways, ingress auth/signature verification, retries, error translation, and ACLs. Flag any test hosting ACL/gateway logic, synthesizing spans bypassing real adapters, or using dummy trace-only projections.
3. **Choreography diff sanity:** Only intended causal steps, ACL hops, external systems, policies, and contracts appear.
4. **CQRS, single-aggregate write & boundary integrity:** Verify `DisallowNestedCommandMiddleware` / `DisallowInCommandMiddleware`, explicit transactions (never context-carried), zero `query.Execute` or async read-model reliance on write paths, at most one aggregate mutated per command transaction, no `delivery/` bypassing buses, and no stateful CRUD interfaces in `public/`. Surface an advisory note whenever an inline or async projection appears to enforce write-side invariants (such as business `UNIQUE` constraints on a view table) rather than handling them in `<ctx>/infra/persistence/` inside the command's explicit write transaction, so a human can confirm whether the exception is intentional.
5. **Cohesion, placement & codegen reproducibility:** Enforce `eventsalsa-boundaries` (canonical `<ctx>/infra/` subpackages, `persistence/` one-way hygiene, one-concept-per-file cohesion on touched files per `eventsalsa-refactoring`, committed idempotent `//go:generate`).
6. **Event decoding, snapshots & contract hygiene:**
   - *Decoding & snapshots:* Flag raw event-type string switches or ad-hoc JSON unmarshaling in `eventmap-gen` projections, and flag unwired or write-only `snapshot every N` aggregates.
   - *`public/` contracts (`eventsalsa-cqrs` §3, `eventsalsa-proto-buf`):* Verify consistent all-Protobuf format (no unused active contract/transport add-ons), package versioning without redundant `V1`/`V2` suffixes, policy-only command exclusion, compact `public/errors.go`, and contract-only `topics.go`.
   - *Wire confidentiality (`eventsalsa-encryption` §3):* Verify `public/` `.proto` contracts expose no plaintext `@encrypt(...)` fields and record retention, scrubbing/purge, or erasure fan-out in `specs/**/infra.md` when sealed `@encrypt(erasable)` payloads persist asynchronously.
7. **Whole-system `infra.md` coherence:**
   - *Pools, persistence & relay vs. outbox:* Verify pool/PgBouncer budgets, strategies, persistence styles, broker topics, and DLQ policies match `infra.md` across producers and consumers; confirm Event-Sourced outbound contracts relay directly from the event store rather than maintaining a redundant SQL outbox (reserving SQL outboxes for State-Based contexts or transactional `TxReactor` policies).
   - *Unified DLQ & broker topology:* Verify broker dead-lettering integrates with `eventsalsa-dlq` rather than a separate ad-hoc poison sink, and broker topology is provisioned outside runtime application constructors.
   - *Workers, forwarders, outboxes & drift:* Verify every outbox forwarder, router, and daemon runs from a real `cmd/` entrypoint; forwarders are isolated from consumer retry/decrypt/DLQ middleware; outbox payloads are binary-safe, encrypted where sensitive (decrypt inside DLQ boundary), and partition/retention-safe (partition key in PK, lag-safe drops) when opted in; and no `infra.md` entry contradicts another or describes retired components.
8. **Test tiers, naming & entrypoint prefixes (`eventsalsa-testing` §1–§2):** Flag as **`FAIL`** any violation of business-purpose naming in `integration_test/` or E2E suites, flat Go `integration_test/` entrypoint prefixes (shared scaffolding files such as `main_test.go`, `harness_test.go`, and `fixtures_test.go` exempt; E2E suites use their runner's native layout), or redundant package-local DB suites duplicating flow or library coverage without a narrow §1 justification.
9. **Comment hygiene (advisory):** Flag factually stale or contradictory comments (e.g., referencing removed symbols or contradicting `specs/` or code behavior) as **`FAIL`**, and report restated architectural doctrine, negative-space notes about unrelated omitted siblings, or review-history/tutorial prose on touched files strictly as non-blocking **advisory notes** (never triggering a **`FAIL`** on verbosity alone).

## Verdict Output

Emit a strict **`PASS`** or **`FAIL`** verdict listing exact file paths, scenario names, or `domain.md` / `infra.md` rules for every gap.
