---
name: eventsalsa-oracle
description: Run independent verification passes (symbolic gates, Spec Closure -> spectest traceability, blind acceptance tests, clean-room semantic fidelity, and whole-system infra.md drift audits) isolated from implementation builders.
---

# Clean-Room Oracle Verification (`eventsalsa-oracle`)

Independent clean-room verification stage. Run oracle passes isolated from builder implementation sessions, treating `.choreo` specifications, living `domain.md` specs, and optional `infra.md` specs as the behavioral and operational source of truth against which domain/infra code, `*/public` contracts, migrations, and delivery surfaces are verified.

## 1. Symbolic Verification Gates (Prerequisite)

Confirm zero warnings or failures across deterministic project gates before behavioral auditing:

1. `test -z "$(gofmt -l .)"` and `go vet ./...`
2. Where deterministic `//go:generate` directives exist and their generators are installed, `go generate ./...` completes cleanly without introducing generated-file drift
3. `go test -race -count=1 ./...`
4. `go-arch-lint check` (when `.go-arch-lint.yml` is configured)
5. `eventsalsa check-specs -dir .` (when a `specs/` bundle exists) and `eventsalsa check-events -dir . [-against main]` (when domain events exist)
6. `choreo lint -strict [-base <base-specs>] <specs>`
7. Run integration suites (for example `CHOREO_TRACE_OUT=<path> go test -p 1 -race -count=1 -tags=integration ./...`), `choreo verify -spec <specs> -trace <path>`, and when comparing against a materialized baseline run `choreo diff -base <base.json> -head <path> -json-out <diff.json> -md-out <diff.md> -html-out <diff.html>` followed by `choreo check -diff <diff.json> -fail-on-removed-contracts` (unless intentional contract retirements are declared in the locked spec delta).

## 2. Spec Closure & Traceability Audit

Resolve the governing **Spec Closure** for the changed slice before auditing so split or cross-context specifications are never missed: touched `specs/<ctx>/*.choreo` (including context-scoped `actor` and `external` blocks) and `specs/<ctx>/scenarios/*.choreo`, touched `specs/journeys/*.choreo`, every touched `specs/<ctx>/domain.md` (including contexts participating in a touched journey), any capability files linked from that context's `domain.md` (`specs/<ctx>/<capability>.md`), touched `specs/journeys/<journey>.md`, and `specs/infra.md` / touched `specs/<ctx>/infra.md`. Verify across that closure and tests:

1. **`domain.md` -> `spectest` (1:1):** Every plain Markdown numbered invariant, threshold, formula, and refusal reason in the governing `domain.md` closure must map to an explicit `spectest` transition, boundary, or `ThenErrorIs` assertion.
2. **`.choreo` Scenario -> `WithFlowKey` (1:1):** Every declared `scenario "<slug>"` in `.choreo` must execute through public delivery entrypoints and external system boundaries tagged via test-only context/header/transport wrappers (`choreo.WithFlowKey(ctx, "<slug>")`, `choreo.WithTraceState`, `trace.WrapHTTPClient`, `trace.ExternalWebhookMiddleware` inside `*_test.go`) so `choreo verify` proves live behavioral conformance.
3. **Spec rot & rule coverage:** Flag stale rules in the `domain.md` closure that reference removed or renamed commands, events, or contracts, and flag newly added conditional branches in touched domain/policy code that are missing numbered rules in `domain.md`.

## 3. Blind Acceptance Probes (Isolated Session From Domain & Infra Internals)

Run this stage in a **separate clean-room session** that reads **only** `.choreo` specs, the governing `domain.md` closure, public contracts/endpoints, and wiring entrypoints—strictly without reading `<ctx>/domain` (including `domain/*_test.go` `spectest` files) or `<ctx>/infra` internals:

- Exercise boundary payloads, unauthorized or unauthenticated callers, optimistic concurrency conflicts under parallel requests, duplicate delivery idempotency, and poison/DLQ handling against wired public entrypoints.
- Run probes ephemerally during verification or—when promoting lasting acceptance regressions into the repository—place them inside the shared flat integration package organized per API component/endpoint group or cohesive command/query capability (reusing the existing `TestMain` container fixture, and keeping failure or stress probes untraced unless tagged to a declared `.choreo` scenario).
- Report any defect exposed through public delivery or broker boundaries as a **`FAIL`** finding even when existing developer tests passed.

## 4. Clean-Room Semantic Fidelity & Diff Audit

Inspect `<ctx>/domain/**` (`Decide`, `Evolve`, pure policies), `<ctx>/infra/**`, composition wiring, and transport entrypoints alongside rendered choreography diffs (`choreo diff [-base <base.json>] -head <path> -md-out <diff.md> -html-out <diff.html>`):

1. **Predicate & formula fidelity:** Verify `Decide` guards and domain policy calculations enforce the governing `domain.md` closure's exact rules rather than shallow stubs or test-specific shortcuts that mechanically pass `choreo verify`.
2. **Test authenticity:** Verify suites exercise real repositories, brokers, authenticated webhook edge handlers, and `<ctx>/infra/gateways/` adapters against protocol stubs (e.g., `httptest.Server`) without mocks bypassing transactional, concurrency, signature verification, or ACL translation checks.
3. **Choreography diff sanity:** Confirm rendered `choreo diff` flows show only intended causal steps, outbound/inbound ACL hops, external systems, policies, and contracts with no accidental fan-out or orphaned declarations.
4. **Command & query isolation fidelity (blocking on CQRS bypasses):** Verify `command.DisallowNestedCommandMiddleware()` is mounted on `command.Bus` (outside `RetryMiddleware`) and `query.DisallowInCommandMiddleware()` is mounted on `query.Bus`, and verify write and read handlers pass explicit `pgx.Tx` / `DBTX` handles rather than resolving transactions from `context.Context`. Inspect write paths (`command.Handler`s, inline projections, `consumer.Reactor` / ACL subscribers, and write delivery endpoints prior to `command.Bus.Dispatch`) to confirm none invoke `query.Execute` or rely on async/presentation read models for invariants (same-transaction DB constraints, reservation tables, and inline lookup tables are valid for genuine set-based or cross-aggregate constraints), and confirm `command.Handler`s never dispatch another command. **Blocking (`delivery -> infra` / CRUD port bypass):** Flag any `delivery/` handler calling `infra/` services directly (bypassing `command.Bus` / `query.Bus`) or any `public.*Service` CRUD interface backed by raw SQL; non-aggregate operational state/secrets must route through `command.Bus` / `query.Bus` or remain an explicit infra-only edge concern inside `delivery/` / `bootstrap/`.
5. **Cohesion, anti-stacking & codegen reproducibility (`eventsalsa-boundaries`, blocking on stacking):** Audit every production and test layer—`<ctx>/domain/` (including `events/vN/`), `<ctx>/public/`, `<ctx>/infra/` (verifying canonical subpackage separation across `persistence/`, `cqrs/`, `projections/`, `reactors/`, `subscribers/`, `messaging/`, and `gateways/`, with `persistence/` free of imports from `cqrs/`, `reactors/`, `subscribers/`, or `messaging/`), driving/delivery adapters, `bootstrap/`, and flat `integration_test/` suites—flagging files that stack unrelated items by technical taxonomy instead of decomposing cohesive behavioral units (`Package != Single File`, keeping shared `TestMain`/fixtures thin and suites split per API component/endpoint group or cohesive command/query capability). **Blocking (one concept per file, regardless of line count):** Flag stacked multi-adapter `adapters.go` and multi-handler inline `commands.go` files (or catch-all files holding multiple projections/reactors instead of keeping `register.go` strictly to wiring) **regardless of line count**. Where generated Go code exists, verify idempotent `//go:generate` directives are committed inside the owning package (or module root for shared multi-context schemas) rather than produced by unrecorded manual commands (keeping one-off timestamped SQL migration scaffolds manual), and verify re-running `go generate ./...` (where generators are installed) introduces zero drift.
6. **Generated event decoding in projections (blocking):** Whenever `eventmap-gen` is in use, flag `switch event.EventType`, manual `json.Unmarshal(event.Payload, ...)`, or hand-written `*Wire` structs inside `<ctx>/infra/projections/`. Projections must decode persisted events via the generated `event_mapping.gen.go` / codec and switch on concrete Go types (`switch ev := decoded.(type)`).
7. **Whole-system `infra.md` coherence & drift audit (triggered):** Whenever `specs/infra.md`, any `specs/<ctx>/infra.md`, `<ctx>/infra/**`, `bootstrap/**`, SQL migrations, or cross-context contracts change, audit runtime wiring and migrations against stack defaults and all existing `specs/**/infra.md` files together for non-traceable multi-file drift:
   - **Connection & PgBouncer budgets:** Cumulative `pgxpool` `MaxConns` across concurrent `consumer.Daemon`s, API pools, and test runners fits configured PostgreSQL/PgBouncer limits, with PgBouncer-compatible `LeaderStrategyLease` + `DispatcherStrategyPoll` and query exec mode when transaction pooling is active (or compatible `LeaderStrategyAdvisory` / `WithNotifyConnectionString` `LISTEN` wiring otherwise).
   - **Persistence, outbox & broker alignment:** Contexts match their Event-Sourced vs. State-Based choice, contract-publishing State-Based contexts wire a transactional SQL outbox, intra-context broker overrides (vs. default `consumer.Reactor`) and cross-context producer/consumer topic names, partition keys, and retry/DLQ policies match across producers and consumers.
   - **Runnable workers & `cmd/` entrypoints (blocking):** Every outbox writer has a matching started `forwarder` and subscriber wired in `bootstrap/` **and** reachable from a runnable `cmd/` entrypoint (`cmd/worker` or unified `cmd/server` with graceful lifecycle); the same reachability check applies to every `consumer.Daemon`.
   - **Outbox encryption & DLQ safety (blocking):** Sensitive queued commands and events use `eventsalsa_encryption` (`entity` or `bucket`) with `messaging.BuildAAD(msg.UUID, msgType, bc)` and mount `Decrypt` **inside** `PoisonQueueWithFilter` so plaintext never lands in `outbox_messages` or `eventsalsa.poison`.
   - **Outbox schema & optional partitioning (blocking when partitioned):** `outbox_messages` uses `BYTEA` payload and `InitializeSchema: false` matching `watermill-sql/v4` alongside `outbox_offsets`. If `specs/**/infra.md` enables partitioning on `outbox_messages`, verify `created_at` is included in `PRIMARY KEY ("transaction_id", "offset", "created_at")` and retention drops partitions only behind all `outbox_offsets` cursors (do not blindly rely on `pg_partman` age-based retention).
   - **Partitioning, retention, KMS & staleness:** Partitioning cadences (e.g., `pg_partman`), premake/retention windows, snapshot cleanup jobs, detached read stores, and KMS/KEK profiles match migrations/bootstrap, and no `infra.md` entry contradicts another file or documents retired components.

## Verdict Output

Emit a strict **`PASS`** or **`FAIL`** verdict listing exact file paths, scenario names, or `domain.md` / `infra.md` sections and rule numbers for every gap rather than editing implementation code during the oracle pass.
