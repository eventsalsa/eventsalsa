---
name: eventsalsa-event-sourcing
addon: event-sourcing
summary: store concurrency/partitioning, directory-versioned eventmap-gen upcasting, self-contained events, snapshots
description: Model immutable event streams with eventsalsa/store, schema evolution (eventmap-gen), check-events, and snapshot adapters.
---

# Event Sourcing, Evolution & Snapshots (`store`, `snapshot`)

Applies when persisting domain state as append-only event streams with `eventsalsa/store` (and optionally `eventsalsa/snapshot`).

1. **OCC & numeric range partitioning (`eventsalsa/store`):** Use `NoStream()`, `Exact(n)`, or `Any()` with `events` partitioned by numeric `global_position` (`store/cmd/migrate-gen`, invoked manually as a one-off SQL scaffold rather than via `//go:generate`, keeping `stream_heads` unpartitioned for OCC). Align `migrations.Config` table names with `storepostgres.StoreConfig`; readers advance behind `pg_snapshot_xmin` ordered by `(transaction_id, global_position)`. Match any `pg_partman` cadence, premake window, or archive/drop retention rules declared in `specs/**/infra.md`.
2. **Schema evolution (`eventmap-gen` & `eventsalsa check-events`):** Organize domain events in directory-versioned packages (`events/v1`, `v2`, ...) reusing canonical struct names. Anchor codec generation in the persistence adapter with a committed `//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input <rel-path-to-domain-events> -output . -package <pkg>` directive (omitting `-module` so `eventmap-gen` derives the full import path from `go.mod`), and regenerate via `go generate ./...`. Keep committed `vN` structs immutable, decode historical versions via `FromESEventAs[any]` and upcast `v1 -> vN` inside `EventCodec.Decode`, and verify with `eventsalsa check-events -dir . -against main` (`-discovery eventmap-gen` for strict `eventmap-gen`-only discovery).
3. **Self-contained domain events:** Include all module-owned attributes needed by projections and that module's outbound contracts directly on domain events rather than patching missing fields from read models during publishing.
4. **Snapshots (`eventsalsa/snapshot`):** Ensure an earlier migration runs `CREATE SCHEMA IF NOT EXISTS` before `snapshot/migrations`. Configure `Version` checks and run `PayloadTransformer`s outside schema versioning (`Load`: `Transformers.Restore` -> `Upcasters` `v -> v+1` over plaintext bytes -> `Codec.Decode`), honoring any KMS/KEK or snapshot retention overrides in `specs/**/infra.md`. CQRS snapshot adapters wrap saves in savepoints by default (`FailOnSnapshotSaveError: false`); avoid unbatched `DELETE FROM snapshots WHERE schema_version < ...` which pins `pg_snapshot_xmin`.
