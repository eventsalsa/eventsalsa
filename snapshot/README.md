# eventsalsa/snapshot

[![CI](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml/badge.svg)](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/eventsalsa.dev/snapshot.svg)](https://pkg.go.dev/eventsalsa.dev/snapshot)

`eventsalsa.dev/snapshot` is a generic, PostgreSQL-backed stream state snapshotting module for Go event-sourced applications. 

It is designed to be used alongside [`eventsalsa.dev/store`](https://github.com/eventsalsa/eventsalsa/tree/main/store). By saving a snapshot of the stream state at a specific version, you avoid reading the full stream of events from version 1. The repository loads the latest snapshot, reads only subsequent events (the delta), and applies them to reconstruct the active state.

## Features

- **Generic & Type-Safe**: Uses Go generics (`[T any]`) to define repositories, avoiding any coupling or structural inheritance inside your stream state types.
- **Pgx Transactional Integrity**: All operations run within caller-provided `pgx.Tx` transactions, matching the design of `eventsalsa/store`.
- **Compound Primary Key & Multi-Version Rolling Deploys**: Primary key `(stream_type, stream_id, schema_version)` allows older and newer application versions to read and write their own snapshots concurrently without overwriting each other.
- **Sequential In-Memory Upcasters**: Convert older snapshot payloads on read via `Upcasters: map[int]Upcaster` to eliminate $O(N)$ event replay spikes during schema version migrations.
- **Resilient Fallback**: Discards corrupt or unparseable snapshot payloads and recovers automatically via event log replay.
- **Version Parity Guard**: Optional `Version` callback verifies aggregate state version against the snapshot version to prevent state desynchronization.
- **Low-Level and High-Level APIs**: Exposes a raw byte `Store` interface (`Get`, `Put`, `Delete`) alongside a high-level `Repository[T]` with batch event folding (`ApplyBatch`).
- **Pluggable Transactional Codecs & Transport Transformers**: Decouple serialization format (`Codec[T]`, e.g., `snapshot.JSON[T]()`, `FuncCodec[T]`, `PureCodec[T]`) from transport-level concerns (`PayloadTransformer` chain, such as `Gzip` (returning `(PayloadTransformer, error)` with strict arity and upfront level validation), `FuncTransformer`, `PureTransformer`), passing `(ctx, tx, PayloadMeta)` to both seams.
- **Hardened Fallback & Sentinel Errors**: Non-fatal payload corruption falls back to replay (or wraps `ErrCorruptSnapshot` when `FailOnCorruptSnapshot` is enabled), while context errors, pgx/pgconn transaction and connection errors, `net.Error` values, and errors matched by `IsFatalError` always propagate immediately without poisoning transactions.
- **Optional Same-Transaction Save Fast Path**: Set `SkipStreamVerification: true` when `Save` runs immediately after `Append` in the same transaction to skip the redundant existence query.
- **Migration Generation**: Comes with a built-in SQL migration generator and CLI tool to generate PostgreSQL tables.

---

## Installation

```bash
go get eventsalsa.dev/snapshot
```

---

## Quick Start

### 1. Generate & Apply DB Migration

Use the CLI tool to generate the migration file containing the DDL for the `snapshots` table:

```bash
go run eventsalsa.dev/snapshot/cmd/migrate-gen -output migrations
```

This generates a file named like `migrations/<timestamp>_init_snapshots.sql`:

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

Apply this migration using your preferred PostgreSQL migration runner.

### 2. Define Stream State

Define the state struct representing your materialized stream:

```go
type UserState struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}
```

### 3. Set Up the Repository

Initialize the event store, snapshot store, and the generic snapshot repository:

```go
import (
	"context"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/snapshot"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"
)

// 1. Create the stores (normally singletons in your application)
eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
snapshotStore, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
if err != nil {
	return err
}

// 2. Define repository configuration
config := snapshot.RepositoryConfig[*UserState]{
	StreamType:    "User",
	SchemaVersion: 1, // Current version of the UserState struct shape

	Initializer: func(id string) *UserState {
		return &UserState{ID: id}
	},

	ApplyBatch: func(ctx context.Context, tx pgx.Tx, state *UserState, events []store.PersistedEvent) (*UserState, error) {
		for i := range events {
			switch events[i].EventType {
			case "UserCreated":
				// mutate state
			case "UserEmailChanged":
				// mutate state
			}
		}
		return state, nil
	},

	Codec: snapshot.JSON[*UserState](),
}

// 3. Create the generic repository
userRepo, err := snapshot.NewRepository(eventStore, snapshotStore, config)
```

> [!TIP]
> **Domain Purity with Codegen**: To avoid manual unmarshaling and type switches in `ApplyBatch`, use [`eventsalsa/store/cmd/eventmap-gen`](https://github.com/eventsalsa/eventsalsa/tree/main/store/cmd/eventmap-gen). It generates type-safe batch mapping functions (`ToESEvents` and `FromESEvents[T]`), allowing `ApplyBatch` to decode the entire batch in one call while keeping your domain layer clean and decoupled from store infrastructure.

> [!NOTE]
> **Stream Type Matching**: Streams are partitioned by `StreamType`. If `StreamType` in `RepositoryConfig` does not match the type used when events were written, `Load` will find 0 events and 0 snapshots and will return the initialized state at version 0 (empty stream semantics) without returning an error. Ensure the configured `StreamType` matches your event store writer configuration.

### 4. Loading & Saving Snapshots

#### Loading Rehydrated State

`Load` retrieves the latest valid snapshot and replays subsequent delta events to reconstruct state up to the latest stream version:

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

// res contains:
// - res.State:                 the rehydrated *UserState
// - res.StreamVersion:         current stream version after delta replay (e.g. 150)
// - res.SnapshotVersion:       version where snapshot was loaded from (e.g. 100, or 0 if miss)
// - res.SnapshotHit:           true if a valid snapshot was used
// - res.EventsReplayed:        number of delta events read and applied (e.g. 50)
// - res.SnapshotSchemaVersion: raw schema version of the loaded snapshot (e.g. 1, or 0 if miss)
// - res.Upcasted:              true if an older snapshot was migrated via upcasters
```

#### Saving Snapshots

Persist a snapshot of your stream state at a known version:

```go
err = userRepo.Save(ctx, tx, userID, streamVersion, state)
if err != nil {
	return err
}
```

#### Snapshotting After Appends with Policy Evaluation

Use `res.ShouldSnapshot` along with a `snapshot.Policy` to determine whether a snapshot should be taken following an append:

```go
// 1. Load current state
res, err := userRepo.Load(ctx, tx, userID)
if err != nil {
	return err
}

// 2. Execute domain logic on aggregate and append new events
appendRes, err := eventStore.Append(ctx, tx, store.Exact(res.StreamVersion), events)
if err != nil {
	return err
}

// 3. Check snapshot policy and save updated state
policy, err := snapshot.EveryNEvents(100)
if err != nil {
	return err
}
shouldSnap, err := res.ShouldSnapshot(policy, int64(len(events)))
if err != nil {
	return err
}
if shouldSnap {
	err = userRepo.Save(ctx, tx, userID, appendRes.ToVersion(), updatedUserState)
	if err != nil {
		return err
	}
}

return tx.Commit(ctx)
```

---

## Best Practices & Architecture Details

### Schema Versioning & Stream Evolution

When your stream state struct shape changes across versions:
1. Increment the `SchemaVersion` integer in your `RepositoryConfig`.
2. Configure sequential `Upcasters: map[int]Upcaster` to transform older payloads (e.g., version 1 to 2, 2 to 3) on the fly without reading the event log from scratch.
3. If an upcaster in the chain is missing or encounters an error, the repository safely falls back to replaying the entire event stream from version 1.
4. During rolling deployments, older and newer service instances operate simultaneously against the compound primary key `(stream_type, stream_id, schema_version)` without overwriting each other's snapshots.

### Decoupled Encryption, Codecs & Transport Transformers

Both `Codec[T]` and `PayloadTransformer` receive `(ctx context.Context, tx pgx.Tx, meta PayloadMeta, ...)` so implementations can participate in the caller's database transaction and bind stream metadata (`StreamType`, `StreamID`, `StreamVersion`, `SchemaVersion`) as authenticated additional data (AAD) or ownership checks:
- **`FuncCodec[T]` / `FuncTransformer`**: Full `(ctx, tx, meta, ...)` adapters for transactional codecs or key-store-backed envelope encryption.
- **`PureCodec[T]` / `PureTransformer`**: Lightweight wrappers when your serialization or wire transform is pure and needs no `ctx`, `tx`, or full `PayloadMeta`.
- **Schema boundary invariant**: On `Save`, `Codec.Encode` and `PayloadTransformer.Transform` receive `SchemaVersion = RepositoryConfig.SchemaVersion`. On `Load`, `PayloadTransformer.Restore` receives `SchemaVersion = persisted Snapshot.SchemaVersion` (matching the row's stored version before upcasting), upcasters convert plaintext bytes to `RepositoryConfig.SchemaVersion`, and `Codec.Decode` receives `SchemaVersion = RepositoryConfig.SchemaVersion`.

In eventsalsa, sensitive fields (PII or secrets) can be protected at the **field level** using custom value objects (e.g. `user.EncryptedEmail` strings) as explained in `eventsalsa/encryption` documentation, or at the **snapshot payload level** via a `PayloadTransformer`.

Because of this design:
- Standard serialization (via `Codec[T]`) automatically preserves field-level encryption inside the snapshot payload.
- If full-payload compression or envelope encryption is desired, implement it as a `PayloadTransformer` in the repository's `Transformers` chain (e.g. `gz, err := snapshot.Gzip()`, envelope encryption). Transformers run outside the schema boundary, ensuring upcasters always operate on decoded plaintext.

### Table Disposability, Error Boundaries & Cache Semantics

Snapshots contain purely derived, disposable cache data intended to accelerate aggregate rehydration. The event store log remains the authoritative source of truth.

- **Safe to Drop, Truncate, or Delete**: At any time, you may truncate (`TRUNCATE TABLE snapshots;`), drop and recreate the table (`DROP TABLE snapshots;`), or delete all snapshots for a single stream via `Store.Delete(ctx, tx, streamType, streamID)` (for example, during GDPR crypto-shredding or cache invalidation).
- **Graceful Recovery vs. Fail-Fast Integrity**: When `FailOnCorruptSnapshot` is `false` (default), non-fatal snapshot corruption (corrupt payloads, gzip errors, missing upcasters, decode errors, wrong-stream payloads, or `ErrCorruptSnapshot`) transparently falls back to replaying events from version 1. Store and stream read errors, context errors (`ctx.Err()`, `context.Canceled`, `context.DeadlineExceeded`), pgx/pgconn transaction and connection errors (`pgx.ErrTxClosed`, `pgx.ErrTxCommitRollback`, `pgconn.ErrConnClosed`, `*pgconn.PgError`, `*pgconn.ConnectError`), `net.Error` values, and errors matched by `RepositoryConfig.IsFatalError` **never** fall back to `ReadStream` and are always returned immediately so the active transaction is not poisoned (`25P02`) and retryable, connection, or key-lookup errors (such as `40001`) are not masked. Set `IsFatalError` to propagate domain-specific non-corruption errors (such as key-lookup failures or transient KMS errors) without adding a dependency on `eventsalsa.dev/encryption`. When `FailOnCorruptSnapshot` is `true`, non-fatal metadata, restore, upcast, and decode failures return errors wrapping `ErrCorruptSnapshot`.
- **Same-Transaction Save Optimization**: By default, `Repository.Save` queries `StreamReader.ReadStream` at `[version, version]` to verify the target version exists in the event log. If `Save` is called in the same transaction immediately after `Append`, set `SkipStreamVerification: true` on `RepositoryConfig` to skip that extra query.
- **Breaking Table DDL Changes**: On major table schema updates or during early development, dropping and recreating the `snapshots` table is the recommended upgrade path instead of running complex table migrations.

### Retention for Superseded Schema Versions

The compound primary key `(stream_type, stream_id, schema_version)` allows snapshots of multiple schema versions to coexist simultaneously. This enables rolling zero-downtime deployments: existing pods continue querying `schema_version = N` while canary or newly deployed pods query and write `schema_version = N+1`.

Over time, snapshots for retired schema versions remain in the table. Once older application versions are completely decommissioned, you can reclaim storage by running a simple retention cleanup:

```sql
DELETE FROM snapshots WHERE schema_version < $1;
```

> [!WARNING]
> **Rollback Tradeoff**: Deleting rows for older schema versions forfeits instant snapshot-assisted rollbacks for those versions. If a rollback to an older service release occurs after pruning, that service will fall back to replaying full event streams from the log.

### Event Log Contiguity & Head Verification

To maintain data integrity and prevent trusting corrupted or orphan snapshots:
- **Delta Verification**: When events exist past the snapshot version (`EventsReplayed > 0`), the existence of the snapshot version in the event log is inherently guaranteed by the append-only, contiguous nature of `eventsalsa/store`.
- **Snapshot at Head**: When a loaded snapshot is already at the stream head (`EventsReplayed == 0`), an empty delta query does not differentiate between a valid snapshot and a phantom snapshot written beyond the head. `Repository` deliberately executes a single-event read (`ReadStream(..., S, S)`) to verify that version `S` legitimately exists in the log. If missing, it rejects the snapshot and replays from version 1.
- **Physical Log Truncation**: If your event store physically truncates or prunes events older than a given retention horizon, ensure snapshots older than that horizon are pruned concurrently so snapshot-at-head verifications remain consistent with the log.

---

## Examples

See [`examples/README.md`](./examples/README.md) for the runnable `snapshot/examples/basic` walkthrough covering embedded migrations, `Policy` evaluation, `Gzip` / `GzipWithMaxBytes` + `FuncTransformer` (`PayloadMeta`), in-memory `Upcasters`, `Version` parity guard, `SkipStreamVerification`, `FailOnCorruptSnapshot` / `OnSnapshotRejected` / `IsFatalError`, and `Store.Delete`.

---

## Verification

Run checks, code formatters, linters, unit tests, and integration tests locally:

```bash
make check
```
