---
name: eventsalsa-schema-isolation
summary: Per-BC PostgreSQL schema isolation via NOINHERIT CQRS login roles, SET LOCAL ROLE, and dedicated worker roles
description: Enforce bounded-context PostgreSQL schema isolation using LOGIN NOINHERIT CQRS base roles, transaction-scoped SET LOCAL ROLE, app_migrator ownership, colocated infra tables, and per-BC worker pools.
---

# PostgreSQL Schema Isolation (`eventsalsa-schema-isolation`)

Database-isolation interpretation for per-bounded-context PostgreSQL schemas under the `timba` style.

## Role Matrix

| Role | Attributes | Grants / Scope | Used By |
| --- | --- | --- | --- |
| `app_migrator` | `LOGIN` | Owns `<bc>` schemas, tables, and default privileges | Migration runner only |
| `app_rw` / `app_ro` | `LOGIN NOINHERIT` | Zero direct privileges; member of `<bc>_rw` / `<bc>_ro` | Command / query pools |
| `<bc>_rw` / `<bc>_ro` | `NOLOGIN` | `<bc>.*` DML + sequences / `SELECT` only | `SET LOCAL ROLE` per tx |
| `<bc>_worker` | `LOGIN INHERIT` | Member of `<bc>_rw` only | Per-BC daemon / forwarder |

## Guardrails

1. **Two `LOGIN NOINHERIT` base roles aligned with CQRS:** Provision `app_rw` (command/write pool) and `app_ro` (query/read pool) with zero direct schema privileges, and execute `REVOKE ALL ON SCHEMA public FROM PUBLIC`. Never omit `NOINHERIT`—otherwise an unscoped query implicitly inherits every bounded context's permissions.
2. **Per-BC schema-scoped `NOLOGIN` roles:** Grant `<bc>_rw` strictly to `app_rw` (`USAGE`, table DML, and sequence `USAGE, SELECT` on `<bc>.*` only) and `<bc>_ro` strictly to `app_ro` (`USAGE` and table `SELECT` on `<bc>.*` only).
3. **Dedicated `app_migrator` role & credential separation:** Own schemas, tables, and default privileges under `app_migrator`, and run SQL migrations exclusively as that role (define per-BC schema, `NOLOGIN` role, and privilege DDL in each BC's first migration under `<bc>/infra/migrations`—not Docker-init-only scripts—so deployments stay portable outside Docker initdb). Never run migrations under `app_rw` or `app_ro`, and keep `app_migrator` credentials out of runtime API/worker containers even with a unified server binary (execute migrations in a separate job or deployment step rather than on web-server boot). Provision `LOGIN` roles (`app_migrator`, `app_rw`, `app_ro`, `<bc>_worker`) and their authentication (IAM/Workload Identity, mTLS, DB operator, IaC/secret manager, or env-injected local bootstrap) **out-of-band**—never embed `PASSWORD` clauses or credentials in version-controlled SQL migrations.
4. **Transaction-scoped `SET LOCAL ROLE`:** Wrap `TxBeginner` per bounded context so every transaction executes `SET LOCAL ROLE <bc_rw|bc_ro>` immediately after `BeginTx` (rolling back on failure). `SET LOCAL ROLE` resets automatically on commit/rollback—100% compatible with PgBouncer transaction pooling. Never use session-level `SET ROLE` in `AfterConnect` behind transaction pooling.
5. **Colocated infra tables & explicit shared grants:** Colocate per-BC infrastructure tables (`consumer_*`, `encryption_keys`, `dlq_*`, outbox) inside `<bc>.*` by default. Grant explicit minimal table rights on `infrastructure.*` only for genuinely cross-BC shared tables.
6. **Background workers & daemons:** Give each BC's `consumer.Daemon` or outbox forwarder a dedicated login role (`<bc>_worker` inheriting `<bc>_rw` only—PgBouncer transaction-pooling safe) rather than sharing `app_rw`. Supervise multiple per-BC daemons with `errgroup.WithContext` and `WaitReady`.
7. **Reference templates:** Read [`references/pg-roles.md`](references/pg-roles.md) for the out-of-band `LOGIN` role provisioning pattern, zero-credential schema/grant bootstrap SQL, `RoleScopedPool` `TxBeginner` wrapper, and multi-BC worker supervision example.
