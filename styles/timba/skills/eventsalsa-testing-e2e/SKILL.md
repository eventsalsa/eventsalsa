---
name: eventsalsa-testing-e2e
summary: "Black-box end-to-end testing guardrails: cold-start isolation, real auth/RBAC, canary secrecy, DLQ durability, and runner choices"
description: "Validate running API and worker binaries black-box against real PostgreSQL and broker instances with ephemeral cold-start isolation, bounded eventual-consistency polling, and zero test bypasses."
---

# Black-Box End-to-End Testing (`testing-e2e`)

Architectural guardrails for full-stack black-box E2E verification under the `timba` style.

1. **Test tiers & naming (`eventsalsa-testing`):** Follow `eventsalsa-testing` for test-tier placement and business-purpose naming. This skill covers **black-box E2E execution** of compiled API and worker binaries against real PostgreSQL and a real message broker. Use the runner's recommended directory layout (e.g., Venom feature/domain subdirectories with `lib/` for shared custom executors and descriptive `*.yml` / `*.test.yml` filenames) rather than Go-style entrypoint prefixes.
2. **Cold-start isolation & deterministic teardown:** Boot from clean ephemeral volumes and database state under an isolated Compose project name and non-conflicting host ports. Apply real migrations at startup, wait for explicit health/readiness probes before sending traffic, and always tear down containers, networks, and volumes on exit (including failures).
3. **Recommended layout (guidance, not mandate):** Place E2E suites under `testing/e2e/` and Compose stacks under `infra/` across both single-service and monorepo repositories (matching `eventsalsa-monorepo`). Layer a thin `infra/e2e/compose.override.yaml` on top of `infra/local/compose.yaml` (ephemeral volumes, unique ports, production-like built binaries) to prevent environment drift, or use a standalone `infra/e2e/compose.yaml` when no local stack exists.
4. **Behavioral & security coverage without bypasses:** Exercise only real external entrypoints with real authentication and RBAC—never add test bypass headers, flags, or backdoor endpoints. Keep **behavioral E2E suites** free of raw SQL against internal tables:
   - Unauthenticated and unauthorized calls return uniform, opaque `4xx` error contracts (`401`/`403`) without leaking internals.
   - Async cross-context flows settle through bounded eventual-consistency polling on public read endpoints—never brittle fixed sleeps.
   - Malformed or unrecoverable messages exhaust retries and land durably in the configured DLQ or poison sink, verified via operator surfaces (`cmd/dlq` or an admin API).
   - When `@encrypt(...)` fields exist, isolate runtime confidentiality verification in a **dedicated security suite** checking container logs, raw broker payloads, and a schema-agnostic whole-DB byte scan of the ephemeral E2E database (matching raw `bytea` bytes with `position(convert_to(..., 'UTF8') IN col)` rather than `::text` hex).
5. **Runner choice & gate registration:** Use **Venom** (`ovh/venom`) as the primary full-stack runner (declarative HTTP, CLI/exec probes, and bounded retry polling for behavioral suites, plus an isolated confidentiality suite when `@encrypt(...)` fields exist). Treat **Bruno OpenCollection** (`opencollection.yml` + `bru run`) as an optional interactive/CLI convenience that relies on external Compose warmup, teardown, and companion CLI/confidentiality scripts. Register the E2E command in the unmanaged `AGENTS.md` **Project Profile** verification gates via `eventsalsa-configure` so `eventsalsa-oracle` executes it.
6. **Verified references:**
   - Primary runner & Compose overlay: [`references/venom.md`](references/venom.md)
   - Optional interactive/CLI runner: [`references/opencollection.md`](references/opencollection.md)
