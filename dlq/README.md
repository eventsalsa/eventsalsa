# eventsalsa/dlq

Standalone PostgreSQL-backed dead-letter queue module for Go (`eventsalsa.dev/dlq`).

## Layout

- `eventsalsa.dev/dlq` — pure standard-library domain types, sentinel errors, lifecycle options, `Redriver` interface, and passive `Observer` telemetry contracts.
- `eventsalsa.dev/dlq/postgres` — `pgx/v5` `DLQ` implementation with PgBouncer transaction-pooling safety, two-phase redrive leases, single-transaction `RedriveTx`, atomic resolve/discard archival, subject-based payload scrubbing, and bounded archive purging.
- `eventsalsa.dev/dlq/migrations` — SQL DDL generator for the unpartitioned `dlq_entries` table and optional range-partitioned `dlq_archive` table (`none`, `native`, `partman`).
- `eventsalsa.dev/dlq/cmd/migrate-gen` — CLI wrapper around `eventsalsa.dev/dlq/migrations`.
- `eventsalsa.dev/dlq/examples` — standalone runnable example module (`basic`, `consumerhook`, and `watermillhook`).

## Quick Start

Generate migrations:

```bash
go run eventsalsa.dev/dlq/cmd/migrate-gen -output migrations -filename init_dlq.sql
```

Generate monthly `pg_partman`-managed archive partitions with retention:

```bash
go run eventsalsa.dev/dlq/cmd/migrate-gen \
  -output migrations \
  -filename init_dlq.sql \
  -partition-strategy partman \
  -partition-interval "1 month" \
  -initial-partitions 4 \
  -retention "90 days"
```
