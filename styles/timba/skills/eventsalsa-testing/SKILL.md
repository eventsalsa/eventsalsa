---
name: eventsalsa-testing
description: Structure test tiers, flat real-PostgreSQL integration suites, business-purpose naming, and entrypoint prefixes across unit, integration, and E2E tests.
---

# Testing Tiers, Integration Suites & Naming (`eventsalsa-testing`)

Single owner of the test-tier model, flat integration-test harness, and flow-test naming conventions for `eventsalsa` Go services. Choreography tracing decorators live in `eventsalsa-choreo-trace`; black-box Compose/runner E2E execution lives in `eventsalsa-testing-e2e`.

## 1. Test Tiers & Placement

| Tier | Location | Scope |
| :--- | :--- | :--- |
| **Pure domain unit tests** | `<ctx>/domain/*_test.go` | Pure invariants, state transitions, and refusals via `spectest` (1:1 with `domain.md`, zero I/O). |
| **Pure adapter unit tests** | `<ctx>/infra/**` (`*_test.go`) | Zero-external-infra tests for pure logic (upcasters, contract mappers, error classification, HMAC canonicalization, signature parsing, `httptest.Server` gateways). |
| **Flow integration tests** | Flat `integration_test/` (`//go:build integration`) | Default home for all DB-backed service testing: business flows and boundary scenarios wired through real production adapters. |
| **Black-box E2E tests** | `testing/e2e/` (`eventsalsa-testing-e2e`) | Compiled API and worker binaries against real PostgreSQL and a real message broker. |

- **Avoid redundant adapter DB suites in services:** Do not spin up separate PostgreSQL or broker containers next to `<ctx>/infra/persistence/` to re-test CRUD, snapshot, or codec round-trips that flow tests and upstream `eventsalsa` library suites already cover. Reserve package-local `//go:build integration` DB tests strictly for **library modules** (without app entrypoints) or rare service-owned SQL, migration-backfill, partition-retention, or lock-contention mechanics that cannot be exercised cleanly through an entrypoint flow—still named after the behavior under test.

## 2. Business-Purpose Naming & Entrypoint Prefixes

Apply **business-purpose naming** to **all** flow-level integration (`integration_test/*.go`) and E2E (`testing/e2e/**`) suites, test names (`Test*`, subtests, suite cases):

- **Business purpose only:** Name files and tests after the capability, scenario, or behavioral contract from `specs/`—never after verification tooling (`choreo`, `venom`), audit/round labels (`audit`, `round2`), redundant tier words (`_integration_test`, `_e2e`), or storage/plumbing mechanics (`snapshot`, `roundtrip`, `outbox`). Acid test: ignoring any entrypoint prefix, a reader unfamiliar with Go, Protobuf, PostgreSQL, brokers, or tracing tools should immediately recognize the scenario or outcome being verified.
- **Entrypoint prefixes in flat Go `integration_test/` only:** Keep multi-entrypoint Go integration suites in one flat package to avoid extra compile and container-boot overhead, and prefix each behavioral file by the boundary that kick-starts the flow (cross-entrypoint flows take their starting boundary). Recommended examples include `cqrs_`, `http_rest_` (or `http_` covering REST and webhooks under HTTP), `cli_`, `msg_`, `grpc_`, and `mcp_`; additional real entrypoint prefixes are acceptable when consistently categorized.
- **Native runner layout for black-box E2E:** E2E suites incur no Go compile-time penalty for subdirectories and often span multiple external boundaries per user journey; organize them using the runner's recommended layout (e.g., Venom feature/domain subdirectories with `lib/` for shared custom executors and descriptive `*.yml` / `*.test.yml` filenames) rather than Go-style entrypoint prefixes.
- **Security & operational probes:** Apply the same domain-readable standard rather than generic or technical labels—e.g., `http_rest_restricted_order_actions_test.go`, `http_rest_customer_data_confidentiality_test.go`, and `msg_unrecoverable_order_delivery_test.go` in `integration_test/` (never `auth_test.go`, `canary_test.go`, or `dlq_audit_test.go`).
- **Shared scaffolding exception:** Reserve unprefixed files in `integration_test/` strictly for shared test infrastructure and fixtures (e.g., `main_test.go`, `harness_test.go`, `fixtures_test.go`).

## 3. Flat Real-PostgreSQL Integration Harness

- Gate live DB suites behind `//go:build integration` in one flat `integration_test/` package using `testcontainers-go/modules/postgres` (one shared container in `TestMain`, isolated via truncation/schemas/per-test DBs, terminated after `m.Run()`).
- Size test `pgxpool` `MaxConns` with daemon/handler headroom, await `Daemon.WaitReady`, and assert behavioral outcomes through authenticated public entrypoints and `choreo/trace` rather than querying internal store tables (`events`, `snapshots`) or internal queues directly.
- When verifying `@encrypt(...)` confidentiality at rest in `integration_test/`, prefer a schema-agnostic whole-DB byte scan across the ephemeral test database (matching `bytea` columns via `position(convert_to($1, 'UTF8') IN col)` and non-`bytea` columns via `strpos(col::text, $1)`) rather than hardcoding internal table names.
- Keep purely mechanical storage, codec, or retry checks out of `integration_test/`—place pure logic in fast unit tests (or the narrow §1 exception when DB mechanics truly have no flow entrypoint).
