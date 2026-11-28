---
title: Snapshot
description: Accelerate event stream rehydration with disposable PostgreSQL snapshots, schema upcasters, and payload transformers in eventsalsa/snapshot.
---

`eventsalsa/snapshot` provides generic (`[T any]`), PostgreSQL-backed stream state snapshotting for event-sourced systems in Go.

When an aggregate stream accumulates hundreds or thousands of events, replaying history from version `1` on every command load adds latency and database I/O. Pairing `eventsalsa/snapshot` with [`eventsalsa/store`](../store/) lets your application load the latest valid snapshot at version `S`, replay only the subsequent delta events (`S + 1 .. head`), and fall back transparently to full log replay whenever a snapshot is missing or invalid.

Snapshots are strictly **derived, disposable cache data**. The event stream in `eventsalsa/store` remains the sole source of truth, and every `snapshot.Repository` operation participates cleanly in caller-owned `pgx.Tx` transactions.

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
package main

import (
	"encoding/json"

	"eventsalsa.dev/snapshot"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"
)

type UserState struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func newUserSnapshotRepo() (*snapshot.Repository[*UserState], error) {
	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	snapshotStore := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())

	return snapshot.NewRepository(eventStore, snapshotStore, snapshot.RepositoryConfig[*UserState]{
		StreamType:    "User",
		SchemaVersion: 1, // Must be >= 1
		Initializer: func(id string) *UserState {
			return &UserState{ID: id}
		},
		Apply: func(state *UserState, event store.PersistedEvent) (*UserState, error) {
			switch event.EventType {
			case "UserCreated":
				var p struct {
					Name  string `json:"name"`
					Email string `json:"email"`
				}
				if err := json.Unmarshal(event.Payload, &p); err != nil {
					return nil, err
				}
				state.Name = p.Name
				state.Email = p.Email
			}
			return state, nil
		},
		Codec: snapshot.JSON[*UserState](),
	})
}
```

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

:::tip
To avoid manual JSON unmarshaling and string type-switches inside `Apply`, generate typed `store` converters with [`eventmap-gen`](../store/#mapping-domain-events-with-eventmap-gen).
:::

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
- **`snapshot.FuncTransformer(transform, restore)`**: Wraps custom framing or [`eventsalsa/encryption`](../encryption/) envelope encryption around serialized payloads.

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

### Cleaning up retired schema versions

Once older application versions are retired, you can reclaim space for old schema versions:

```sql
DELETE FROM snapshots WHERE schema_version < $1;
```

:::caution
Deleting rows for older schema versions trades away instant snapshot-assisted rollbacks to those retired releases; if a rollback occurs afterwards, those pods fall back cleanly to full event replay.
:::

## Event log contiguity and head verification

`Repository.Load` protects against orphan or phantom snapshots written ahead of the event log:

- **When `EventsReplayed > 0`:** Finding events after `SnapshotVersion` proves version `S` sits inside the contiguous stream history.
- **When `EventsReplayed == 0` (snapshot at head):** An empty delta read (`from = S + 1`) alone cannot prove version `S` actually exists in `events`. `Repository.Load` performs a single-event read (`ReadStream(..., S, S)`) to confirm version `S` is present; if missing, it triggers `OnSnapshotRejected` and replays from version `1`.

If you physically truncate or archive older events from `events`, prune snapshots older than that retention horizon at the same time so head verification stays consistent.

## Using snapshots with `eventsalsa/cqrs` and examples

- **Full runnable example:** Explore [`snapshot/examples/basic`](https://github.com/eventsalsa/eventsalsa/tree/main/snapshot/examples/basic) for an end-to-end walkthrough of empty loads, incremental appends, saving snapshots, delta hits, and schema version fallback.
- **High-level CQRS integration:** [`eventsalsa.dev/cqrs/persistence/postgres`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/persistence/postgres) provides `NewSnapshotAdapter` (narrow transactions) and `NewTxSnapshotAdapter` (wide transactions) with savepoint isolation around snapshot writes, demonstrated in [`cqrs/examples/with-event-sourcing/iteration-4`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-4).
