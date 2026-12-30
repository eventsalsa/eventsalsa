---
name: eventsalsa-query-builder
description: Interpret complex or dynamic SQL queries safely on both read-side query.Bus handlers and write-side State-Based repositories using parameterized query builders (Squirrel recommended).
---

# Dynamic SQL Query Building (`eventsalsa-query-builder`)

Interprets dynamic, optional-filter, sorted, or paginated read-model queries (`query.Bus`) and complex conditional `INSERT` / `UPDATE` / `DELETE` persistence queries on State-Based aggregates (`eventsalsa-state-based`) safely in Go without hand-concatenated SQL. Keep simple static queries as plain parameterized SQL; adopt a composable query builder (recommended: **Squirrel**, `github.com/Masterminds/squirrel`) when conditional filters, joins, dynamic column sets, sorting, or pagination make static SQL brittle.

## 1. Scope, Transactions & Bounded-Context Isolation

- **Read side (`query.Bus`):** Execute dynamic read queries inside explicit read-only transactions (`pgx.ReadOnly`) or direct read pools, passing `pgx.Tx` explicitly when composed with other reads. Never use read-model queries to evaluate write invariants.
- **Write side (State-Based repositories):** Inside `<ctx>/infra/persistence`, use a query builder when conditional updates or multi-row child mutations inside an aggregate's explicit write transaction (`pgx.Tx`) outgrow static SQL. Keep all domain decisions in pure `<ctx>/domain` deciders, preserve single-aggregate atomicity, and always enforce optimistic concurrency (`WHERE id = $1 AND version = $N`, mapping 0-row updates to `persistence.ErrConcurrencyConflict`)—never bypass `command.Bus` or mutate across aggregate boundaries.
- **Schema-qualified BC ownership:** Schema-qualify every table reference (`<bc>.<table>`) and never join or mutate another bounded context's private tables.

## 2. Parameterization, Allowlists & Safe Predicates

- **Positional parameters & error checks:** Configure the builder for PostgreSQL positional placeholders (`$1, $2, ...`), bind every caller value as a parameter, and always check the builder's SQL-generation error before executing the query. Never concatenate untrusted input into SQL text or expression strings.
- **`LIKE` / `ILIKE` wildcard hygiene:** Escape literal wildcard metacharacters (`\`, `%`, `_`) in caller search text and declare an explicit `ESCAPE '\'` clause on pattern predicates.
- **Allowlisted SQL identifiers:** Query builders do not parameterize column names, sort directions, `SET` targets, or join targets. Map every caller sort, filter, or mutable column key through an explicit static allowlist (`switch` or constant map) and fail loudly on unknown keys—never pass caller strings directly into `ORDER BY`, `SELECT`, `GROUP BY`, or `SET`.

## 3. Bounded Pagination & Confidentiality

- **Bounded deterministic pagination:** Validate and cap caller page sizes server-side before building `LIMIT` / `OFFSET` (never expose unbounded list queries, and reject negative values before unsigned conversion). Prefer keyset pagination over deep `OFFSET` on large datasets, and always append a unique deterministic tie-breaker column (such as `id ASC` or `id DESC`) to `ORDER BY` so pages never skip or duplicate rows. When returning a separate total count, reuse the exact same predicate helper so filters never drift.
- **Encrypted fields:** Filter encrypted attributes solely via canonicalized HMAC blind-index columns (`*_bidx`), never ciphertext columns (see `eventsalsa-encryption`), and memoize DEK sessions per batch when hydrating decrypted list rows.
- **Reference example:** Read [`references/squirrel.md`](references/squirrel.md) for verified PostgreSQL Squirrel (`PlaceholderFormat(sq.Dollar)`), read-side (`SELECT`, escaped `ILIKE`, allowlisted `ORDER BY`, `COUNT(*)`, keyset), and write-side State-Based OCC `UPDATE` snippets.
