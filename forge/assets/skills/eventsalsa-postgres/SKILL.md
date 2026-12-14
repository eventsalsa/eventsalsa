---
name: eventsalsa-postgres
description: Wire store, directory-versioned eventmap-gen codecs & upcasters, snapshot v1->v2 upcasting, consumer projections/relays, and cqrs/persistence/postgres in infra/.
---

# PostgreSQL Storage, Upcasting, Projections & CQRS Infrastructure

Place all persistence, checkpointing, and CQRS wiring inside `internal/<module>/infra/...` and `bootstrap/`, never inside `domain/`.

## 1. Directory-Versioned `eventmap-gen` & Schema Upcasting (`eventsalsa/store`)

- Organize domain events in `internal/<module>/domain/events/v1/<event>.go`, `v2/<event>.go`, etc.
- Generate codecs with `//go:generate go run eventsalsa.dev/store/cmd/eventmap-gen -input ../../domain/events -output ./generated` inside `internal/<module>/infra/persistence/`. Prefer `go run` over stale globally installed binaries, and omit `-module` so `eventmap-gen` resolves the module path from `go.mod`.
- Note: `eventsalsa/store`, `consumer`, and `cqrs/persistence/postgres` use Go 1.27's stdlib `"uuid"` package (not `github.com/google/uuid`).
- Implement `upcast.go` in `internal/<module>/infra/persistence/` wrapping `generated.FromESEvent` to upgrade historical `v1.*` domain events into the latest `vN.*` structs on decode so `domain.Evolve*`, inline projections, and outbox relays consume only the latest schema version.
- Keep PostgreSQL migrations generated with `store/cmd/migrate-gen`, `snapshot/cmd/migrate-gen`, `consumer/cmd/migrate-gen`, and `encryption/cmd/migrate-gen` in `infra/persistence/migrations/`. `snapshot` and `encryption` migration SQL omits `CREATE SCHEMA IF NOT EXISTS`, so ensure an earlier `001_schema.sql` migration creates `<module>` first.

## 2. Aggregate Command Handlers & Snapshots (`cqrs/persistence/postgres`)

- Split `internal/<module>/infra/cqrs/` into one file per command or query handler (`<command_or_query>.go`).
- Wire `cqrspostgres` with `domain.Initial*(streamID string)`, `domain.Evolve*`, and attach `command.RetryMiddleware` configured with `RetryIf: cqrspostgres.IsConcurrencyConflict` in `bootstrap/`.
- When configuring `cqrspostgres.SnapshotConfig`, set `SchemaVersion` and populate `Upcasters` (`map[int]snapshot.Upcaster`) to upgrade persisted v1 JSON snapshots before unmarshaling into the current aggregate struct. Under `snapshot.EveryNEvents(N)`, historical `schema_version=1` snapshot rows coexist alongside `schema_version=2` rows (upgraded in memory immediately on load; persisted as `schema_version=2` once `N` additional events accumulate).
- For `@pii`-encrypted events (`cqrspostgres.EventCodec` receives no `pgx.Tx`), hold `*pgxpool.Pool` in the codec for `encryption/postgres.Store` lookups and expose a separate non-PII summary decoder for inline projections.
- If persistence audit logs need caller/actor provenance without adding fields to domain event structs, extract the edge principal from `ctx` inside the module's own `EventCodec.Encode(ctx, ...)` implementation (which already receives the dispatch `context.Context`) and write it into `store.Event.Metadata`.

## 3. Single Atomic Write Boundary, Projectors & Reactors (`consumer`)

- **Transactional write invariant:** All domain state mutations commit atomically inside `cqrspostgres` command execution (`Decide*` + same-`pgx.Tx` inline projections); read-model projections advance strictly inside their `consumer` lifecycle. Inbound ACLs (`infra/subscribers/`) remain pure `command.Bus` translators with no `infra/persistence`, `store`, `consumer`, or SQL driver imports (`FORGE007`). Any cross-message fact needed downstream enters via a command and settles inside the event stream.
- **Self-contained event derivation:** Both projectors (`infra/projections/`) and relays/reactors (`infra/reactors/`) derive their outputs strictly from settled `store.PersistedEvent` records (`DecodeEvent`), keeping `infra/reactors/` free of `infra/projections` and direct SQL database imports (`FORGE008`) so projections rebuild cleanly from history and outbound relays never depend on mutable read models.
- **Inline projectors** (`cqrspostgres` / `WrapInlineProjection`) update read-model tables inside the same PostgreSQL transaction as `Append` (strong consistency for immediate read-after-write APIs).
- **Async projectors & reactors** use `eventsalsa.dev/consumer` (`Registry`, PostgreSQL MVCC visibility-horizon checkpointing, leader election, and poison/DLQ failure policies):
  - **Projectors** implement `TxProjection`, `TxBatchProjection`, `DetachedProjection`, or `DetachedBatchProjection` for deterministic read-model updates (`choreo` records them as `KindProjection` with `delivery: "async"`).
  - **Reactors** implement `Reactor` for side-effecting outbound publishing, notifications, or downstream command dispatches (`choreo` records them as `KindReactor`). When attaching a new side-effecting `Reactor` to an existing database that must not replay historical events, register it with `consumer.WithStartFromHead()` or `consumer.WithStartFromCursor(...)`.
- Pass the raw `*storepostgres.Store` to `consumer.New` (not `choreo/trace.WrapEventStore`), passing wrapped stores only to `cqrspostgres`. Always update `consumer.OnEventTypes(...)` filters when adding new domain event types.
- When running multiple concurrent `consumer.Daemon` instances (especially under constrained `GOMAXPROCS`), size `pgxpool` `MaxConns >= 24` to avoid connection starvation.
- Keep `internal/<module>/infra/persistence` isolated from `projections`, `reactors`, `messaging`, and `subscribers` (`FORGE006`).
