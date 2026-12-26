# eventsalsa/consumer

[![CI](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml/badge.svg)](https://github.com/eventsalsa/eventsalsa/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/eventsalsa.dev/consumer.svg)](https://pkg.go.dev/eventsalsa.dev/consumer)

`eventsalsa.dev/consumer` is a horizontally scalable, PostgreSQL-native asynchronous event consumption module for event-sourced systems.

It builds on [`eventsalsa.dev/store`](https://github.com/eventsalsa/eventsalsa/tree/main/store) and adds daemon coordination, leader election, handler assignment, checkpointing, wakeup dispatching, and batched transactional event processing with no external coordination service.

## Features

- **Daemon orchestrator** for starting, coordinating, and stopping assigned handler goroutines
- **Six handler shapes**: transactional or detached read-model projections (per-event or batch), transaction-free reactive handlers (`Reactor`), and transactional reactive handlers (`TxReactor`), selected by a registry builder
- **Detached handlers and reactors** for external destinations or internal command dispatch, so network I/O and separate transactions never hold a pooled connection or the assignment and checkpoint row locks
- **Partial-batch commit & bounded retries**: `Reactor` (and opt-in `DetachedProjection` via `WithPartialBatchCommit`) commits succeeded batch prefixes before failing events and isolates single failing events with `WithMaxRetries(n)`. `TxReactor` commits local PostgreSQL writes atomically inside the daemon transaction and rolls back the whole batch on error
- **Batch handlers** for destinations with bulk APIs (multi-row upserts, search-engine bulk import)
- **Pluggable leader election**: choose between PostgreSQL session-level advisory locks (`pg_try_advisory_lock`) or a PgBouncer-safe table lease heartbeat strategy
- **Horizontal scaling** through round-robin handler assignment across active consumer instances
- **MVCC visibility-horizon checkpointing**: consume only transactions committed below `pg_snapshot_xmin(pg_current_snapshot())`, ordered and checkpointed by composite `(TransactionID, GlobalPosition)` (`store.Cursor`)
- **Adaptive polling** with exponential backoff and low-latency wakeups
- **Wakeup dispatchers**:
  - polling via periodic committed-head checks (`store.HeadReader`)
  - PostgreSQL `LISTEN`/`NOTIFY` with reconciliation polling fallback
- **Stream and event filtering** through registration options (`OnStreamTypes`, `OnEventTypes`)
- **Role-aware initial start positions** (`WithStartFromBeginning` default for projections, `WithStartFromHead` default for `Reactor`s and `TxReactor`s, and `WithStartFromCursor`) when seeding missing checkpoints on first startup
- **Pluggable telemetry and metrics observer** for monitoring handler lag, batch duration, throughput, degraded retries, poison skips, and rebalances with zero extra database queries
- **Migration generation** for consumer infrastructure tables
- **Customizable configuration** via the functional options pattern

## How it works

At runtime, each consumer daemon instance:

1. Cleans up stale instance registrations older than twice the configured heartbeat timeout (failing startup on error), then registers itself in PostgreSQL and updates its heartbeat periodically.
2. Starts a dispatcher that detects newly committed events at PostgreSQL's MVCC visibility horizon.
3. Participates in leader election (using advisory locks or database-backed leases).
4. Lets the elected leader rebalance handler assignments across live consumer instances.
5. Runs handler goroutines only for the handlers assigned to that instance.
6. Reads and handles committed events below `pg_snapshot_xmin(pg_current_snapshot())` in ascending `(transaction_id, global_position)` order and persists the composite checkpoint atomically inside the batch transaction.
7. For detached handlers, reads the committed batch in a short read-only transaction, executes the external handler with no transaction held, and persists the composite checkpoint afterwards in a short transaction.

This design keeps coordination inside PostgreSQL, making the module straightforward to operate in environments that already depend on Postgres.

## Architecture decisions

The module intentionally favors simple, database-native coordination:

- **Single leader, many instances**: only the elected leader recalculates assignments; every consumer instance still heartbeats and processes its own assigned handlers.
- **Advisory-lock or lease-based leadership**: choose between zero-overhead session advisory locks or PgBouncer transaction pooling-safe database leases.
- **Conservative instance cleanup**: startup strictly prunes `consumer_instances` rows older than twice the live-instance timeout and fails startup if cleanup fails, keeping housekeeping less aggressive than rebalance liveness checks.
- **Unscoped visibility-horizon checkpoints**: handlers registered with stream or event filters receive only matching events, while their composite checkpoint advances to the unscoped batch cursor so filtered windows never stall.
- **Broadcast wakeups via close-and-replace channels**: dispatchers notify all waiting handler loops by closing the current wakeup channel and replacing it with a new one.
- **Adaptive polling**: handler loops start at a base poll interval, back off exponentially when idle, and reset immediately when new events are found or a wakeup arrives.

## Package layout

```text
.
├── cmd/migrate-gen/         # Stable CLI for generating consumer infrastructure migrations
├── daemon.go / config.go    # Consumer Daemon and configuration
├── handler.go               # Transactional and detached handler interfaces
├── registry.go              # Handler registry builder and registration filters
├── applier.go               # Handler-shape adapters and internal filter wrapper
├── dispatcher/              # PollDispatcher and NotifyDispatcher
├── postgres/                # PostgreSQL DAL for registration, leadership, assignment, and composite checkpoints
├── migrations/              # SQL migration generator for consumer metadata tables
└── integration_test/        # Integration tests against real PostgreSQL
```

## Installation

```bash
go get eventsalsa.dev/consumer
```

The module is intended to be used alongside `eventsalsa.dev/store` and its PostgreSQL implementation.

## Prerequisites

- Go 1.24+
- PostgreSQL 16+
- [`eventsalsa.dev/store`](https://github.com/eventsalsa/eventsalsa/tree/main/store)
- `golangci-lint` for local linting
- Docker (optional, for local integration testing)

## Quick start

### 1. Create or open a PostgreSQL database

You need:

- the event store tables from `eventsalsa.dev/store`
- the consumer metadata tables generated from `eventsalsa.dev/consumer/cmd/migrate-gen`

### 2. Build and run the consumer daemon

```go
package main

import (
    "context"
    "log"
    "os"
    "os/signal"
    "syscall"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgxpool"

    "eventsalsa.dev/consumer"
    "eventsalsa.dev/store"
    storepostgres "eventsalsa.dev/store/postgres"
)

type AccountProjection struct{}

func (p *AccountProjection) Name() string {
    return "account_projection"
}

func (p *AccountProjection) Handle(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error {
    _ = ctx
    _ = tx
    _ = event
    return nil
}

func main() {
    ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
    defer stop()

    connStr := os.Getenv("DATABASE_URL")
    db, err := pgxpool.New(ctx, connStr)
    if err != nil {
        log.Fatal(err)
    }
    defer db.Close()

    eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())

    registry := consumer.NewRegistry()
    if err := registry.Add(&AccountProjection{}, consumer.OnStreamTypes("Account")); err != nil {
        log.Fatal(err)
    }

    daemon, err := consumer.New(
        db,
        eventStore,
        registry,
        consumer.WithBatchSize(100),
        consumer.WithPollInterval(500*time.Millisecond),
    )
    if err != nil {
        log.Fatal(err)
    }

    if err := daemon.Start(ctx); err != nil {
        log.Fatal(err)
    }
}
```

> [!NOTE]
> `(*consumer.Daemon).Start` blocks until the context is canceled or a fatal runtime error occurs. When launching `go daemon.Start(ctx)` alongside producers or HTTP readiness probes, call `daemon.WaitReady(ctx)` before seeding live traffic so initialization (instance registration, initial checkpoints including `WithStartFromHead()`, handler registration, and background loops) is guaranteed to have completed first.

## Configuration

Daemons are configured with functional options:

```go
daemon, err := consumer.New(db, eventStore, registry,
    consumer.WithBatchSize(100),
    consumer.WithPollInterval(500*time.Millisecond),
    consumer.WithMaxPollInterval(5*time.Second),
    consumer.WithDispatcherInterval(200*time.Millisecond),
    consumer.WithHeartbeatInterval(5*time.Second),
    consumer.WithHeartbeatTimeout(30*time.Second),
    consumer.WithRebalanceInterval(5*time.Second),
    consumer.WithBatchPause(200*time.Millisecond),
    consumer.WithDispatcherStrategy(consumer.DispatcherStrategyNotify),
    consumer.WithNotifyConnectionString(connStr),
    consumer.WithNotifyChannel("consumer_events"),
    consumer.WithLeaderStrategy(consumer.LeaderStrategyLease),
    consumer.WithLogger(myLogger),
)
if err != nil {
    log.Fatal(err)
}
```

### Available options

| Option | Description | Default |
| --- | --- | --- |
| `WithBatchSize(n int)` | Maximum size of the probed/handled batch window | `100` |
| `WithPollInterval(d time.Duration)` | Base handler poll interval | `1s` |
| `WithMaxPollInterval(d time.Duration)` | Maximum adaptive poll backoff | `30s` |
| `WithDispatcherInterval(d time.Duration)` | Poll dispatcher interval | `200ms` |
| `WithHeartbeatInterval(d time.Duration)` | Instance heartbeat interval | `5s` |
| `WithHeartbeatTimeout(d time.Duration)` | Heartbeat staleness timeout | `30s` |
| `WithRebalanceInterval(d time.Duration)` | Leader rebalance check interval | `5s` |
| `WithBatchPause(d time.Duration)` | Pause between consecutive full batches during catch-up | `200ms` |
| `WithBatchTimeout(d time.Duration)` | Maximum duration for a single batch processing cycle: the MVCC probe and the detached external apply | `30s` |
| `WithDetachedApplyTimeout(d time.Duration)` | Maximum duration of the external apply for a detached handler; the effective budget is `min(BatchTimeout, DetachedApplyTimeout)` | `30s` |
| `WithCheckpointTimeout(d time.Duration)` | Maximum duration of the post-apply detached checkpoint phase, independent of `BatchTimeout` | `5s` |
| `WithShutdownTimeout(d time.Duration)` | Maximum duration to wait for graceful daemon shutdown | `5s` |
| `WithMaxConsecutiveFailures(n int)` | Maximum consecutive unclassified failures before a `FailurePolicyFailFast` handler triggers fatal shutdown | `5` |
| `WithLogger(l store.Logger)` | Custom logger implementation | `store.NoOpLogger{}` |
| `WithInstancesTable(name string)` | Override instance registration table name | `consumer_instances` |
| `WithAssignmentsTable(name string)` | Override assignment table name | `consumer_assignments` |
| `WithCheckpointsTable(name string)` | Override checkpoint table name | `consumer_checkpoints` |
| `WithLeaderLeasesTable(name string)` | Override leader election lease table name | `consumer_leader_leases` |
| `WithDispatcherStrategy(strategy)` | Wakeup strategy: `consumer.DispatcherStrategyPoll` or `consumer.DispatcherStrategyNotify` | `consumer.DispatcherStrategyPoll` |
| `WithNotifyConnectionString(connStr string)` | PostgreSQL connection string used by the notify dispatcher | empty |
| `WithNotifyChannel(channel string)` | PostgreSQL notification channel for the notify dispatcher | empty (`""`) |
| `WithLeaderStrategy(strategy)` | Leader election strategy: `consumer.LeaderStrategyAdvisory` or `consumer.LeaderStrategyLease` | `consumer.LeaderStrategyAdvisory` |
| `WithLeaderLockKey(key int64)` | Explicit advisory lock key override for `LeaderStrategyAdvisory` | derived per consumer table namespace |
| `WithObserver(observer Observer)` | Telemetry and lifecycle observer | `nil` |

### Leader election strategies

#### Advisory lock strategy (Default)

`consumer.LeaderStrategyAdvisory` uses PostgreSQL session-level advisory locks. This strategy is extremely lightweight and releases immediately when a node goes down, but it requires a dedicated connection and is **incompatible** with connection poolers like PgBouncer in transaction pooling mode.

#### Lease-based strategy (PgBouncer-safe)

`consumer.LeaderStrategyLease` coordinates leadership through a central lease table (`consumer_leader_leases`) using short-lived transactions. The leader periodically heartbeats/renews its lease record. If a leader crashes, other nodes can take over leadership after the lease duration (`HeartbeatTimeout`) has expired. This strategy is fully safe for deployments running behind PgBouncer in transaction pooling mode.

### Dispatcher strategies

#### Poll dispatcher

`consumer.DispatcherStrategyPoll` periodically checks the committed head cursor (`store.HeadReader.GetHead`) and wakes handlers when it advances.

Use it when:

- you want the simplest setup
- low-latency wakeups are not critical
- you do not want an extra listener connection

#### Notify dispatcher

`consumer.DispatcherStrategyNotify` listens for PostgreSQL notifications and also performs reconciliation polling as a safety net.

Use it when:

- you want lower event-to-consumer latency
- your store append path emits PostgreSQL notifications
- you can provide a dedicated notification connection string

When you use notify mode, configure both sides to use the same channel:

- the **store** appends events and emits `NOTIFY`
- the **consumer** listens on that channel and wakes assigned handlers

Example:

```go
storeConfig := storepostgres.NewStoreConfig(
    storepostgres.WithNotifyChannel("consumer_events"),
)

eventStore := storepostgres.NewStore(storeConfig)

daemon, err := consumer.New(
    db,
    eventStore,
    registry,
    consumer.WithDispatcherStrategy(consumer.DispatcherStrategyNotify),
    consumer.WithNotifyConnectionString(connStr),
    consumer.WithNotifyChannel("consumer_events"),
)
if err != nil {
    log.Fatal(err)
}
```

## Handler contracts

A handler may implement one of six shapes: four projection interfaces (`Handle`) and two reactive interfaces (`React`). Because a type does not overload `Handle` signatures, the registry selects its processing path automatically.

```go
// Transactional per-event: state lives in the daemon's PostgreSQL database, so
// the handler writes through tx and state + checkpoint commit atomically.
type TxProjection interface {
    Name() string
    Handle(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error
}

// Detached per-event: destination is external (or opens its own transactions).
// The handler runs with no transaction held, then the checkpoint is persisted
// in a short transaction.
type DetachedProjection interface {
    Name() string
    Handle(ctx context.Context, event store.PersistedEvent) error
}

// Transactional batch: one call per batch, inside the daemon transaction.
type TxBatchProjection interface {
    Name() string
    Handle(ctx context.Context, tx pgx.Tx, events []store.PersistedEvent) error
}

// Detached batch: one call per batch with no transaction held.
type DetachedBatchProjection interface {
    Name() string
    Handle(ctx context.Context, events []store.PersistedEvent) error
}

// Reactor: transaction-free reactive handler for webhooks, external messages,
// or follow-up commands. Succeeded prefix events checkpoint automatically before
// a failing event retries or escalates to poison handling in isolation.
type Reactor interface {
    Name() string
    React(ctx context.Context, event store.PersistedEvent) error
}

// TxReactor: transactional reactive handler whose local PostgreSQL writes
// (such as command outbox rows or policy state) commit atomically with the
// checkpoint update. Defaults to WithStartFromHead and FailurePolicyFailFast;
// rolls back the whole batch on error (never perform HTTP or command.Bus calls
// inside React).
type TxReactor interface {
    Name() string
    React(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error
}
```

Register handlers with a `Registry`. `Add` infers the shape; the typed `AddTxProjection`, `AddDetachedProjection`, `AddTxBatchProjection`, `AddDetachedBatchProjection`, `AddReactor`, and `AddTxReactor` methods are explicit alternatives.

```go
registry := consumer.NewRegistry()

// Transactional per-event, filtered by stream type.
_ = registry.AddTxProjection(&AccountProjection{}, consumer.OnStreamTypes("Account"))

// Remote search index, applied outside any transaction.
_ = registry.AddDetachedProjection(&TypesenseProductProjection{}, consumer.OnStreamTypes("Product"))

// Transaction-free notification reactor starting at settled store head by
// default on first deploy, with bounded retries and single-event DLQ escalation.
_ = registry.AddReactor(
    &OrderConfirmedReactor{bus: commandBus},
    consumer.OnEventTypes("OrderConfirmed"),
    consumer.WithMaxRetries(3),
    consumer.WithPoisonHandler(dlq.Record),
)

// Transactional reactor writing pure local SQL/outbox rows atomically with the
// checkpoint (head-start default, whole-batch rollback, fast SQL only).
_ = registry.AddTxReactor(
    &OrderOutboxReactor{},
    consumer.OnEventTypes("OrderPlaced"),
    consumer.WithMaxRetries(3),
    consumer.WithPoisonHandler(dlq.RecordBatch),
)

daemon, err := consumer.New(db, eventStore, registry)
if err != nil {
    log.Fatal(err)
}
```

> [!WARNING]
> **Projections default to `WithStartFromBeginning()` `(0, 0)`, whereas `Reactor`s and `TxReactor`s default to `WithStartFromHead()` when no checkpoint row exists yet.**
>
> This ensures deploying a new side-effecting `Reactor` or `TxReactor` (emails, webhooks, billing requests, command outbox policies) to an existing database never accidentally replays historical events. However, if historical replay *is* intended (for example, idempotent workflow catch-up or rolling rollouts where producers may emit events before new worker pods finish `WaitReady`), pass `consumer.WithStartFromBeginning()` or `consumer.WithStartFromCursor(...)` explicitly. In tests and greenfield startups, always await `daemon.WaitReady(ctx)` before seeding live traffic (empty stores still initialize at `(0, 0)`).

`consumer.FromHandlers(h1, h2)` builds a registry in one call for handlers that need no options. It infers each shape (and its default start position: `(0, 0)` for projections, settled head for `Reactor`s and `TxReactor`s) like `Add`, so any of the six shapes can be passed. It takes `...any`, so a typed slice such as `[]TxProjection` must be converted to `[]any` before it can be spread into the call.

### Start position options

When `Daemon.Start` initializes handlers, it ensures each registered handler has a row in `consumer_checkpoints` using `INSERT ... ON CONFLICT (handler_name) DO NOTHING`:

- **`WithStartFromBeginning()`** *(Default for projections: `TxProjection`, `DetachedProjection`, `TxBatchProjection`, `DetachedBatchProjection`)*: Initializes a missing checkpoint at `(0, 0)`. Pass explicitly to a `Reactor` or `TxReactor` when historical replay from event `0` is intentionally desired.
- **`WithStartFromHead()`** *(Default for `Reactor` and `TxReactor`)*: Queries `HeadReader.GetHead` once in a read-only transaction behind PostgreSQL's active visibility horizon (`pg_snapshot_xmin`) and seeds missing checkpoints at that settled cursor. Prior settled events are skipped, while concurrent open transactions still waiting behind `xmin` are delivered cleanly once they commit. On an empty store (`GetHead` returning `(0, 0)`), it seeds `(0, 0)`.
- **`WithStartFromCursor(cursor store.Cursor)`**: Seeds a missing checkpoint at an explicit cursor (for example, cutting over after an offline historical backfill or pinning a new `Reactor` to a known deploy cursor). Requires a positive `TransactionID` and non-negative `GlobalPosition`.

Because initialization uses `ON CONFLICT (handler_name) DO NOTHING`:

- **Existing checkpoints are never overwritten** across restarts, crashes, or cluster rebalances (even if an existing row is still at `(0, 0)`).
- **Manual rebuild caveat:** If you delete a handler's row from `consumer_checkpoints` while stopped and restart a `Reactor` (default head) or any handler configured with `WithStartFromHead()`, the next startup treats it as missing and jumps forward to the current head instead of rebuilding from `0`.

```go
// Reactor defaults to WithStartFromHead(), skipping settled history on first boot.
_ = registry.AddReactor(&OrderConfirmedEmailReactor{})

// Opt an idempotent Reactor into historical replay from (0, 0).
_ = registry.AddReactor(&OrderWorkflowCatchupReactor{}, consumer.WithStartFromBeginning())

// Resume forward from an explicit backfill watermark cursor.
_ = registry.AddTxProjection(&SalesBackfillProjection{}, consumer.WithStartFromCursor(backfillCursor))
```

### Registration filters

`OnStreamTypes` and `OnEventTypes` limit a handler to matching events. Non-matching events are skipped without error and the checkpoint still advances to the **unscoped** batch cursor, so a filtered handler that matches nothing in a window does not stall.

```go
_ = registry.AddTxProjection(myProjection, consumer.OnStreamTypes("Account", "Order"))
_ = registry.AddTxProjection(myProjection, consumer.OnEventTypes("AccountCreated", "AccountClosed"))
```

### Important handler semantics

- Handler names must be unique across the consumer daemon.
- A handler with an empty name is invalid; registration fails.
- Transactional handlers receive a transaction that also owns checkpoint persistence and must **not** call `Commit` or `Rollback` on it.
- Non-SQL destinations or handlers opening their own transactions (such as `cqrs/command` buses) should implement `DetachedProjection`, `DetachedBatchProjection`, or `Reactor` rather than ignoring `tx`.
- Use `TxReactor` only for fast local PostgreSQL writes (such as command outbox rows or policy state) that must commit atomically with the checkpoint; never perform HTTP/network I/O or dispatch directly to a `command.Bus` inside `TxReactor.React`.
- For transactional handlers (including `TxReactor`) and whole-batch detached projections, if any event returns an error, the batch fails (rolling back the transaction) and the checkpoint is not advanced.
- For `Reactor` (and opt-in `DetachedProjection` via `WithPartialBatchCommit()` or `WithMaxRetries(n)`), if event `k` fails mid-batch after earlier matching events succeeded, the checkpoint commits through `rows[origIdx-1]` first and only `[rows[origIdx]]` is retried or passed to `PoisonHandler`.
- Filtered events are safely skipped and checkpoints advance normally.
- `TxBatchProjection` and `DetachedBatchProjection` receive all visible committed events in the batch window ordered by `(transaction_id, global_position)`.

### Detached handlers, reactors, and idempotency

Detached projections and reactors run outside the daemon transaction and checkpoint afterwards, so remote network I/O and separate command-bus transactions never hold a pooled connection or the assignment and checkpoint row locks. In exchange, delivery is **at-least-once**: events can be applied again

- after a crash between `Handle`/`React` returning and the checkpoint write,
- when the checkpoint transaction is retried on a serialization failure,
- when a handler is reassigned during execution.

Handlers must therefore be idempotent (use deterministic document IDs with `StreamVersion` or `(TransactionID, GlobalPosition)` guards, or idempotent downstream handlers). When dispatching intra-service commands from a `Reactor` via `eventsalsa.dev/cqrs/persistence/postgres`, preserve trace and causation IDs with `cqrspostgres.ContextWithEventCausation(ctx, event)`.

If another worker already advanced `(last_transaction_id, last_position)` while the external apply was in flight, the checkpoint upsert refuses to regress and skips redundant work. Checkpoint persistence retries up to 3 times on transient `SQLSTATE 40001` serialization failures without re-applying external side effects.

### Detached phase budgets

A detached batch runs three phases with separate budgets:

- The initial MVCC batch probe shares `BatchTimeout` with the apply phase.
- The external apply is bounded by `min(BatchTimeout, DetachedApplyTimeout)`. Lower `DetachedApplyTimeout` below `BatchTimeout` to reserve room for the rest of the batch.
- The checkpoint transaction that follows the apply is bounded by `CheckpointTimeout`, measured from the start of the checkpoint phase and rooted in the daemon's processing context. It never inherits the batch deadline, so a slow destination cannot leave the checkpoint write with a canceled context and force the whole window to be applied again.

A detached batch cycle can therefore take up to `BatchTimeout + CheckpointTimeout`, and `BatchStats.Duration` can exceed `BatchTimeout`. Handlers must return promptly once the apply context is done: a handler that ignores cancellation cannot be interrupted, and only the checkpoint budget is protected from it.

### Failure policy

Handler failures are classified so the daemon can decide whether to keep going. Classify an error at the failure site with the `failure` package:

```go
import consumerfailure "eventsalsa.dev/consumer/failure"

func (p *ProductProjection) Handle(ctx context.Context, event store.PersistedEvent) error {
    if err := p.client.Upsert(ctx, documentFor(event)); err != nil {
        if isTransient(err) { // network error, rate limit, 5xx
            return consumerfailure.Retryable(err)
        }
        return consumerfailure.Permanent(err)
    }
    return nil
}
```

`Retryable` and `Permanent` wrap the original error, so `errors.Is` and `errors.As` still reach the cause. A classified error always takes precedence over the handler's failure policy.

Unclassified errors follow the handler's `FailurePolicy`, which defaults by shape:

- transactional handlers (including `TxReactor`) without `WithMaxRetries`: `FailurePolicyFailFast`, the historical behavior
- detached handlers, detached reactors, and handlers configured with `WithMaxRetries(n)`: `FailurePolicyRetry`

Override it or cap per-event/batch retries at registration:

```go
_ = registry.AddDetachedProjection(projection, consumer.WithFailurePolicy(consumer.FailurePolicyRetry))
_ = registry.AddReactor(reactor, consumer.WithMaxRetries(3), consumer.WithPoisonHandler(dlq.Record))
```

`WithMaxRetries(n)` allows `1 + n` failed attempts (1 initial attempt plus `n` consecutive retries) before escalating to `PoisonHandler` (and skipping the failing event/batch) or stopping only the failing handler if no `PoisonHandler` is registered. `n > 0` cannot be combined with `FailurePolicyFailFast` (`ErrConflictingFailurePolicy`). Use `WithPartialBatchCommit()` to enable prefix commits and single-event poison isolation on `DetachedProjection`.

| Situation | Daemon behavior |
| --- | --- |
| `failure.Retryable(err)`, or a context deadline or cancellation | Back off up to `MaxPollInterval`, retry up to `WithMaxRetries` (or forever if `0`), never fatal, report `OnHandlerDegraded` |
| `WithMaxRetries(n)` exhausted with a poison handler returning `nil` | Pass only the isolated event (or whole batch for `DetachedBatchProjection`) to `PoisonHandler`, advance checkpoint past it, emit `OnPoisonBatchSkipped`, continue |
| `WithMaxRetries(n)` exhausted, no poison handler | Stop only that handler and report `OnHandlerDegraded`; daemon and sibling handlers keep running |
| `failure.Permanent(err)`, no poison handler | Stop that handler and report `OnHandlerDegraded`; the daemon, its other handlers, and its leadership keep running |
| `failure.Permanent(err)` with a poison handler returning `nil` | Skip the failing batch/event, advance the checkpoint past it, report `OnPoisonBatchSkipped`, continue |
| `failure.Permanent(err)` with a poison handler returning an error | Stop that handler |
| Unclassified, `FailurePolicyFailFast` | `ErrConsecutiveFailures` after `MaxConsecutiveFailures`; `Start` returns the error |
| Unclassified, `FailurePolicyRetry` | Same as retryable |

A stopped handler stays stopped for the lifetime of the daemon; fix the cause and restart.

#### Poison handler and dead letters

```go
_ = registry.AddDetachedProjection(projection, consumer.WithPoisonHandler(
    func(ctx context.Context, handlerName string, events []store.PersistedEvent, cause error) error {
        return myDLQ.Record(ctx, handlerName, events, cause)
    },
))
```

For whole-batch shapes (`TxProjection`, `TxBatchProjection`, `TxReactor`, `DetachedBatchProjection`, and default `DetachedProjection`), the contract is whole-batch: `PoisonHandler` receives every event in the failing batch and the checkpoint skips the whole batch. For `Reactor` (and `DetachedProjection` with `WithPartialBatchCommit()` or `WithMaxRetries(n)`), succeeded prefix events commit first and `PoisonHandler` receives only `[failedEvent]`, advancing past that single event cleanly before trailing events resume. There is no audit table: the handler is the durable record, alongside the `OnPoisonBatchSkipped` signal and a log line.

#### Degradation signals

- `OnHandlerDegraded` fires for every non-fatal failure, with the handler name, the time of the first failure in the current run, the consecutive failure count, and the last error.
- `OnPoisonBatchSkipped` fires after a poison batch is recorded and skipped.

### Checkpoint semantics

Handler checkpoints track the **composite cursor `(last_transaction_id, last_position)`** (`store.Cursor`) processed within PostgreSQL's MVCC visibility horizon, not the last matching filtered event handled by that consumer.

That means:

- filtered handlers can process zero events in a batch while the checkpoint still advances
- later matching events never define the checkpoint target by themselves
- concurrent writers with earlier XIDs commit lower `(transaction_id, global_position)` entries before later XIDs can advance visibility

## Processing model

For each assigned handler, the daemon repeatedly:

1. loads the current composite checkpoint cursor `(last_transaction_id, last_position)`
2. probes committed events satisfying `transaction_id < pg_snapshot_xmin(pg_current_snapshot()) AND (transaction_id, global_position) > ($1::xid8, $2::bigint)` ordered by `(transaction_id, global_position)`
3. skips the batch if the visibility horizon holds no new events
4. opens the batch transaction, filters events in memory if configured, calls `Handle`, saves the new composite checkpoint atomically inside `tx`, and commits
5. for detached projections and reactors, runs `Handle` or `React` with no transaction held and then persists the monotonic composite checkpoint in a short transaction (retrying up to 3 times on `SQLSTATE 40001` without re-applying side effects)

That means read-model updates performed through `tx` and checkpoint moves stay atomic with one another for transactional projections. Detached projections and reactors give that up in exchange for never holding a pooled connection or the assignment and checkpoint row locks during network I/O or separate command-bus transactions; they are at-least-once and require idempotent handlers.

### MVCC visibility horizon & out-of-order commits

`global_position` values come from a PostgreSQL sequence, so concurrent writers can commit out of sequence order or roll back transactions/savepoints, leaving unused sequence numbers in `global_position`. Instead of relying on `global_position` alone:

- Every event records PostgreSQL's transaction ID (`transaction_id xid8`).
- `EventReader.ReadEvents` and `HeadReader.GetHead` filter strictly with `transaction_id < pg_snapshot_xmin(pg_current_snapshot())`. Any concurrent transaction with an older active XID holds `xmin` behind it so newer transactions never bypass an in-flight older commit.
- Once an older transaction rolls back (or releases a savepoint), `pg_snapshot_xmin` immediately advances past its XID without stalling handlers or skipping later events.
- Ordering by `(transaction_id, global_position)` guarantees late commits with lower `global_position` values are delivered deterministically in commit visibility order.

Keep event-store write transactions short in production because any long-running database transaction holding an XID will pin `pg_snapshot_xmin` across the cluster.

## Migration generation

For the quickest path, use the stable `cmd/migrate-gen` entrypoint.

```bash
go run eventsalsa.dev/consumer/cmd/migrate-gen \
  -output ./db/migrations \
  -filename 002_consumer_tables.sql
```

The CLI defaults match `migrations.DefaultConfig()`, and you can override table names to line up with `consumer.With*Table(...)` options:

```bash
go run eventsalsa.dev/consumer/cmd/migrate-gen \
  -output ./db/migrations \
  -instances-table infra.consumer_instances \
  -assignments-table infra.consumer_assignments \
  -checkpoints-table infra.consumer_checkpoints \
  -leader-leases-table infra.consumer_leader_leases
```

For more advanced integration, use the `migrations` package directly from your own program:

```go
package main

import (
    "log"

    "eventsalsa.dev/consumer/migrations"
)

func main() {
    config := migrations.DefaultConfig()
    config.OutputFolder = "./db/migrations"
    config.OutputFilename = "002_consumer_tables.sql"
    config.InstancesTable = "infra.consumer_instances"
    config.AssignmentsTable = "infra.consumer_assignments"
    config.CheckpointsTable = "infra.consumer_checkpoints"
    config.LeaderLeasesTable = "infra.consumer_leader_leases"

    if err := migrations.GeneratePostgres(&config); err != nil {
        log.Fatal(err)
    }
}
```

The generated migration creates:

- `consumer_instances`
- `consumer_assignments`
- `consumer_checkpoints`
- `consumer_leader_leases`

It also creates schemas automatically when a configured table name includes a schema prefix.

## Running multiple consumer instances

To scale horizontally, start multiple instances of the same consumer daemon configuration against the same PostgreSQL database.

Each instance will:

- register itself with a unique instance ID
- heartbeat into `consumer_instances`
- observe leader election
- receive a subset of handler assignments
- stop processing handlers that are reassigned elsewhere

This makes scaling operationally simple: add more consumer daemon processes and let PostgreSQL-backed assignment rebalancing distribute the handlers.

On startup, an instance prunes `consumer_instances` rows whose heartbeats are older than twice the configured heartbeat timeout and fails startup if that cleanup fails. That cleanup is intentionally more conservative than rebalance liveness detection. If an instance ever loses its own registration row later, it shuts down instead of continuing to run invisibly.

### Running multiple domain daemons in a single process (`errgroup`)

When building modular monoliths or multi-context services, applications often run multiple independent `Daemon` instances within a single OS process (e.g. separate domain stores like `ledger.events`, `billing.events`, each with dedicated handlers, checkpoints, and leases).

The `*consumer.Daemon` is designed to be a seamless citizen in [`golang.org/x/sync/errgroup`](https://pkg.go.dev/golang.org/x/sync/errgroup) workflows:

- **Clean shutdown**: `daemon.Start(ctx)` returns `nil` when `ctx` is canceled (both during steady-state processing and during startup registration), preventing canceled contexts from polluting `errgroup.Wait()`.
- **Fatal failure propagation**: Fatal faults (e.g. `ErrConsecutiveFailures`) return non-nil errors, immediately triggering `errgroup` context cancellation for sibling daemons.
- **Graceful batch draining**: When `ctx` is canceled, in-flight batches are granted up to `WithShutdownTimeout(d)` (default 5s) to commit before forced cancellation.
- **Startup readiness barrier (`WaitReady`)**: Callers invoking `go daemon.Start(ctx)` can await `daemon.WaitReady(readyCtx)` before appending live events so `consumer_instances`, initial `WithStartFromHead()` checkpoints, handler registrations, and background loops are guaranteed to exist without polling `consumer_instances`. If startup fails validation/initialization or stops before becoming ready, `WaitReady` unblocks immediately with that error (or `ErrStoppedBeforeReady` on pre-ready cancellation/`Stop`).
- **State inspection**: `daemon.IsRunning()` and `daemon.IsLeader()` allow HTTP readiness and health probes (`/healthz`, `/readyz`) to query status without out-of-band queries.

#### Example: Multi-Daemon worker process

```go
package main

import (
    "context"
    "log"
    "os/signal"
    "syscall"
    "time"

    "golang.org/x/sync/errgroup"

    "eventsalsa.dev/consumer"
)

func main() {
    ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
    defer stop()

    // 1. Initialize domain daemons with lease leader election.
    // ledgerHandlers and billingHandlers are []any, so any handler shape can be registered.
    ledgerDaemon, err := consumer.New(db, ledgerStore, consumer.FromHandlers(ledgerHandlers...),
        consumer.WithLeaderStrategy(consumer.LeaderStrategyLease),
        consumer.WithLeaderLeasesTable("ledger.consumer_leader_leases"),
        consumer.WithInstancesTable("ledger.consumer_instances"),
        consumer.WithAssignmentsTable("ledger.consumer_assignments"),
        consumer.WithCheckpointsTable("ledger.consumer_checkpoints"),
        consumer.WithShutdownTimeout(15*time.Second),
    )
    if err != nil {
        log.Fatal(err)
    }

    billingDaemon, err := consumer.New(db, billingStore, consumer.FromHandlers(billingHandlers...),
        consumer.WithLeaderStrategy(consumer.LeaderStrategyLease),
        consumer.WithLeaderLeasesTable("billing.consumer_leader_leases"),
        consumer.WithInstancesTable("billing.consumer_instances"),
        consumer.WithAssignmentsTable("billing.consumer_assignments"),
        consumer.WithCheckpointsTable("billing.consumer_checkpoints"),
        consumer.WithShutdownTimeout(15*time.Second),
    )
    if err != nil {
        log.Fatal(err)
    }

    daemons := []*consumer.Daemon{ledgerDaemon, billingDaemon}

    // 2. Coordinate concurrent execution via errgroup
    g, gCtx := errgroup.WithContext(ctx)
    for _, d := range daemons {
        g.Go(func() error {
            return d.Start(gCtx)
        })
    }

    // Optional: block until every daemon has finished initialization (including
    // WithStartFromHead checkpoints) before opening HTTP routes or producers.
    // for _, d := range daemons {
    //     if err := d.WaitReady(gCtx); err != nil {
    //         log.Fatalf("consumer worker failed startup readiness: %v", err)
    //     }
    // }

    if err := g.Wait(); err != nil {
        log.Fatalf("consumer worker exited with fatal error: %v", err)
    }
}
```

#### Operational considerations for multi-daemon processes

1. **Connection Pool Sizing:** `consumer` has no handler-concurrency cap option — each assigned handler runs in its own goroutine, so up to all assigned handlers in a daemon can execute batches concurrently. Ensure your shared `pgxpool.Pool` has sufficient connections for all concurrent daemons:
   $$\text{PoolSize}_{\text{min}} \ge N_{\text{daemons}} \times (1 + H_{\text{assigned}}) + \text{Headroom}$$

   where $H_{\text{assigned}}$ is the maximum number of handlers assigned concurrently to a single daemon. Detached projections and reactors run `Handle` or `React` outside any daemon transaction, so they hold a pooled connection only for their short probe and checkpoint transactions (or any downstream PostgreSQL transactions a reactor opens itself). Transactional projections hold one connection for the duration of each batch transaction, and `consumer.LeaderStrategyAdvisory` pins one additional connection per daemon.
2. **Advisory Lock Namespacing & Lease Tables:** When `consumer.LeaderStrategyAdvisory` runs with schema-qualified or custom consumer tables (such as `ordering.consumer_*` and `payments.consumer_*`), each daemon automatically derives a deterministic FNV-1a advisory lock key from its metadata table namespace (preserving `postgres.LeaderLockKey` only for default unqualified/`public` tables). Override it explicitly with `consumer.WithLeaderLockKey(key)` when daemons need custom lock isolation, or switch to `consumer.LeaderStrategyLease` with domain-specific lease tables when running behind PgBouncer in transaction pooling mode.
3. **One Registry per Set of Consumer Tables:** Do not share the same consumer metadata tables (`consumer_instances`, `consumer_assignments`, `consumer_leader_leases`, `consumer_checkpoints`) between two daemons with different handler registries. Leader election and handler assignment assume every instance participating in a table namespace registers the same set of handlers; mismatches cause assignment conflicts and missed handlers. Run one daemon per registry, or isolate each daemon with its own schema or table names.
3. **Distinct NOTIFY Channels:** If using `consumer.DispatcherStrategyNotify`, assign each domain daemon a unique channel via `consumer.WithNotifyChannel("domain_events")` to prevent wakeup crosstalk.

## Observability and telemetry

The consumer daemon exposes internal runtime events and metrics via a pluggable `Observer` interface without executing any extra out-of-band database polling queries:

```go
type Observer interface {
    OnBatchProcessed(ctx context.Context, stats BatchStats)
    OnHeartbeat(ctx context.Context, stats DaemonStats)
    OnHandlerDegraded(ctx context.Context, stats DegradedStats)
    OnPoisonBatchSkipped(ctx context.Context, stats PoisonBatchStats)
    OnRebalance(ctx context.Context, assignments map[string]uuid.UUID)
    OnUnregisteredHandlerAssigned(ctx context.Context, stats UnregisteredHandlerStats)
}
```

### Telemetry data structures

- **`BatchStats`**: contains batch execution latency (`Duration`), composite checkpoint cursors (`StartTransactionID`/`StartPosition`, `LastTransactionID`/`LastPosition`, `HeadTransactionID`/`HeadPosition`), calculated event lag (`Lag = HeadPosition - LastPosition` when `HeadPosition > LastPosition`, `1` as a lower bound when `HeadTransactionID > LastTransactionID` with `HeadPosition <= LastPosition`, or `0` when caught up), throughput counts (`EventsRead` for the window and `EventsHandled` for events applied after registration filtering), `Detached` and `IsReactor` flags, and error status (`Error`).
- **`DaemonStats`**: contains instance UUID (`InstanceID`) and leadership status (`IsLeader`).
- **`DegradedStats`**: contains the handler name (`HandlerName`), the time of the first failure in the current run (`FirstFailureAt`), the consecutive failure count, the `IsReactor` flag, and the last error, reported for failures that do not stop the daemon.
- **`PoisonBatchStats`**: contains the handler name (`HandlerName`), the checkpoint cursor target skipped to (`TargetTransactionID`, `TargetPosition`), the event count, the `IsReactor` flag, and the cause, reported after a poison handler records a batch or isolated event.

### Convenience utilities

- **`NoopObserver`**: empty struct implementing all `Observer` methods. Embed it into your struct to implement only the callbacks you need.
- **`MultiObserver(observers ...Observer) (Observer, error)`**: combines multiple observers (e.g. Prometheus + OpenTelemetry + structured logger) into a single composite listener, flattening nested multi-observers and returning `ErrEmptyObservers` or `ErrNilObserver` if empty or given a nil/typed-nil observer.

### Prometheus metrics recipe

```go
package main

import (
    "context"

    "github.com/prometheus/client_golang/prometheus"
    "github.com/prometheus/client_golang/prometheus/promauto"

    "eventsalsa.dev/consumer"
)

type PrometheusObserver struct {
    consumer.NoopObserver
    batchDuration *prometheus.HistogramVec
    lagGauge      *prometheus.GaugeVec
    eventsHandled *prometheus.CounterVec
    checkpointPos *prometheus.GaugeVec
}

func NewPrometheusObserver() *PrometheusObserver {
    return &PrometheusObserver{
        batchDuration: promauto.NewHistogramVec(prometheus.HistogramOpts{
            Name: "consumer_batch_duration_seconds",
            Help: "Duration of consumer batch processing in seconds.",
        }, []string{"handler", "status"}),
        lagGauge: promauto.NewGaugeVec(prometheus.GaugeOpts{
            Name: "consumer_lag_events",
            Help: "Current handler lag in global events behind event store head.",
        }, []string{"handler"}),
        checkpointPos: promauto.NewGaugeVec(prometheus.GaugeOpts{
            Name: "consumer_checkpoint_position",
            Help: "Current global checkpoint position reached by handler.",
        }, []string{"handler"}),
        eventsHandled: promauto.NewCounterVec(prometheus.CounterOpts{
            Name: "consumer_events_handled_total",
            Help: "Total number of events handled.",
        }, []string{"handler"}),
    }
}

func (p *PrometheusObserver) OnBatchProcessed(_ context.Context, stats consumer.BatchStats) {
    status := "success"
    if stats.Error != nil {
        status = "error"
    }

    p.batchDuration.WithLabelValues(stats.HandlerName, status).Observe(stats.Duration.Seconds())
    p.lagGauge.WithLabelValues(stats.HandlerName).Set(float64(stats.Lag))
    p.checkpointPos.WithLabelValues(stats.HandlerName).Set(float64(stats.LastPosition))
    p.eventsHandled.WithLabelValues(stats.HandlerName).Add(float64(stats.EventsHandled))
}
```

See [`examples/telemetry/main.go`](examples/telemetry/main.go) for a complete runnable sample and [`examples/README.md`](examples/README.md) for the full set of examples covering all six handler shapes, `migrate-gen`, `NOTIFY` dispatching, lease leadership, and multi-daemon schema isolation.

## Development

### Clone and set up

```bash
git clone https://github.com/eventsalsa/eventsalsa.git
cd consumer
go mod download
```

### Common commands

```bash
make build
make test
make lint
make test-integration
```

### Make targets

| Target | Description |
| --- | --- |
| `make help` | Show available targets |
| `make test` | Run the default test suite |
| `make test-unit` | Run unit tests with race detection and coverage |
| `make test-integration` | Run integration tests (automatically manages PostgreSQL via testcontainers-go) |
| `make test-integration-local` | Alias for `test-integration` |
| `make lint` | Run `golangci-lint` |
| `make fmt` | Run `gofmt` and `goimports` |
| `make build` | Build all packages |
| `make check` | Run all checks (lint, unit tests, integration tests) |

### Integration testing

Integration tests automatically provision and manage ephemeral PostgreSQL instances using `testcontainers-go` (requires Docker running locally).

To run against a pre-existing external PostgreSQL instance instead of using testcontainers, disable testcontainers and supply the connection variables:

```bash
TESTCONTAINERS=false \
POSTGRES_HOST=localhost \
POSTGRES_PORT=5432 \
POSTGRES_USER=postgres \
POSTGRES_PASSWORD=postgres \
POSTGRES_DB=eventsalsa_consumer_test \
make test-integration
```

## Notes

- The consumer module coordinates handlers; it does not replace the event store.
- The consumer depends on PostgreSQL for both persistence and coordination.
- For most applications, start with the poll dispatcher and move to notify mode when lower wakeup latency is needed.
