---
name: eventsalsa-event-sourcing
addon: event-sourcing
summary: store concurrency/partitioning, directory-versioned eventmap-gen upcasting, self-contained events, snapshots
description: Model immutable event streams with eventsalsa/store, schema evolution (eventmap-gen), check-events, and snapshot adapters.
---

# Event Sourcing, Evolution & Snapshots (`store`, `snapshot`)

Applies when persisting domain state as append-only event streams with `eventsalsa/store` (and optionally `eventsalsa/snapshot`).

1. **OCC & numeric range partitioning (`eventsalsa/store`):** Use `NoStream()`, `Exact(n)`, or `Any()` with `events` partitioned strictly by numeric `global_position` (`store/cmd/migrate-gen`, keeping `stream_heads` unpartitioned for OCC). Align `migrations.Config` table names with `storepostgres.StoreConfig`; readers advance behind `pg_snapshot_xmin` ordered by `(transaction_id, global_position)`.
2. **Schema evolution (`eventmap-gen` & `forge check-events`):** Organize domain events in directory-versioned packages (`events/v1`, `v2`, ...) reusing canonical struct names, and run `go run eventsalsa.dev/store/cmd/eventmap-gen` (omit `-module`). Keep committed `vN` structs immutable, evolve via `v(N+1)` + persistence upcasting into latest `vN`, and verify with `forge check-events -dir . -against main` (pass `-discovery eventmap-gen` for strict `eventmap-gen`-only discovery without folder guessing).
3. **Self-contained domain events:** Include all module-owned attributes needed by projections and that module's outbound contracts directly on domain events rather than patching missing aggregate fields from read models during publishing.
4. **Snapshots (`eventsalsa/snapshot`):** Ensure an earlier migration runs `CREATE SCHEMA IF NOT EXISTS` before `snapshot/migrations`. Configure `Version` checks and run `PayloadTransformer`s outside schema versioning (`Load`: `Transformers.Restore` -> `Upcasters` `v -> v+1` over plaintext bytes -> `Codec.Decode`). CQRS snapshot adapters wrap saves in savepoints by default (`FailOnSnapshotSaveError: false`); avoid unbatched `DELETE FROM snapshots WHERE schema_version < ...` (pins `pg_snapshot_xmin`).
