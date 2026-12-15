---
title: Snapshot
description: Accelerate event stream rehydration with disposable PostgreSQL snapshots, schema upcasters, and payload transformers in eventsalsa.dev/snapshot.
---

`eventsalsa.dev/snapshot` provides generic (`[T any]`), PostgreSQL-backed stream state snapshotting for event-sourced systems in Go.

When an aggregate stream accumulates hundreds or thousands of events, replaying history from version `1` on every command load adds latency and database I/O. Pairing `eventsalsa.dev/snapshot` with [`eventsalsa.dev/store`](../store/) lets your application load the latest valid snapshot at version `S`, replay only the subsequent delta events (`S + 1 .. head`), and fall back transparently to full log replay whenever a snapshot is missing or invalid.

Snapshots are strictly **derived, disposable cache data**. The event stream in `eventsalsa.dev/store` remains the sole source of truth, and every `snapshot.Repository` operation participates cleanly in caller-owned `pgx.Tx` transactions.

## Package layout

| Package | Responsibility |
| --- | --- |
| `eventsalsa.dev/snapshot` | Generic `Repository[T]`, `Store` and `Codec[T]` interfaces, `Policy` rules, `Upcaster` chains, and `PayloadTransformer`s (`Gzip`) |
| `eventsalsa.dev/snapshot/postgres` | PostgreSQL `Store` implementation (`Get` / `Put` over `pgx.Tx` with version monotonicity) |
| `eventsalsa.dev/snapshot/migrations` | Programmatic PostgreSQL DDL generator (`GeneratePostgres`) and embedded SQL (`FS`) |
| `eventsalsa.dev/snapshot/cmd/migrate-gen` | CLI tool generating `snapshots` table SQL migrations |

## Installation

Add `eventsalsa.dev/snapshot` alongside `eventsalsa.dev/store` and `pgx/v5` (`Go 1.27.4+`):

```bash
go get eventsalsa.dev/snapshot
go get eventsalsa.dev/store
go get github.com/jackc/pgx/v5
```

## Database migration

The PostgreSQL snapshot store persists rows in a dedicated `snapshots` table keyed by `(stream_type, stream_id, schema_version)`. Generate the migration SQL using `migrate-gen`:

```bash
go run eventsalsa.dev/snapshot/cmd/migrate-gen -output migrations
```

You can also fix the filename or customize the table name from CLI flags:

```bash
go run eventsalsa.dev/snapshot/cmd/migrate-gen \
  -output migrations \
  -filename 002_snapshots.sql \
  -snapshots-table snapshots
```

This emits the following PostgreSQL DDL:

```sql
CREATE TABLE IF NOT EXISTS snapshots (
    stream_type TEXT NOT NULL,
    stream_id TEXT NOT NULL,
    stream_version BIGINT NOT NULL,
    schema_version INT NOT NULL,
    payload BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    PRIMARY KEY (stream_type, stream_id, schema_version)
);
```

For Go-driven migration workflows, `eventsalsa.dev/snapshot/migrations` also exposes `migrations.DefaultConfig()`, `migrations.GeneratePostgres(&config)`, and the embedded default SQL in `migrations.FS`.

:::note
**Snapshots are safe to truncate or recreate**

Because the event store holds every committed fact, you can `TRUNCATE TABLE snapshots` or drop and recreate the table at any time without losing domain history. Missing or unreadable rows trigger automatic rehydration from event version `1`.
:::

## Quick start

### 1. Create the store and repository

Initialize `storepostgres.NewStore` and `snapshotpostgres.NewStore` once at startup, then construct a generic `*snapshot.Repository[T]` configured for one `StreamType`:

```go
package persistence

import (
	"fmt"

	"eventsalsa.dev/snapshot"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"
)

type UserState struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Version int64  `json:"version"`
}

// Apply updates domain state from an already-decoded domain event—the same
// replay method used when loading directly from eventsalsa.dev/store.
func (u *UserState) Apply(event any) error {
	switch e := event.(type) {
	case UserCreated:
		u.Name = e.Name
		u.Email = e.Email
	case UserEmailChanged:
		u.Email = e.Email
	default:
		return fmt.Errorf("unexpected user event %T", e)
	}
	return nil
}

func NewUserSnapshotRepo() (*snapshot.Repository[*UserState], error) {
	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	snapshotStore := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())

	return snapshot.NewRepository(eventStore, snapshotStore, snapshot.RepositoryConfig[*UserState]{
		StreamType:    "User",
		SchemaVersion: 1, // Must be >= 1
		Initializer: func(id string) *UserState {
			return &UserState{ID: id}
		},
		Apply: func(state *UserState, pe store.PersistedEvent) (*UserState, error) {
			ev, err := FromESEvent(pe)
			if err != nil {
				return nil, err
			}
			if err := state.Apply(ev); err != nil {
				return nil, err
			}
			state.Version = pe.StreamVersion
			return state, nil
		},
		Codec: snapshot.JSON[*UserState](),
	})
}
```

#### How `Initializer` and `Apply` relate to aggregate replay

If you are already replaying streams from [`eventsalsa.dev/store`](../store/#load-and-replay-with-generated-helpers), **`RepositoryConfig.Apply` is not a separate model or second replay implementation**—it is simply the persistence hook where `snapshot.Repository` hands each `store.PersistedEvent` back to your domain replay logic:

1. **Snapshot hit (delta replay):** `Repository.Load` restores the cached `T` saved at version `S`, fetches only events `S + 1 .. head`, and calls `Apply(state, pe)` once per new event in order.
2. **Snapshot miss or rejected snapshot (full replay):** `Repository.Load` calls `Initializer(id)` to construct a fresh zero-version `T`, reads from version `1`, and folds the stream through that exact same `Apply(state, pe)`.

Because `Apply` decodes `pe` with `FromESEvent(pe)` and delegates straight to `state.Apply(ev)` (or an immutable `Evolve(state, ev)` function), your domain aggregate stays untouched whether rehydrated from a snapshot or from version `1`.

:::note
- **Value and pointer types:** `Apply` receives `state T` and returns `(T, error)` so it works identically for pointer aggregates updated in place (`*UserState`) and immutable value structs returned by value (`UserState`).
- **Keep `Apply` deterministic:** `Repository.Load` may run `Apply` across a few delta events or an entire stream on fallback. Avoid generating timestamps, IDs, or side effects inside it.
:::

If you customize the PostgreSQL table name or attach structured logging, configure `snapshotpostgres.NewStoreConfig(...)`:

```go
snapshotStore := snapshotpostgres.NewStore(
	snapshotpostgres.NewStoreConfig(
		snapshotpostgres.WithSnapshotsTable("infra.snapshots"),
		snapshotpostgres.WithLogger(logger),
	),
)
```

Keep `migrations.Config.SnapshotsTable` and `WithSnapshotsTable(...)` aligned when overriding the default table name.

### 2. Load, append, and evaluate a snapshot policy

Inside your `pgx.Tx`, call `repo.Load` to obtain the latest valid snapshot plus any newer delta events, append new events with `store.Exact(res.StreamVersion)` (or `store.NoStream()` when `res.StreamVersion == 0`), and call `repo.Save` when `res.ShouldSnapshot` triggers:

```go
tx, err := db.Begin(ctx)
if err != nil {
	return err
}
defer tx.Rollback(ctx)

res, err := userRepo.Load(ctx, tx, userID)
if err != nil {
	return err
}

expected := store.NoStream()
if res.StreamVersion > 0 {
	expected = store.Exact(res.StreamVersion)
}

appendRes, err := eventStore.Append(ctx, tx, expected, newEvents)
if err != nil {
	return err
}

// Re-save a snapshot once every 100 events since the last snapshot.
if res.ShouldSnapshot(snapshot.EveryNEvents(100), int64(len(newEvents))) {
	if saveErr := userRepo.Save(ctx, tx, userID, appendRes.ToVersion(), updatedState); saveErr != nil {
		return saveErr
	}
}

return tx.Commit(ctx)
```

`Load` returns a `snapshot.Result[T]` (also aliased as `snapshot.LoadResult[T]`) exposing operational metrics alongside the rehydrated state:

| Field / Method | Meaning |
| --- | --- |
| `State` / `Data()` | Rehydrated stream state at `StreamVersion` |
| `StreamVersion` | Final stream version after replaying delta events |
| `SnapshotVersion` | Stream version of the loaded snapshot (`0` on miss or fallback) |
| `EventsReplayed` | Number of delta events fetched and applied after the snapshot |
| `SnapshotSchemaVersion` | Stored `schema_version` of the snapshot row (`0` on miss) |
| `SnapshotHit` | `true` if a valid snapshot (exact or upcasted) was used |
| `Upcasted` | `true` if the snapshot was migrated via configured `Upcasters` |

### Stream type matching and version parity guards

Two subtle guards help catch configuration drift early:

- **`StreamType` parity:** `Load` filters snapshots and events by `StreamType`. If `StreamType` does not match what the event writer recorded, `Load` finds no rows and returns `Initializer(id)` at `StreamVersion == 0` with `err == nil`.
- **State version verification (`Version`):** Optionally supply `Version func(state T) int64` on `RepositoryConfig[T]`. When set, `Save` verifies `Version(state) == version` before writing—and always checks that `version` exists in the event log—preventing stale or mismatched state from being persisted as a snapshot.

## Snapshot policies

A `snapshot.Policy` decides whether `Save` should run after appending events:

```go
type Policy func(streamVersionAtLoad, snapshotVersionAtLoad int64, appendedCount int64) bool
```

- **`snapshot.EveryNEvents(n)`**: Triggers when `(streamVersionAtLoad - snapshotVersionAtLoad) + appendedCount >= n` (returns `false` when `n <= 0`).
- **`snapshot.Never()`**: Always returns `false`, useful for read-only consumers or temporary feature flags.

## Codecs and payload transformers

### Serialization codecs (`Codec[T]`)

`Codec[T]` converts state `T` to and from bytes:

- **`snapshot.JSON[T]()`**: Default `encoding/json` codec handling both value and pointer types and honoring custom `json.Marshaler` / `json.Unmarshaler` implementations.
- **`snapshot.FuncCodec[T](encode, decode)`**: Custom binary or Protobuf codecs. Note that `Codec.Decode(streamID string, payload []byte)` receives the target `streamID` so custom codecs can validate embedded aggregate IDs against cross-stream transplants.

### Compression and encryption (`PayloadTransformer`)

`Transformers []snapshot.PayloadTransformer` wrap raw serialized payloads strictly **outside** schema versioning:

- On **`Save`**: transformers run forward (`0 .. N-1`), after `Codec.Encode`.
- On **`Load`**: transformers run in reverse (`N-1 .. 0`) to restore plaintext bytes *before* `Upcasters` and `Codec.Decode` execute.

Built-in and custom helpers include:

- **`snapshot.Gzip(level...)`**: Compresses snapshot bytes with `compress/gzip` (defaults to `gzip.DefaultCompression`).
- **`snapshot.FuncTransformer(transform, restore)`**: Wraps custom framing or [`eventsalsa.dev/encryption`](../encryption/) envelope encryption around serialized payloads.

:::tip
**Protecting PII inside snapshots**

If your stream state already stores field-level ciphertexts (as shown in the [Encryption](../encryption/) guide), `snapshot.JSON[T]()` preserves those ciphertexts automatically inside the snapshot row. Use a `PayloadTransformer` when you want full-payload compression (`snapshot.Gzip()`) or whole-snapshot envelope encryption at rest.
:::

## Schema evolution and rolling deploys

When your state struct changes shape cleanly across releases, you do not have to discard all cached snapshots or take downtime:

1. **Increment `SchemaVersion`** in `RepositoryConfig[T]` (e.g. from `1` to `2`).
2. **Add sequential `Upcasters`** (`map[int]snapshot.Upcaster`), where key `v` transforms plaintext bytes from schema version `v` to `v + 1`:

```go
cfg := snapshot.RepositoryConfig[*UserState]{
	StreamType:    "User",
	SchemaVersion: 2,
	// Initializer, Apply, Codec ...
	Upcasters: map[int]snapshot.Upcaster{
		1: func(fromVer int, payload []byte) ([]byte, error) {
			var raw map[string]any
			if err := json.Unmarshal(payload, &raw); err != nil {
				return nil, err
			}
			// Populate new field expected by SchemaVersion 2.
			raw["tier"] = "standard"
			return json.Marshal(raw)
		},
	},
}
```

### How multi-version deployments interact

Because the `snapshots` primary key is **`(stream_type, stream_id, schema_version)`**:

- Existing `v1` pods query `schema_version <= 1` and read/write `schema_version = 1` rows.
- Newly deployed `v2` pods query `schema_version <= 2` (taking the highest row), restore any transport transformers, upcast `1 -> 2` in memory on the fly, replay delta events, and write new `schema_version = 2` rows without overwriting `v1` rows needed during a canary or rollback.
- `postgres.Store.Put` uses `WHERE EXCLUDED.stream_version >= snapshots.stream_version` on conflict so concurrent older writers cannot regress a newer snapshot version for the same schema.

### Fallback vs. fail-fast on corrupt snapshots

By default (`FailOnCorruptSnapshot: false`), if restoring a transformer, finding an upcaster step, running an upcaster, or decoding the payload fails, `Repository.Load`:

1. Logs the error (if `Logger` is configured) and invokes `OnSnapshotRejected(ctx, streamID, reason, err)` if supplied.
2. Discards the snapshot cleanly and replays the full stream from version `1`.

Set `FailOnCorruptSnapshot: true` if corrupt payloads should surface as hard errors rather than triggering full replays.

### Managing retired schema versions

Once older application releases and their rollback windows are retired, think carefully before running broad table-wide cleanup queries:

:::caution
Avoid running unbatched full-table deletes such as `DELETE FROM snapshots WHERE schema_version < ...` in production:

1. Because the primary key is `(stream_type, stream_id, schema_version)`, filtering solely by `schema_version` scans the table without index locality.
2. One large `DELETE` causes WAL spikes, heavy table bloat, and a long-running transaction XID that pins PostgreSQL's visibility horizon (`pg_snapshot_xmin`)—stalling global event log readers such as [`eventsalsa.dev/consumer`](../consumer/).
3. Deleting older `schema_version` rows unconditionally also wipes cached state for cold streams that haven't yet written a snapshot under the new `SchemaVersion`, triggering unnecessary full-history replays when those streams next load.
:::

Safer approaches in production:

- **Roll forward lazily:** In most systems, keeping one older row on inactive streams is modest in storage while active streams overwrite/populate `schema_version = N+1` naturally on traffic.
- **Prune in small key-bounded batches (or by superseding version):** If storage reclamation is necessary, remove rows in small per-transaction batches (stepping over `(stream_type, stream_id)` ranges or deleting only rows where a newer `schema_version` row already exists for that stream) with short pauses between batches so WAL generation, autovacuum, and `pg_snapshot_xmin` stay healthy.
- **Planned full reset:** If you intentionally want to rebuild all snapshots after a major schema change in maintenance/staging, `TRUNCATE TABLE snapshots` reclaims space immediately and lets `Repository.Load` regenerate rows cleanly on demand.

## Event log contiguity and head verification

`Repository.Load` protects against orphan or phantom snapshots written ahead of the event log:

- **When `EventsReplayed > 0`:** Finding events after `SnapshotVersion` proves version `S` sits inside the contiguous stream history.
- **When `EventsReplayed == 0` (snapshot at head):** An empty delta read (`from = S + 1`) alone cannot prove version `S` actually exists in `events`. `Repository.Load` performs a single-event read (`ReadStream(..., S, S)`) to confirm version `S` is present; if missing, it triggers `OnSnapshotRejected` and replays from version `1`.

If you physically truncate or archive older events from `events`, prune snapshots older than that retention horizon at the same time so head verification stays consistent.

## Using snapshots with `eventsalsa.dev/cqrs` and examples

- **Full runnable example:** Explore [`snapshot/examples/basic`](https://github.com/eventsalsa/eventsalsa/tree/main/snapshot/examples/basic) for an end-to-end walkthrough of empty loads, incremental appends, saving snapshots, delta hits, and schema version fallback.
- **High-level CQRS integration:** [`eventsalsa.dev/cqrs/persistence/postgres`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/persistence/postgres) provides `NewSnapshotAdapter` (narrow transactions) and `NewTxSnapshotAdapter` (wide transactions) with savepoint isolation around snapshot writes, demonstrated in [`cqrs/examples/with-event-sourcing/iteration-4`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-4).
