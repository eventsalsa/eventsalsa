---
name: eventsalsa-query-builder
description: Interpret dynamic, filtered, sorted, or paginated read-model queries safely using parameterized SQL query builders (Squirrel recommended) inside read-side query.Bus handlers.
---

# Dynamic Read Query Building (`eventsalsa-query-builder`)

Interprets dynamic, optional-filter, sorted, or paginated read-model queries (`projection` read surfaces) safely in Go without hand-concatenated SQL. Keep simple static lookups as plain parameterized SQL; adopt a composable query builder (recommended: **Squirrel**, `github.com/Masterminds/squirrel`) when conditional filters, joins, dynamic sort keys, or pagination make static SQL brittle.

## 1. Read-Side Scope & Bounded-Context Isolation

- **Query side only:** Restrict dynamic query builders strictly to read-side `query.Bus` handlers querying read models or projections. Never use a query builder to evaluate write invariants, load aggregates for mutation, or bypass command/domain boundaries.
- **Explicit read-only execution:** Execute built queries inside explicit read-only transactions (`pgx.ReadOnly`) or direct read pools, passing `pgx.Tx` explicitly when composed with other reads.
- **Schema-qualified BC ownership:** Schema-qualify every table reference (`<bc>.<table>`) and never join across another bounded context's private tables.

## 2. Parameterization, Allowlists & Safe Predicates

- **Positional parameters & error checks:** Configure the builder for PostgreSQL positional placeholders (`$1, $2, ...`), bind every caller value as a parameter, and always check the builder's SQL-generation error before executing the query. Never concatenate untrusted input into SQL text or expression strings.
- **`LIKE` / `ILIKE` wildcard hygiene:** Escape literal wildcard metacharacters (`\`, `%`, `_`) in caller search text and declare an explicit `ESCAPE '\'` clause on pattern predicates.
- **Allowlisted SQL identifiers:** Query builders do not parameterize column names, sort directions, or join targets. Map every caller sort or filter key through an explicit static allowlist (`switch` or constant map) and fail loudly on unknown keys—never pass caller strings directly into `ORDER BY`, `SELECT`, or `GROUP BY`.

## 3. Bounded Pagination & Confidentiality

- **Bounded deterministic pagination:** Validate and cap caller page sizes server-side before building `LIMIT` / `OFFSET` (never expose unbounded list queries, and reject negative values before unsigned conversion). Prefer keyset pagination over deep `OFFSET` on large datasets, and always append a unique deterministic tie-breaker column (such as `id ASC` or `id DESC`) to `ORDER BY` so pages never skip or duplicate rows. When returning a separate total count, reuse the exact same predicate helper so filters never drift.
- **Encrypted fields:** Filter encrypted attributes solely via canonicalized HMAC blind-index columns (`*_bidx`), never ciphertext columns (see `eventsalsa-encryption`), and memoize DEK sessions per batch when hydrating decrypted list rows.
- **Reference example:** Read [`references/squirrel.md`](references/squirrel.md) for verified PostgreSQL Squirrel (`PlaceholderFormat(sq.Dollar)`), escaped `ILIKE`, allowlisted `ORDER BY`, `COUNT(*)` reuse, and keyset pagination snippets.
