---
name: eventsalsa-event-sourcing
description: Interpret aggregates, versioned events, projections, and reactors as append-only Event-Sourced streams using eventsalsa/store, snapshot, cqrs/persistence/postgres, and consumer.
---

# Event-Sourced Persistence & Consumers (`eventsalsa-event-sourcing`)

Interprets tactical aggregates, events, inline/async projections, and reactive policies as append-only PostgreSQL event streams (`eventsalsa.dev/store`, `snapshot`, `cqrs/persistence/postgres`, `consumer`). Choose Event Sourcing when full audit history, temporal replay, or rebuilding multiple projections from immutable facts matters.

## 1. Event Store, Schema Evolution & Partitioning

- **Append-only OCC & optional partitioning:** Guard writes with optimistic stream versions (`NoStream`, `Exact`, `Any`) against an unpartitioned `stream_heads` table. Default `events` to unpartitioned; opt into numeric range partitioning on `global_position` and retention windows only when specified in `specs/**/infra.md`.
- **Immutable directory-versioned events:** Place events under `events/vN/` reusing canonical struct names, keep committed `vN` structs immutable, and make domain events self-contained so projections and outbound contracts never patch missing fields from read models.
- **Reproducible event mapping & typed decoding:** Pin `eventmap-gen` via `go.mod` `tool` directives and commit `//go:generate` directives inside `<ctx>/infra/persistence/` (passing one comma-separated `-custom` flag for encrypted fields and `-upcast` for evolved versions). Decode persisted events in projections through the generated mapping/decoder/codec and type-switch on concrete Go types rather than raw event-type string switches or ad-hoc JSON unmarshaling, which drift across schema evolution and bypass field encryption. Run one-off migration generators manually using module-qualified paths so similarly named `cmd/migrate-gen` tools never collide.

## 2. Snapshots & Transaction Ownership

- **Snapshots:** Wire **both** load and save for every `snapshot every N` aggregate. Match `SchemaVersion` checks, compress before encrypting (see `eventsalsa-encryption`), purge snapshots via `snapshot.Store.Delete` when deleting a stream, and avoid unbatched bulk deletes that pin `pg_snapshot_xmin`. Snapshot saves fail loudly and roll back atomically by default (`BestEffortSnapshotSave: false`); opting into best-effort requires an error sink (`Logger` or `OnSnapshotSaveError`) and never swallows context, DB/network, version-mismatch, or fatal errors.
- **Explicit `DBTX` & transaction boundaries:** Use `cqrspostgres.NewEventRepository` and `NewSnapshotAdapter` for standard commands (short read tx released before deciding, short write tx for append + inline projections + snapshot save). For lifecycle handlers requiring extra in-transaction SQL (key creation, erasure cleanup, cross-stream checks) or post-commit steps (cache invalidation), open one explicit `cqrspostgres.InTx` directly rather than adding generic hook wrappers or context-carried transactions. Auxiliary codec queries must use the passed `DBTX` directly.

## 3. Projections, Reactors & Operational Hygiene

- **Inline projections:** Keep synchronous inline projections idempotent (`WHERE version < $N`) inside the append transaction.
- **Async projections vs. reactors:**
  - *Async projections:* Start from the beginning so read models rebuild deterministically from history (transactional checkpoints for PostgreSQL read stores; detached with optional partial batch commit for external stores).
  - *Reactive handlers (`Reactor` / `TxReactor`):* Start from head and await `Daemon.WaitReady` before seeding traffic. Use `Reactor` for detached per-event policy dispatch, relays, or outbound calls; use `TxReactor` strictly for fast local SQL (such as transactional command outboxes or policy state) committed atomically with the checkpoint—never network I/O or direct `command.Bus.Dispatch` inside `TxReactor` (`TxReactor` defaults to `FailurePolicyFailFast`; pass `WithMaxRetries(n)` or `WithFailurePolicy(consumer.FailurePolicyRetry)` when retries are desired).
- **Failure classification & poison handling:** Classify errors explicitly (`failure.Retryable` / `failure.Permanent`), configure bounded retries and poison handlers per `specs/**/infra.md`, and keep stream/event filters aligned as aggregates or events evolve.
- **Per-BC daemon isolation:** Schema-qualify `consumer_*` tables per bounded context (`<bc>.consumer_*`) when running separate stores, and never share the same consumer tables across daemons with different handler registries. Run every daemon from a real `cmd/` entrypoint (per `eventsalsa-boundaries`).
- **PgBouncer & pool sizing:** Avoid prepared-statement caching under transaction pooling; use lease election + poll dispatch (or a dedicated session connection for `LISTEN`). Size pools above `NumDaemons * (1 + max concurrent handlers)` plus API/test headroom and set `idle_in_transaction_session_timeout` so idle transactions never pin `pg_snapshot_xmin`.
- **Reference example:** Read [`references/event-sourcing.md`](references/event-sourcing.md) for verified `go.mod` tool pins, `cqrspostgres` wiring, and `consumer.New` setup.
