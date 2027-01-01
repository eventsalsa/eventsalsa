---
name: eventsalsa-runtime-config
description: Load, validate, and isolate typed runtime application configuration from environment variables with fail-fast startup errors and redacted secrets.
---

# Runtime Application Configuration (`eventsalsa-runtime-config`)

Owns typed runtime configuration loaded from environment variables into `config/` (or `internal/config/`).

## 1. Scope & Dependency Boundary

- **Distinct ownership:** `eventsalsa-runtime-config` owns runtime env parsing, validation, and secret wrapping. `eventsalsa-configure` owns Day-0/Day-2 repo skeleton, tool pins, and the `AGENTS.md` Project Profile; `specs/**/infra.md` pins non-default topology choices (persistence style, brokers, KMS) without duplicating `config/` env-var lists.
- **Outermost consumption only:** Import `config` strictly from `entrypoints` (`cmd/**`) and `bootstrap/`.
- **No inward leakage:** Never import `config` from `<ctx>/domain`, `<ctx>/public`, `<ctx>/infra`, `platform/`, or `delivery/`. `bootstrap/` injects typed values or narrow sub-structs inward, enforced via `.go-arch-lint.yml` (`version: 3`, per `eventsalsa-boundaries`).

## 2. Defaults vs. Required Values

- **Operational tuning only:** Assign explicit, sensible defaults only to non-secret operational parameters (timeouts, concurrency, pool budgets, batch or cadence settings).
- **Zero secret or endpoint fallbacks:** Required endpoints, DSNs, credentials, and cryptographic keys must carry **no fallback defaults** and must fail fast when missing.

## 3. Fail-Fast Validation & Secret Hygiene

- **Parse before wiring:** Load and validate all configuration before opening database pools, brokers, or network listeners. Surface fatal pre-boot configuration validation failures explicitly on standard error before exiting non-zero—never silently swallow them with a muted DI logger or route them solely to standard output.
- **Aggregate every error:** Reject empty, whitespace-only, or malformed overrides (never silently fall back on invalid input) and accumulate all failures together (`errors.Join`) so operators see every broken key in one startup error.
- **Redacted secret type:** Wrap credentials, DSNs, and keys in a dedicated type implementing `fmt.Stringer`, `fmt.GoStringer`, and `slog.LogValuer` (returning `[REDACTED]`) so secret material never leaks into logs, formatted errors, or panics.
- **Environment hygiene:** Keep `.env.example` and local Compose files aligned with declared environment variables; never commit real secrets.
- **Reference examples:**
  - Pure Go stdlib (zero dependencies): [`references/env-config.md`](references/env-config.md)
  - Declarative struct tags (`github.com/caarlos0/env/v11`): [`references/caarlos0-env.md`](references/caarlos0-env.md)
