# Upgrading `eventsalsa/consumer`

## Upgrading to the next `0.x` release (strict validation & missing checkpoint errors)

The next `0.x` release introduces strict fail-loud contracts at daemon construction, dispatcher startup, and checkpoint reads:

### 1. `consumer.New` now returns `(*Daemon, error)`

Update every call site to handle the returned error:

```go
daemon, err := consumer.New(db, eventStore, registry, opts...)
if err != nil {
    return err
}
```

### 2. Strict configuration, option, and strategy validation

`consumer.New` and `Daemon.validate()` now reject invalid configuration immediately instead of skipping `nil` options, overwriting invalid fields with defaults, or falling through to default strategies:

- `nil` options return `consumer.ErrNilOption`.
- Non-positive sizes/durations (`BatchSize`, `PollInterval`, `DispatcherInterval`, `HeartbeatInterval`, `HeartbeatTimeout`, `RebalanceInterval`, `BatchTimeout`, `DetachedApplyTimeout`, `CheckpointTimeout`, `ShutdownTimeout`), `MaxPollInterval < PollInterval`, `BatchPause < 0`, `Logger == nil`, empty/whitespace table names, and non-positive `MaxConsecutiveFailures` when not explicitly set via `WithMaxConsecutiveFailures` return `consumer.ErrInvalidConfig`. (`BatchPause == 0` and `WithMaxConsecutiveFailures(0)` or negative values remain valid.)
- Empty, whitespace, or unknown `LeaderStrategy` values return `consumer.ErrInvalidLeaderStrategy`.
- Empty, whitespace, or unknown `DispatcherStrategy` values return `consumer.ErrInvalidDispatcherStrategy`.
- `consumer.New` also validates required dependencies (`ErrNilDB`, `ErrNilStore`, `ErrNilRegistry`, registry validation errors), notify dispatcher parameters (`ErrMissingNotifyConnectionString`, `ErrMissingNotifyChannel`), and `RebalanceInterval < HeartbeatTimeout` for `LeaderStrategyLease` (`ErrInvalidRebalanceInterval`).

### 3. `dispatcher.NotifyDispatcher` requires connection string and channel

`dispatcher.NotifyDispatcher.Start` now returns `dispatcher.ErrEmptyConnectionString` when `connStr` is empty/whitespace and `dispatcher.ErrEmptyChannel` when `channel` is empty/whitespace, rather than falling back to poll-only mode. Reconciliation polling continues to run alongside the active `LISTEN/NOTIFY` listener.

### 4. `postgres.GetCheckpoint` and `postgres.GetCheckpointForUpdate` return `ErrCheckpointNotFound`

When no row exists in `consumer_checkpoints` (`pgx.ErrNoRows`), both `postgres.GetCheckpoint` and `postgres.GetCheckpointForUpdate` now return an error wrapping `postgres.ErrCheckpointNotFound` instead of `(store.Cursor{}, nil)`. Callers that check for an absent checkpoint row should check `errors.Is(err, postgres.ErrCheckpointNotFound)`.

### 5. `dispatcher.PollDispatcher` preserves `BeginTx` context errors

When `BeginTx` returns `context.Canceled` or `context.DeadlineExceeded` while the caller context is still active (`ctx.Err() == nil`), `PollDispatcher.currentHead` returns that underlying error instead of masking it with `nil`.

### 6. `dispatcher` validates poll interval and logger

`dispatcher.PollDispatcher.Start` now returns `dispatcher.ErrInvalidPollInterval` for non-positive intervals and `dispatcher.ErrNilLogger` when `logger` is nil (including typed-nil loggers). `dispatcher.NotifyDispatcher.Start` likewise returns `dispatcher.ErrNilLogger` for nil or typed-nil loggers. Pass explicit positive intervals and a non-nil `store.Logger` (such as `store.NoOpLogger{}`).

### 7. Strict table names, durations, and `DeriveLeaderLockKey` in `consumer/postgres`

- All `consumer/postgres` DAL functions now reject blank/whitespace table names with `postgres.ErrEmptyTableName` instead of substituting defaults. Pass explicit table names (e.g. `postgres.DefaultCheckpointsTable`).
- `postgres.DeriveLeaderLockKey(instancesTable, assignmentsTable, checkpointsTable)` now returns `(int64, error)` and rejects blank/whitespace table names with `postgres.ErrEmptyTableName`.
- `postgres.TryAcquireLease`, `postgres.ListLiveInstances`, and `postgres.CleanupStaleInstances` now reject durations shorter than `time.Microsecond` so sub-microsecond values cannot truncate to zero.
- `postgres.SaveCheckpoint` now validates `tx != nil`, non-empty `handlerName`, valid `table`, and valid `store.Cursor`, and moves the monotonicity check to a `WHERE` clause so equal or regressed writes do not advance `updated_at`.

### 8. Strict startup stale-instance cleanup

`Daemon.Start` now returns an error from `postgres.CleanupStaleInstances` before registering the instance (leaving `WaitReady` settled with that error) instead of logging and continuing.

### 9. Strict `RegistrationOption` validation

- `nil` `RegistrationOption` values now return `consumer.ErrNilOption`.
- Unknown `FailurePolicy` values passed to `WithFailurePolicy` now return `consumer.ErrInvalidFailurePolicy`.
- `OnStreamTypes` and `OnEventTypes` now return `consumer.ErrInvalidFilter` when called with zero arguments, blank/whitespace values, or more than once on the same registration.

### 10. `Observer.OnUnregisteredHandlerAssigned`

The `Observer` interface adds `OnUnregisteredHandlerAssigned(ctx context.Context, stats UnregisteredHandlerStats)` (implemented as a no-op on `NoopObserver`). Update custom `Observer` implementations that do not embed `NoopObserver`. When an assigned handler is absent from the local registry, the daemon continues skipping it, emits a structured warning log (`severity="warn"`), and invokes `OnUnregisteredHandlerAssigned`.

### 11. Strict migration generator config and `cmd/migrate-gen` flags

- `migrations.GeneratePostgres` now rejects a `nil` `*migrations.Config`, blank/whitespace `OutputFolder`, invalid `OutputFilename` (blank, `.`, `..`, or trailing path separator), and blank/whitespace table names before creating the output directory.
- `cmd/migrate-gen` tracks whether `-filename` was explicitly passed and rejects explicit blank values for `-output`, `-filename`, `-instances-table`, `-assignments-table`, `-checkpoints-table`, and `-leader-leases-table` (omitting `-filename` keeps the timestamped default).

### 12. Missing row errors in `consumer/postgres`

- `postgres.SetAssignments` now checks `RowsAffected()` and returns an error wrapping `postgres.ErrHandlerAssignmentNotFound` when a handler row does not exist.
- `postgres.ReleaseLease` now checks `RowsAffected()` and returns an error wrapping `postgres.ErrLeaseNotHeld` when the instance does not hold the leader lease.

### 13. `MultiObserver` returns `(Observer, error)`

`consumer.MultiObserver(observers ...Observer)` now returns `(Observer, error)` instead of silently skipping `nil` entries or synthesizing `NoopObserver`. It returns `consumer.ErrEmptyObservers` when called with no observers or given an empty nested `multiObserver`, and `consumer.ErrNilObserver` when given an untyped `nil`, typed-nil, or nested `nil` observer. Update all callers to handle the returned error.

### 14. Unclamped head cursor on regression in `BatchStats`

`BatchStats.HeadTransactionID` and `BatchStats.HeadPosition` now preserve the observed settled head cursor verbatim even when it falls behind the handler checkpoint (`Lag` remains `0`). The daemon logs an error anomaly whenever `headCursor.Before(lastCursor)` is observed in `processBatch`.

### 15. `Registry` accumulates all registration errors

`Registry` and registration option builders now accumulate every validation/registration error via `errors.Join` instead of retaining only the first error. Callers checking `errors.Is` on `New` errors continue to match individual sentinels and now observe all recorded failures.

### 16. `HeartbeatInterval` must be strictly less than `HeartbeatTimeout`

`consumer.New` and `Daemon.validate()` now return an error wrapping `consumer.ErrInvalidConfig` when `HeartbeatInterval >= HeartbeatTimeout` under all leader strategies. Update configurations (and test fixtures) to set `HeartbeatInterval < HeartbeatTimeout`.

---

## Upgrading to `v0.8.0` (from `eventsalsa.dev/projector` `v0.7.0` or `github.com/eventsalsa/projector`)

`v0.8.0` retires `eventsalsa.dev/projector` in favor of **`eventsalsa.dev/consumer`** (`package consumer`), aligns handler interface and registry names across transactional and detached shapes, drops the previously deprecated filter decorator wrappers, and renames default PostgreSQL coordination tables and telemetry fields to match.

> [!NOTE]
> Upgrading directly from deprecated `github.com/eventsalsa/projector` (`<= v0.5.0`) or `eventsalsa.dev/projector` (`v0.6.0`)?
> Also follow [`eventsalsa.dev/store` `UPGRADING.md`](../store/UPGRADING.md) and apply the cumulative `v0.6.0` -> `v0.7.0` MVCC visibility-horizon checkpoint migration included below before starting `v0.8.0` daemons.

### 1. Module & Go API renames

Update your dependency to `eventsalsa.dev/consumer`:

```bash
go get eventsalsa.dev/consumer@v0.8.0
```

| Category | Previous (`projector` `<= v0.7.0`) | New (`consumer` `v0.8.0`+) |
| :--- | :--- | :--- |
| Module path | `eventsalsa.dev/projector` (or `github.com/eventsalsa/projector`) | `eventsalsa.dev/consumer` |
| Root Go package | `package projector` | `package consumer` |
| Subpackages | `eventsalsa.dev/projector/{dispatcher,failure,migrations,postgres}` | `eventsalsa.dev/consumer/{dispatcher,failure,migrations,postgres}` |
| Migration CLI | `eventsalsa.dev/projector/cmd/migrate-gen` | `eventsalsa.dev/consumer/cmd/migrate-gen` |
| Tx interfaces | `Projection`, `BatchProjection` | `TxProjection`, `TxBatchProjection` |
| Detached interfaces | `DetachedProjection`, `DetachedBatchProjection` | `DetachedProjection`, `DetachedBatchProjection` |
| Registry builder | `FromProjections(...)` | `FromHandlers(...)` |
| Typed registration | `AddProjection`, `AddBatch`, `AddDetached`, `AddDetachedBatch` | `AddTxProjection`, `AddTxBatchProjection`, `AddDetachedProjection`, `AddDetachedBatchProjection` |
| Registry errors | `ErrNilProjection`, `ErrUnknownProjectionShape`, `ErrEmptyProjectionName`, `ErrDuplicateProjectionName` | `ErrNilHandler`, `ErrUnknownHandlerShape`, `ErrEmptyHandlerName`, `ErrDuplicateHandlerName` |
| Deprecated filters | `FilterStreamTypes`, `FilterEventTypes` | *Removed* — pass `OnStreamTypes(...)` / `OnEventTypes(...)` to `Registry.Add` or `Registry.Add*` |
| Daemon options & `Config` | `WithProjectorInstancesTable` (`ProjectorInstancesTable`) | `WithInstancesTable` (`InstancesTable`) |
| | `WithProjectionAssignmentsTable` (`ProjectionAssignmentsTable`) | `WithAssignmentsTable` (`AssignmentsTable`) |
| | `WithProjectionCheckpointsTable` (`ProjectionCheckpointsTable`) | `WithCheckpointsTable` (`CheckpointsTable`) |
| | `WithProjectorLeaderLeasesTable` (`ProjectorLeaderLeasesTable`) | `WithLeaderLeasesTable` (`LeaderLeasesTable`) |
| `Observer` & stats | `Observer.OnProjectionDegraded` | `Observer.OnHandlerDegraded` |
| | `BatchStats.ProjectionName`, `DegradedStats.ProjectionName`, `PoisonBatchStats.ProjectionName` | `BatchStats.HandlerName`, `DegradedStats.HandlerName`, `PoisonBatchStats.HandlerName` |
| `cmd/migrate-gen` flags | `-projector-instances-table`, `-projection-assignments-table`, `-projection-checkpoints-table`, `-projector-leader-leases-table` | `-instances-table`, `-assignments-table`, `-checkpoints-table`, `-leader-leases-table` |
| `migrations.DefaultConfig` | `*_init_projector_infrastructure.sql` | `*_init_consumer_infrastructure.sql` |
| `postgres` defaults & DAL | `DefaultProjectorInstancesTable`, `DefaultProjectionAssignmentsTable`, `DefaultProjectionCheckpointsTable`, `DefaultProjectorLeaderLeasesTable` | `DefaultInstancesTable`, `DefaultAssignmentsTable`, `DefaultCheckpointsTable`, `DefaultLeaderLeasesTable` |
| | `ProjectionAssignment` (`ProjectionName`), `EnsureProjectionsRegistered` | `HandlerAssignment` (`HandlerName`), `EnsureHandlersRegistered` |
| PostgreSQL schema | `projector_instances`, `projection_assignments`, `projection_checkpoints`, `projector_leader_leases` | `consumer_instances`, `consumer_assignments`, `consumer_checkpoints`, `consumer_leader_leases` |
| | `projection_name` column (assignments & checkpoints) | `handler_name` column (assignments & checkpoints) |
| UUID type | `github.com/google/uuid.UUID` | Go 1.27 standard library `uuid.UUID` |

### 2. PostgreSQL schema migration (`v0.8.0`)

Default table names changed from `projector_instances`, `projection_assignments`, `projection_checkpoints`, and `projector_leader_leases` to **`consumer_instances`**, **`consumer_assignments`**, **`consumer_checkpoints`**, and **`consumer_leader_leases`**, and the primary-key column in assignments and checkpoints changed from `projection_name` to **`handler_name`**.

You have two upgrade paths:

#### Path A: Rename tables and columns to `consumer_*` / `handler_name` (recommended)

Stop running `v0.7.0` (or earlier) daemons, then run the migration below. Foreign-key references automatically follow `ALTER TABLE ... RENAME TO ...` in PostgreSQL, and renaming `projection_name` to `handler_name` preserves existing checkpoints and assignments cleanly.

If you are already on `v0.7.0`:

```sql
ALTER TABLE projector_instances RENAME TO consumer_instances;
ALTER INDEX IF EXISTS idx_projector_instances_heartbeat RENAME TO idx_consumer_instances_heartbeat;

ALTER TABLE projection_assignments RENAME TO consumer_assignments;
ALTER TABLE consumer_assignments RENAME COLUMN projection_name TO handler_name;
ALTER INDEX IF EXISTS idx_projection_assignments_instance RENAME TO idx_consumer_assignments_instance;

ALTER TABLE projection_checkpoints RENAME TO consumer_checkpoints;
ALTER TABLE consumer_checkpoints RENAME COLUMN projection_name TO handler_name;

ALTER TABLE projector_leader_leases RENAME TO consumer_leader_leases;
```

If you are upgrading straight from `<= v0.6.0` (before MVCC visibility-horizon checkpoints), run the `v0.6.0` -> `v0.7.0` cursor backfill first, then rename the tables and columns:

```sql
-- 1. Backfill composite MVCC cursor from v0.6.0 schema (requires store v0.4.0+ events table)
ALTER TABLE projection_checkpoints
    ADD COLUMN IF NOT EXISTS last_transaction_id xid8 NOT NULL DEFAULT '0';

UPDATE projection_checkpoints pc
SET last_transaction_id = COALESCE(
    (SELECT e.transaction_id FROM events e WHERE e.global_position = pc.last_position),
    '0'::xid8
)
WHERE pc.last_position > 0 AND pc.last_transaction_id = '0'::xid8;

DROP TABLE IF EXISTS projection_gap_skips;

-- 2. Rename infrastructure tables, columns, and indexes to v0.8.0 defaults
ALTER TABLE projector_instances RENAME TO consumer_instances;
ALTER INDEX IF EXISTS idx_projector_instances_heartbeat RENAME TO idx_consumer_instances_heartbeat;

ALTER TABLE projection_assignments RENAME TO consumer_assignments;
ALTER TABLE consumer_assignments RENAME COLUMN projection_name TO handler_name;
ALTER INDEX IF EXISTS idx_projection_assignments_instance RENAME TO idx_consumer_assignments_instance;

ALTER TABLE projection_checkpoints RENAME TO consumer_checkpoints;
ALTER TABLE consumer_checkpoints RENAME COLUMN projection_name TO handler_name;

ALTER TABLE projector_leader_leases RENAME TO consumer_leader_leases;
```

#### Path B: Keep existing `projector_*` / `projection_*` table names

If you prefer to keep the legacy table names in PostgreSQL, run the one-time metadata-only column rename on `projection_assignments` and `projection_checkpoints` and pass your table names explicitly when constructing the daemon:

```sql
ALTER TABLE projection_assignments RENAME COLUMN projection_name TO handler_name;
ALTER TABLE projection_checkpoints RENAME COLUMN projection_name TO handler_name;
```

```go
daemon, err := consumer.New(
    db,
    eventStore,
    registry,
    consumer.WithInstancesTable("projector_instances"),
    consumer.WithAssignmentsTable("projection_assignments"),
    consumer.WithCheckpointsTable("projection_checkpoints"),
    consumer.WithLeaderLeasesTable("projector_leader_leases"),
)
if err != nil {
    log.Fatal(err)
}
```

*(Note: when upgrading from `<= v0.6.0` under Path B, you must also add and backfill `last_transaction_id xid8` on `projection_checkpoints` as shown above.)*

---

## Upgrading from `v0.6.0` to `v0.7.0` (`eventsalsa/projector`)

`v0.7.0` replaces sequence-gap detection and safe-harbor skipping with PostgreSQL MVCC visibility-horizon consumption (`transaction_id < pg_snapshot_xmin(pg_current_snapshot())`) ordered and checkpointed by composite `store.Cursor` (`(TransactionID, GlobalPosition)`).

This release requires [`eventsalsa.dev/store` `v0.4.0+`](../store/UPGRADING.md) and a PostgreSQL `events` table with the `transaction_id xid8` column and `(transaction_id, global_position)` index introduced in `store` `v0.3.0`.

### 1. Schema migration (`v0.6.0` -> `v0.7.0`)

`projection_checkpoints` gains `last_transaction_id xid8 NOT NULL DEFAULT '0'`, and `projection_gap_skips` is removed.

To upgrade an existing deployment safely:

```sql
-- Step 1: Add composite transaction cursor column alongside last_position
ALTER TABLE projection_checkpoints
    ADD COLUMN IF NOT EXISTS last_transaction_id xid8 NOT NULL DEFAULT '0';

-- Step 2: Backfill last_transaction_id from events for existing checkpoints.
-- Rows at position 0 or pointing at pruned/pre-v0.3 ('0'::xid8) events retain '0'::xid8.
UPDATE projection_checkpoints pc
SET last_transaction_id = COALESCE(
    (SELECT e.transaction_id FROM events e WHERE e.global_position = pc.last_position),
    '0'::xid8
)
WHERE pc.last_position > 0 AND pc.last_transaction_id = '0'::xid8;
```

Roll out Step 1 and Step 2, deploy the `v0.7.0` daemons, and then drop the removed gap-skip audit table:

```sql
-- Step 3: Remove obsolete gap-skip audit table after v0.6.0 daemons are stopped
DROP TABLE IF EXISTS projection_gap_skips;
```

**Why historical backfill is safe:** Even if historical events were originally persisted under `store <= v0.2.0` and backfilled to `transaction_id = '0'::xid8`, setting `last_transaction_id = '0'::xid8` preserves exact resume semantics because `(transaction_id, global_position) > ('0'::xid8, N)` continues sequentially across `('0'::xid8, N+1)` and seamlessly into live transactions (`xid > 0`).

### 2. Breaking API & configuration changes (`v0.7.0`)

- **Removed daemon options and `Config` fields**:
  - `WithStaleGapThreshold` / `Config.StaleGapThreshold`
  - `WithStaleGapHarborLag` / `Config.StaleGapHarborLag`
  - `WithProjectionGapSkipsTable` / `Config.ProjectionGapSkipsTable`
- **Migration generator changes (`migrations` and `cmd/migrate-gen`)**:
  - Removed `Config.ProjectionGapSkipsTable` and the `-projection-gap-skips-table` CLI flag.
- **Observer changes**:
  - Removed `Observer.OnGapDetected`, `Observer.OnGapSkipped`, `GapStats`, and `BatchStats.StaleSkipped`.
  - Added `BatchStats.StartTransactionID`, `BatchStats.LastTransactionID`, `BatchStats.HeadTransactionID`, and `PoisonBatchStats.TargetTransactionID`.
- **PostgreSQL checkpoint DAL (`postgres`)**:
  - Removed `DefaultProjectionGapSkipsTable` and gap-skip audit helpers (`GapSkip`, `InsertGapSkip`).
  - `GetCheckpoint`, `GetCheckpointForUpdate`, and `SaveCheckpoint` now accept and return `store.Cursor` (`(TransactionID, GlobalPosition)`) instead of `int64`.
- **Dispatcher (`dispatcher`)**:
  - Replaced `PositionQuerier` (`GetLatestGlobalPosition`) with `HeadQuerier` (`GetHead(ctx, tx) (store.Cursor, error)`).

### 3. Custom read-model replay guards

If your projections guard multi-stream read-model upserts with a scalar `last_global_position < EXCLUDED.last_global_position`, update those tables and upserts to compare the composite cursor `(last_transaction_id, last_global_position) < (EXCLUDED.last_transaction_id, EXCLUDED.last_global_position)` so late-committing transactions with lower `global_position` values are never dropped as stale.

### 4. Operational notes

- **PgBouncer transaction pooling**: MVCC visibility-horizon filtering uses per-transaction SQL snapshots and `xid8` cursors without session state. Pair `LeaderStrategyLease` with `DispatcherStrategyPoll` and a transaction-pool-compatible `pgx` execution mode (such as `QueryExecModeSimpleProtocol`, `Exec`, `DescribeExec`, or `CacheDescribe`; avoid `CacheStatement`).
- **Cluster-wide `xmin` visibility pinning**: Because PostgreSQL's `pg_snapshot_xmin(pg_current_snapshot())` reflects the oldest active transaction holding a transaction ID across the database cluster, any long-running or `idle in transaction` write session with an assigned XID will pause visibility progression past that XID until it commits or rolls back. Keep event-store write transactions short and configure `idle_in_transaction_session_timeout` in production.
