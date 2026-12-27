---
title: Snapshot
description: Accelerate event stream rehydration with disposable PostgreSQL snapshots, schema upcasters, and payload transformers in eventsalsa.dev/snapshot.
---

`eventsalsa.dev/snapshot` provides generic (`[T any]`), PostgreSQL-backed stream state snapshotting for event-sourced systems in Go.

When an aggregate stream accumulates hundreds or thousands of events, replaying history from version `1` on every command load adds latency and database I/O. Pairing `eventsalsa.dev/snapshot` with [`eventsalsa.dev/store`](../store/) lets your application load the latest valid snapshot at version `S`, replay only the subsequent delta events (`S + 1 .. head`), and fall back transparently to full log replay whenever a snapshot is missing or invalid. See [Understanding event sourcing: Snapshots](../../event-sourcing/understanding-event-sourcing/#snapshots) for the conceptual overview.

Snapshots are strictly **derived, disposable cache data**. The event stream in `eventsalsa.dev/store` remains the sole source of truth, and every `snapshot.Repository` operation participates cleanly in caller-owned `pgx.Tx` transactions.

## Package layout

| Package | Responsibility |
| --- | --- |
| `eventsalsa.dev/snapshot` | Generic `Repository[T]`, `PayloadMeta`, `ErrCorruptSnapshot`, `Store`, `Codec[T]` (`JSON`, `FuncCodec`, `PureCodec`), `Policy` rules, `Upcaster` chains, and `PayloadTransformer`s (`Gzip`, `FuncTransformer`, `PureTransformer`) |
| `eventsalsa.dev/snapshot/postgres` | PostgreSQL `Store` implementation (`Get` / `Put` / `Delete` over `pgx.Tx` with version monotonicity) |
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

    PRIMARY KEY (stream_type, stream_id, schema_version),
    CHECK (stream_version > 0),
    CHECK (schema_version > 0)
);
```

For Go-driven migration workflows, `eventsalsa.dev/snapshot/migrations` also exposes `migrations.DefaultConfig()`, `migrations.GeneratePostgres(&config)`, and the embedded default SQL in `migrations.FS`. `GeneratePostgres` emits `CREATE SCHEMA IF NOT EXISTS` when `SnapshotsTable` is schema-qualified, and validates table identifiers, output folders, and filenames before creating any directory or file.

:::note
**Snapshots are safe to truncate or recreate**

Because the event store holds every committed fact, you can `TRUNCATE TABLE snapshots` or drop and recreate the table at any time without losing domain history. Missing or unreadable rows trigger automatic rehydration from event version `1`.
:::

## Quick start

<div class="diagram-light">

![Snapshot save and load pipeline with transformers, upcasters, fallback replay, and fail-fast error boundary](../../../../assets/diagrams/snapshot-pipeline.jpg)

</div>

<div class="diagram-dark">

![Snapshot save and load pipeline with transformers, upcasters, fallback replay, and fail-fast error boundary](../../../../assets/diagrams/snapshot-pipeline-dark.jpg)

</div>

### 1. Create the store and repository

Initialize `storepostgres.NewStore` and `snapshotpostgres.NewStore` once at startup, then construct a generic `*snapshot.Repository[T]` configured for one `StreamType`:

```go
package persistence

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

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
	snapshotStore, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
	if err != nil {
		return nil, err
	}

	return snapshot.NewRepository(eventStore, snapshotStore, snapshot.RepositoryConfig[*UserState]{
		StreamType:    "User",
		SchemaVersion: 1, // Must be >= 1
		Initializer: func(id string) *UserState {
			return &UserState{ID: id}
		},
		ApplyBatch: func(_ context.Context, _ pgx.Tx, state *UserState, events []store.PersistedEvent) (*UserState, error) {
			decoded, err := FromESEvents[any](events)
			if err != nil {
				return nil, err
			}
			for i, ev := range decoded {
				if err := state.Apply(ev); err != nil {
					return nil, err
				}
				state.Version = events[i].StreamVersion
			}
			return state, nil
		},
		Codec: snapshot.JSON[*UserState](),
	})
}
```

#### How `Initializer` and `ApplyBatch` relate to aggregate replay

If you are already replaying streams from [`eventsalsa.dev/store`](../store/#load-and-replay-with-generated-helpers), **`RepositoryConfig.ApplyBatch` is the persistence hook where `snapshot.Repository` hands the non-empty slice of `store.PersistedEvent`s back to your domain replay logic in one call** (rather than a separate model or second replay implementation):

1. **Snapshot hit (delta replay):** `Repository.Load` restores the cached `T` saved at version `S`, fetches only delta events `S + 1 .. head`, and calls `ApplyBatch(ctx, tx, state, events)` once when at least one delta event exists.
2. **Snapshot miss or rejected snapshot (full replay):** `Repository.Load` calls `Initializer(id)` to construct a fresh zero-version `T`, reads from version `1`, and folds the stream through that exact same `ApplyBatch(ctx, tx, state, events)`.

Passing `(ctx, tx, state, events)` to `ApplyBatch` lets batch decoders (such as `eventmap-gen -custom` codecs decrypting PII fields via [`eventsalsa.dev/encryption`](../encryption/)) query DEKs on `tx` and share one stack-scoped `SessionCache` across the whole delta batch, while keeping `state.Apply(ev)` (or pure `Evolve(state, ev)`) completely untouched.

:::note
- **Value and pointer types:** `ApplyBatch` receives `state T` and returns `(T, error)` so it works identically for pointer aggregates updated in place (`*UserState`) and immutable value structs returned by value (`UserState`).
- **Keep `ApplyBatch` deterministic:** `Repository.Load` may run `ApplyBatch` across a few delta events or an entire stream on fallback. Avoid generating timestamps, IDs, or side effects inside it.
:::

If you customize the PostgreSQL table name or attach structured logging, configure `snapshotpostgres.NewStoreConfig(...)`:

```go
snapshotStore, err := snapshotpostgres.NewStore(
	snapshotpostgres.NewStoreConfig(
		snapshotpostgres.WithSnapshotsTable("infra.snapshots"),
		snapshotpostgres.WithLogger(logger),
	),
)
if err != nil {
	return err
}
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
policy, err := snapshot.EveryNEvents(100)
if err != nil {
	return err
}
shouldSnap, err := res.ShouldSnapshot(policy, int64(len(newEvents)))
if err != nil {
	return err
}
if shouldSnap {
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

### Stream type matching, version parity, and save optimization

Three guards and options help keep snapshots consistent and fast:

- **`StreamType` parity:** `Load` filters snapshots and events by `StreamType`. If `StreamType` does not match what the event writer recorded, `Load` finds no rows and returns `Initializer(id)` at `StreamVersion == 0` with `err == nil`.
- **State version verification (`Version`):** Optionally supply `Version func(state T) int64` on `RepositoryConfig[T]`. When set, `Save` verifies `Version(state) == version` before writing (and by default checks that `version` exists in the event log) to prevent stale or mismatched state from being persisted as a snapshot.
- **Same-transaction fast path (`SkipStreamVerification`):** By default, `Repository.Save` queries `StreamReader.ReadStream(ctx, tx, streamType, id, &version, &version)` to confirm `version` exists in `events`. When `Save` runs in the same `pgx.Tx` immediately after `Append`, set `SkipStreamVerification: true` on `RepositoryConfig[T]` to skip that redundant query.

## Snapshot policies

A `snapshot.Policy` decides whether `Save` should run after appending events:

```go
type Policy func(streamVersionAtLoad, snapshotVersionAtLoad int64, appendedCount int64) bool
```

- **`snapshot.EveryNEvents(n)`**: Triggers when `(streamVersionAtLoad - snapshotVersionAtLoad) + appendedCount >= n`. Returns an error wrapping `snapshot.ErrInvalidSnapshotInterval` when `n <= 0`.
- **`res.ShouldSnapshot(policy, appendedCount)`**: Evaluates `policy` against `res` and returns `snapshot.ErrNilPolicy` when `policy` is `nil`.
- **`snapshot.Never()`**: Always returns `false`, useful for read-only consumers or temporary feature flags.

## Codecs and payload transformers

Both `Codec[T]` and `PayloadTransformer` receive `(ctx context.Context, tx pgx.Tx, meta PayloadMeta, ...)` so implementations can participate in the caller's PostgreSQL transaction and bind stream metadata as authenticated additional data (AAD) or ownership guards:

```go
type PayloadMeta struct {
	StreamType    string
	StreamID      string
	StreamVersion int64
	SchemaVersion int
}
```

### Serialization codecs (`Codec[T]`)

```go
type Codec[T any] interface {
	Encode(ctx context.Context, tx pgx.Tx, meta PayloadMeta, state T) ([]byte, error)
	Decode(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) (T, error)
}
```

- **`snapshot.JSON[T]()`**: Default `encoding/json` codec ignoring `(ctx, tx, meta)`, handling both value and pointer types and honoring custom `json.Marshaler` / `json.Unmarshaler` implementations.
- **`snapshot.FuncCodec[T](encode, decode)`**: Full `(ctx context.Context, tx pgx.Tx, meta PayloadMeta, ...)` adapter for transactional codecs (for example, per-field ciphertext DTOs querying an encryption keystore on `tx`) or `PayloadMeta` validation.
- **`snapshot.PureCodec[T](encode, decode)`**: Lightweight wrapper for pure codecs (`encode func(state T) ([]byte, error)` and `decode func(streamID string, payload []byte) (T, error)`). `decode` receives `meta.StreamID` so pure codecs can validate embedded aggregate IDs against cross-stream transplants without importing `pgx`.

### Compression and encryption (`PayloadTransformer`)

```go
type PayloadTransformer interface {
	Transform(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) ([]byte, error)
	Restore(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte) ([]byte, error)
}
```

`Transformers []snapshot.PayloadTransformer` wrap raw serialized payloads strictly **outside** schema versioning:

- On **`Save`**: transformers run forward (`0 .. N-1`) after `Codec.Encode`, and both `Codec.Encode` and `PayloadTransformer.Transform` receive `meta.SchemaVersion = RepositoryConfig.SchemaVersion`.
- On **`Load`**: transformers run in reverse (`N-1 .. 0`) receiving **`meta.SchemaVersion = snap.SchemaVersion`** (the persisted row's stored schema version before upcasting) to restore plaintext bytes *before* `Upcasters` run and before `Codec.Decode` receives `meta.SchemaVersion = RepositoryConfig.SchemaVersion`.

Built-in and custom helpers include:

- **`snapshot.Gzip(level...)`**: Returns `(PayloadTransformer, error)` to compress/decompress snapshot bytes with `compress/gzip` (accepts at most one level, defaults to `gzip.DefaultCompression`, and validates levels within `[gzip.HuffmanOnly, gzip.BestCompression]` up front), ignoring `(ctx, tx, meta)`. Decompression is capped at **64 MiB** by default to guard against decompression bombs.
- **`snapshot.GzipWithMaxBytes(level, maxBytes)`**: Same gzip transformer with an explicit positive cap (`maxBytes > 0`) on decompressed payload size.
- **`snapshot.FuncTransformer(transform, restore)`**: Full `(ctx context.Context, tx pgx.Tx, meta PayloadMeta, payload []byte)` adapter, ideal for wrapping [`eventsalsa.dev/encryption`](../encryption/) around serialized payloads on `tx` while binding `meta` (including `snap.SchemaVersion` on `Restore`) into AEAD AAD.
- **`snapshot.PureTransformer(transform, restore)`**: Lightweight wrapper for pure `func(payload []byte) ([]byte, error)` wire transforms.

:::tip
**Protecting PII inside snapshots**

- **Single-subject streams:** Chain `[gzipTransformer, EnvelopeEncrypt]` (with `gzipTransformer, err := snapshot.Gzip()` and `snapshot.FuncTransformer`) so plaintext is compressed *before* encrypting and the transformer resolves the subject DEK on `tx` using `meta.StreamID`.
- **Mixed, cross-subject, or erasable+rotatable streams:** Keep `Transformers` free of a single subject DEK (for example, `gzipTransformer` from `snapshot.Gzip()` only) and implement a `snapshot.FuncCodec[T]` using wire DTOs with per-field ciphertexts and key scopes/versions so each field decrypts or zero-redacts independently.
:::

## Schema evolution and rolling deploys

When your state struct changes shape cleanly across releases, you do not have to discard all cached snapshots or take downtime:

1. **Increment `SchemaVersion`** in `RepositoryConfig[T]` (e.g. from `1` to `2`).
2. **Add sequential `Upcasters`** (`map[int]snapshot.Upcaster`), where key `v` transforms plaintext bytes from schema version `v` to `v + 1`:

```go
cfg := snapshot.RepositoryConfig[*UserState]{
	StreamType:    "User",
	SchemaVersion: 2,
	// Initializer, ApplyBatch, Codec ...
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

### Fallback vs. fail-fast on corrupt snapshots (`ErrCorruptSnapshot`)

By default (`FailOnCorruptSnapshot: false`), if restoring a transformer, finding an upcaster step, running an upcaster, or decoding the payload fails, `Repository.Load`:

1. Logs the error (if `Logger` is configured) and invokes `OnSnapshotRejected(ctx, streamID, reason, err)` if supplied.
2. Discards the snapshot cleanly and replays the full stream from version `1`.

**Fail-fast hardening for infrastructure and fatal errors:** The following errors **never** fall back to `ReadStream` regardless of `FailOnCorruptSnapshot`. They propagate immediately without invoking `OnSnapshotRejected` or wrapping `ErrCorruptSnapshot`, so the active transaction is not poisoned (`25P02`) and retryable database, connection, or key-lookup errors (`40001`) are never masked:

- Context errors: `ctx.Err()`, `context.Canceled`, `context.DeadlineExceeded`
- `pgx` / `pgconn` errors: `pgx.ErrTxClosed`, `pgx.ErrTxCommitRollback`, `pgconn.ErrConnClosed`, `*pgconn.PgError`, `*pgconn.ConnectError`
- Network errors: `net.Error`
- Custom matches: any error for which `RepositoryConfig.IsFatalError(err)` returns `true`

Use `IsFatalError` to classify domain-specific non-corruption errors (for example, KMS or key-lookup errors from `eventsalsa.dev/encryption`) without adding a direct dependency to `eventsalsa.dev/snapshot`:

```go
IsFatalError: func(err error) bool {
	return errors.Is(err, encryption.ErrKeyNotFound) ||
		errors.Is(err, encryption.ErrKeyDestroyed)
},
```

Set `FailOnCorruptSnapshot: true` if non-fatal restore, upcast, or decode errors should fail fast wrapped with `snapshot.ErrCorruptSnapshot` rather than triggering full replays. Custom `Codec` and `PayloadTransformer` implementations may also return or wrap `ErrCorruptSnapshot` to classify payload integrity failures.

### Deleting snapshots (`Store.Delete`) and managing retired schema versions

`Store.Delete(ctx, tx, streamType, streamID)` idempotently removes all persisted snapshot rows for a stream across every `schema_version` inside `tx`. This is essential during GDPR crypto-shredding (`DestroyKeys`) or cache eviction so deleted PII does not linger in cached snapshot payloads.

Once older application releases and their rollback windows are retired, think carefully before running broad table-wide cleanup queries:

:::caution
Avoid running unbatched full-table deletes such as `DELETE FROM snapshots WHERE schema_version < ...` in production:

1. Because the primary key is `(stream_type, stream_id, schema_version)`, filtering solely by `schema_version` scans the table without index locality.
2. One large `DELETE` causes WAL spikes, heavy table bloat, and a long-running transaction XID that pins PostgreSQL's visibility horizon (`pg_snapshot_xmin`). That stalls global event log readers such as [`eventsalsa.dev/consumer`](../consumer/).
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

- **Full runnable example:** Explore [`snapshot/examples/basic`](https://github.com/eventsalsa/eventsalsa/tree/main/snapshot/examples/basic) (overview in [`snapshot/examples/README.md`](https://github.com/eventsalsa/eventsalsa/blob/main/snapshot/examples/README.md)) for an end-to-end walkthrough of embedded migrations, `Policy` evaluation, `Gzip`/`GzipWithMaxBytes` + `FuncTransformer` (`PayloadMeta`), in-memory `Upcasters`, `Version` parity guard, `SkipStreamVerification`, `FailOnCorruptSnapshot`/`OnSnapshotRejected`/`IsFatalError`, and `Store.Delete`.
- **High-level CQRS integration:** [`eventsalsa.dev/cqrs/persistence/postgres`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/persistence/postgres) provides `NewSnapshotAdapter` with `ApplyBatch`, `SkipStreamVerification: true`, and savepoint isolation around snapshot writes, demonstrated in [`cqrs/examples/with-event-sourcing/iteration-4`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-4).
