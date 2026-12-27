---
title: Consumer
description: Run projections and event handlers asynchronously with eventsalsa.dev/consumer.
---

`eventsalsa.dev/consumer` is the asynchronous event-consumption engine in the eventsalsa bundle. It builds on [`eventsalsa.dev/store`](../store/) and provides a horizontally scalable, PostgreSQL-native runtime for distributed projections and event handlers. See [Understanding event sourcing](../../event-sourcing/understanding-event-sourcing/) for how projections and reactions fit into an event-sourced architecture.

The consumer runtime is not a second event store. It reads the store's global log safely, manages checkpoints, and drives handlers forward without requiring Redis, ZooKeeper, or an external message broker just to coordinate which instance handles what.

At a practical level, the component covers:

- running handlers outside the request path for eventual consistency
- scaling handlers deterministically across multiple consumer instances
- checkpoint management and state updates across both PostgreSQL and external destinations
- PostgreSQL MVCC visibility-horizon progression ordered by composite `(transaction_id, global_position)` cursors (`store.Cursor`)
- configurable error classification, failure policies, and dead-letter handling
- pluggable real-time telemetry and metrics through a lightweight `Observer` interface

## Install the consumer

Add the module to your project:

```bash
go get eventsalsa.dev/consumer
```

In a typical deployment, the consumer runs alongside `eventsalsa.dev/store` and connects to the same PostgreSQL database. That means your database requires:

- the event-store tables from `eventsalsa.dev/store` (`events`, `stream_heads`)
- the consumer infrastructure tables from `eventsalsa.dev/consumer`

## Generate the consumer migration SQL

The quickest way to scaffold the infrastructure tables is the `migrate-gen` CLI:

```bash
go run eventsalsa.dev/consumer/cmd/migrate-gen \
  -output ./db/migrations \
  -filename 002_consumer_tables.sql
```

That command generates a SQL migration containing the metadata tables required by the daemon. Check that file into your migration system and apply it before starting the daemon.

If you need custom table names, the CLI provides dedicated flags:

```bash
go run eventsalsa.dev/consumer/cmd/migrate-gen \
  -output ./db/migrations \
  -instances-table infra.consumer_instances \
  -assignments-table infra.consumer_assignments \
  -checkpoints-table infra.consumer_checkpoints \
  -leader-leases-table infra.consumer_leader_leases
```

You can also invoke the `migrations` package directly from your Go tooling:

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

The generated migration creates four tables:

- `consumer_instances`: tracks active consumer instances and heartbeats
- `consumer_assignments`: maps handlers to live instances
- `consumer_checkpoints`: stores each handler's last processed `(last_transaction_id, last_position)` cursor
- `consumer_leader_leases`: manages active leader election leases

These tables form the consumer's control plane. They hold coordination state, ownership, and composite checkpoints rather than business domain data. When table names specify PostgreSQL schema prefixes, matching `CREATE SCHEMA IF NOT EXISTS ...` statements are emitted automatically.

## Minimum example

A minimal consumer deployment needs three pieces:

1. a database connection pool (`*pgxpool.Pool`)
2. an event store reader implementation (`eventsalsa.dev/store/postgres`)
3. a handler registry (`*consumer.Registry`) containing one or more handlers

Here is a projection handler. Projections implement `Name()` and `Handle(...)`:

```go
type OrderOverviewProjection struct{}

func (p *OrderOverviewProjection) Name() string {
	return "order_overview_v1"
}

func (p *OrderOverviewProjection) Handle(ctx context.Context, tx pgx.Tx, event store.PersistedEvent) error {
	_ = ctx
	_ = tx
	_ = event
	return nil
}
```

Register the projection with `consumer.NewRegistry()`, scoping it to the `"Order"` stream type via `consumer.OnStreamTypes(...)`, and pass the registry to `consumer.New(...)`:

```go
package main

import (
	"context"
	"log"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/consumer"
	storepostgres "eventsalsa.dev/store/postgres"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	connStr := "postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable"

	db, err := pgxpool.New(ctx, connStr)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	eventStore := storepostgres.NewStore(storepostgres.DefaultStoreConfig())

	registry := consumer.NewRegistry()
	if err := registry.Add(&OrderOverviewProjection{}, consumer.OnStreamTypes("Order")); err != nil {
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

If your projections do not need registration options, you can also build the registry in one call with `consumer.FromHandlers(&OrderOverviewProjection{})`.

`(*consumer.Daemon).Start(...)` blocks until the context is canceled or a fatal internal error occurs. When starting a daemon in a background goroutine alongside producers or readiness probes, call `daemon.WaitReady(ctx)` before seeding live traffic so initialization (instance registration, initial checkpoints including `Reactor` / `WithStartFromHead()` head lookups, handler registration, and background loops) is guaranteed to have completed first.

## Full configuration

The consumer daemon uses functional options. Most systems run well with the default configuration, but the runtime exposes full control over batching, polling intervals, timeouts, and table names:

```go
daemon, err := consumer.New(
	db,
	eventStore,
	registry,
	consumer.WithBatchSize(200),
	consumer.WithBatchPause(100*time.Millisecond),
	consumer.WithBatchTimeout(20*time.Second),
	consumer.WithDetachedApplyTimeout(15*time.Second),
	consumer.WithCheckpointTimeout(5*time.Second),
	consumer.WithShutdownTimeout(5*time.Second),
	consumer.WithMaxConsecutiveFailures(5),
	consumer.WithPollInterval(500*time.Millisecond),
	consumer.WithMaxPollInterval(10*time.Second),
	consumer.WithDispatcherInterval(200*time.Millisecond),
	consumer.WithHeartbeatInterval(5*time.Second),
	consumer.WithHeartbeatTimeout(30*time.Second),
	consumer.WithRebalanceInterval(5*time.Second),
	consumer.WithDispatcherStrategy(consumer.DispatcherStrategyPoll),
	consumer.WithLeaderStrategy(consumer.LeaderStrategyLease),
	consumer.WithLeaderLeasesTable("consumer_leader_leases"),
	consumer.WithObserver(observer),
	consumer.WithLogger(logger),
)
if err != nil {
	log.Fatal(err)
}
```

| Option | Default | Description |
| --- | --- | --- |
| `WithBatchSize(n)` | `100` | Maximum number of events fetched and processed per batch window. |
| `WithBatchPause(d)` | `200ms` | Pause between consecutive catch-up batches when a full window was read. |
| `WithBatchTimeout(d)` | `30s` | Maximum duration for a single batch processing cycle. |
| `WithDetachedApplyTimeout(d)` | `30s` | Maximum duration for the external apply phase of a detached handler; effective budget is `min(BatchTimeout, DetachedApplyTimeout)`. |
| `WithCheckpointTimeout(d)` | `5s` | Independent timeout budget for the post-apply checkpoint transaction of a detached handler. |
| `WithShutdownTimeout(d)` | `5s` | Maximum duration to wait for graceful daemon shutdown and batch draining. |
| `WithMaxConsecutiveFailures(n)` | `5` | Fatal threshold for consecutive unclassified batch errors under `FailurePolicyFailFast`. |
| `WithPollInterval(d)` | `1s` | Base interval for handler polling loops. |
| `WithMaxPollInterval(d)` | `30s` | Maximum interval used during adaptive exponential backoff. |
| `WithDispatcherInterval(d)` | `200ms` | Polling interval used by the wakeup dispatcher. |
| `WithHeartbeatInterval(d)` | `5s` | How frequently an instance refreshes its liveness heartbeat. |
| `WithHeartbeatTimeout(d)` | `30s` | Age after which an instance is considered dead by the leader. |
| `WithRebalanceInterval(d)` | `5s` | How frequently the leader evaluates handler assignment rebalancing. |
| `WithDispatcherStrategy(strategy)` | `poll` | Wakeup strategy: `DispatcherStrategyPoll` or `DispatcherStrategyNotify`. |
| `WithNotifyConnectionString(connStr)` | empty | Dedicated PostgreSQL connection string for `LISTEN`/`NOTIFY`. |
| `WithNotifyChannel(channel)` | empty | Notification channel for notify-based dispatching. |
| `WithLeaderStrategy(strategy)` | `advisory` | Leader coordination: `LeaderStrategyAdvisory` or `LeaderStrategyLease`. |
| `WithLeaderLockKey(key)` | derived per table namespace | Explicit advisory lock key override for `LeaderStrategyAdvisory` (`postgres.LeaderLockKey` for default tables). |
| `WithLeaderLeasesTable(name)` | `consumer_leader_leases` | Lease table name for lease-based leader election. |
| `WithInstancesTable(name)` | `consumer_instances` | Instance registration table name. |
| `WithAssignmentsTable(name)` | `consumer_assignments` | Handler assignment table name. |
| `WithCheckpointsTable(name)` | `consumer_checkpoints` | Checkpoint tracking table name. |
| `WithObserver(observer)` | `nil` | Pluggable telemetry and lifecycle listener. |
| `WithLogger(logger)` | `store.NoOpLogger{}` | Structured logger integration. |

## Batching and Transactions

The consumer processes events in batches within database transactions. This ensures high catch-up throughput and consistency.

### `BatchSize`

`WithBatchSize(...)` controls how many rows the daemon reads in each batch window.

- **Smaller batches**: shorter transaction durations, lower lock contention, and lower retry overhead on failures.
- **Larger batches**: higher throughput when catching up on backlogs and fewer round trips to PostgreSQL.

### Atomic Checkpointing

For SQL-backed read models, the daemon supplies the active `pgx.Tx` transaction to `Handle(ctx, tx, event)`. The projection handler updates the read model tables using this transaction, and the daemon writes the updated checkpoint inside the exact same transaction before committing.

This provides atomic consistency: either both the read model mutations and the checkpoint update succeed and commit together, or both roll back on failure.

:::tip
Projections must **never** call `Commit()` or `Rollback()` on the provided `tx`. The daemon manages the transaction lifecycle.
:::

## Stream and Event Filtering

Handlers can be scoped at registration time to process only specific streams or events:

- **`consumer.OnStreamTypes(streamTypes ...string)`**: filters events by `StreamType` (e.g. `"Order"`, `"Payment"`).
- **`consumer.OnEventTypes(eventTypes ...string)`**: filters events by `EventType` (e.g. `"OrderPlaced"`, `"OrderConfirmed"`).

```go
registry := consumer.NewRegistry()

_ = registry.Add(&OrderOverviewProjection{}, consumer.OnStreamTypes("Order"))
_ = registry.Add(&AuditLogProjection{}, consumer.OnEventTypes("UserRegistered", "PasswordReset"))
```

Events that do not match the filter are skipped cleanly in memory without invoking `Handle` or `React`, while the handler checkpoint still advances safely to the unscoped batch cursor `(last_transaction_id, last_position)`.

## Initial start positions (`WithStartFrom*`)

When `Daemon.Start` initializes handlers, missing rows in `consumer_checkpoints` are seeded once with `INSERT ... ON CONFLICT (handler_name) DO NOTHING`:

| Option | Behavior when checkpoint row is missing | Existing checkpoint row on restart / rebalance |
| :--- | :--- | :--- |
| `WithStartFromBeginning()` *(default for projections)* | Seeds `(0, 0)` and replays all history from the beginning. Pass explicitly to a `Reactor` or `TxReactor` when historical replay is intentionally desired. | Preserved; resumes from stored cursor. |
| `WithStartFromHead()` *(default for `Reactor` and `TxReactor`)* | Queries `store.HeadReader.GetHead` behind `pg_snapshot_xmin` and skips prior settled events (seeding `(0, 0)` on an empty store). | Preserved; resumes from stored cursor. |
| `WithStartFromCursor(cursor)` | Seeds the supplied `store.Cursor` (useful after an offline historical backfill or pinning a new `Reactor` / `TxReactor` to a known cursor). Requires `TransactionID > 0` and `GlobalPosition >= 0`. | Preserved; resumes from stored cursor. |

:::caution[Projections default to `(0, 0)`; `Reactor`s and `TxReactor`s default to settled head]
Read-model projections (`TxProjection`, `TxBatchProjection`, `DetachedProjection`, `DetachedBatchProjection`) default to **`WithStartFromBeginning()`** `(0, 0)` so read models deterministically build from event history. **`Reactor`s and `TxReactor`s** default to **`WithStartFromHead()`** so adding a new side-effecting reactor or transactional policy to an existing database with millions of historical events never accidentally fires historical emails, webhooks, or commands.

**Watch out for the flip side:** If historical replay *is* intended for a new `Reactor` or `TxReactor` (such as idempotent workflow catch-up or a rolling rollout where producers may emit events before worker pods finish `WaitReady`), pass **`consumer.WithStartFromBeginning()`** or **`consumer.WithStartFromCursor(...)`** explicitly. In tests and greenfield startups, always await `daemon.WaitReady(ctx)` before seeding live traffic (empty stores still initialize at `(0, 0)`).
:::

Two important PostgreSQL and operational guarantees apply:

1. **MVCC-safe head lookup:** `WithStartFromHead()` queries `GetHead` inside a read-only transaction before creating checkpoint rows. Any older in-flight write transaction holds `pg_snapshot_xmin` behind itself, so neither uncommitted writes nor concurrent transactions invisible behind `xmin` are skipped.
2. **Deleting a checkpoint row restarts seeding rules:** Once a row exists in `consumer_checkpoints`, `ON CONFLICT DO NOTHING` guarantees it is never overwritten (even if its cursor is `(0, 0)`). Conversely, manually running `DELETE FROM consumer_checkpoints WHERE handler_name = ...` on a `Reactor` (or any handler configured with `WithStartFromHead()`) will cause its next restart to jump forward to the *current* head rather than replaying from `0`.

```go
// Real-time email reactor deployed on an existing store (defaults to WithStartFromHead()).
_ = registry.AddReactor(
	&OrderConfirmedEmailReactor{},
	consumer.OnEventTypes("OrderConfirmed"),
)

// Idempotent workflow reactor that intentionally replays historical events from (0, 0).
_ = registry.AddReactor(
	&OrderWorkflowCatchupReactor{},
	consumer.WithStartFromBeginning(),
)

// Backfilled read model seeded separately up to backfillCursor.
_ = registry.AddTxProjection(
	&OrderSalesSummaryProjection{},
	consumer.WithStartFromCursor(backfillCursor),
)
```

## Consumer shapes: projections, batching, and reactors

In the examples so far, `OrderOverviewProjection` implemented `consumer.TxProjection`, which is **single-event and transaction-attached** (`Handle(ctx, tx, event)`): the daemon calls `Handle` once per event inside the PostgreSQL transaction that also persists the checkpoint.

Depending on whether your handler maintains a read model or triggers reactive side effects, `eventsalsa.dev/consumer` supports **six handler shapes**:

<div class="diagram-light">

![Consumer transaction-attached and transaction-detached handler shapes and checkpoint boundaries](../../../../assets/diagrams/consumer-shapes.jpg)

</div>

<div class="diagram-dark">

![Consumer transaction-attached and transaction-detached handler shapes and checkpoint boundaries](../../../../assets/diagrams/consumer-shapes-dark.jpg)

</div>

| Shape | Method Signature | Transaction Scope | Default Start Position | Default Failure Policy | Partial-Batch Commit | Typical Use Case |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `TxProjection` | `Handle(ctx, tx, event)` | Daemon `tx` | `WithStartFromBeginning` | `FailurePolicyFailFast` | No (whole-batch rollback) | Single-row PostgreSQL read models updated atomically with checkpoint |
| `TxBatchProjection` | `Handle(ctx, tx, events)` | Daemon `tx` | `WithStartFromBeginning` | `FailurePolicyFailFast` | No (whole-batch rollback) | Bulk SQL upserts or batched read-model writes inside `tx` |
| `DetachedProjection` | `Handle(ctx, event)` | None (at-least-once) | `WithStartFromBeginning` | `FailurePolicyRetry` | Opt-in via `WithPartialBatchCommit` or `WithMaxRetries(n)` | External search indexes, caches, or HTTP APIs |
| `DetachedBatchProjection` | `Handle(ctx, events)` | None (at-least-once) | `WithStartFromBeginning` | `FailurePolicyRetry` | No (whole-batch) | Bulk external APIs (analytics ingestion, search bulk import) |
| `Reactor` | `React(ctx, event)` | None (at-least-once) | `WithStartFromHead` | `FailurePolicyRetry` | Enabled by default | Webhooks, emails, notifications, and downstream command dispatch |
| `TxReactor` | `React(ctx, tx, event)` | Daemon `tx` | `WithStartFromHead` | `FailurePolicyFailFast` | No (whole-batch rollback) | Atomic local SQL outbox rows or policy state without network I/O |

Because Go does not allow overloaded methods with different signatures on the same type, each projection implements one `Handle` signature, while reactors implement `React`. `registry.Add(...)` and `consumer.FromHandlers(...)` infer the shape automatically, or you can use the explicit typed registration methods (`AddTxProjection`, `AddTxBatchProjection`, `AddDetachedBatchProjection`, `AddDetachedProjection`, `AddReactor`, `AddTxReactor`).

### 1. Transactional batch projections (`TxBatchProjection`)

Use `TxBatchProjection` when your read model lives in the **same PostgreSQL database**, but executing a separate SQL statement per event creates unnecessary round-trip overhead during high-throughput bursts or historical replays.

Typical use cases include:
- **In-memory pre-aggregation / rollups**: Summing counters, quantities, or ledger deltas across a batch of events in Go memory and flushing one consolidated update per affected row.
- **Multi-row bulk inserts / upserts**: Writing an entire batch of rows in a single SQL round trip using `UNNEST` or `pgx.Batch` while keeping the read model update atomic with the handler checkpoint.

Here is an example that aggregates `OrderLineAdded` events across a batch window in memory and updates a `product_daily_sales_v1` rollup table in a single `UNNEST` upsert inside `tx`:

```go
package projections

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/store"
)

type OrderLineAdded struct {
	SKU            string `json:"sku"`
	Quantity       int    `json:"quantity"`
	UnitPriceCents int64  `json:"unit_price_cents"`
}

type ProductDailySalesProjection struct{}

func (p *ProductDailySalesProjection) Name() string {
	return "product_daily_sales_v1"
}

func (p *ProductDailySalesProjection) Handle(ctx context.Context, tx pgx.Tx, events []store.PersistedEvent) error {
	type bucketKey struct {
		day time.Time
		sku string
	}
	type bucketDelta struct {
		unitsSold    int64
		revenueCents int64
		lastTxID     uint64
		lastPos      int64
	}

	// 1. Collapse all events in the batch window into per-(day, sku) deltas in memory
	deltas := make(map[bucketKey]*bucketDelta)
	for _, event := range events {
		if event.EventType != "OrderLineAdded" {
			continue
		}

		var line OrderLineAdded
		if err := json.Unmarshal(event.Payload, &line); err != nil {
			return fmt.Errorf("unmarshal OrderLineAdded at pos %d: %w", event.GlobalPosition, err)
		}

		key := bucketKey{
			day: event.CreatedAt.UTC().Truncate(24 * time.Hour),
			sku: line.SKU,
		}
		d, exists := deltas[key]
		if !exists {
			d = &bucketDelta{}
			deltas[key] = d
		}
		d.unitsSold += int64(line.Quantity)
		d.revenueCents += int64(line.Quantity) * line.UnitPriceCents
		d.lastTxID = event.TransactionID
		d.lastPos = event.GlobalPosition
	}

	if len(deltas) == 0 {
		return nil
	}

	// 2. Flush all aggregated buckets in a single multi-row SQL upsert
	days := make([]time.Time, 0, len(deltas))
	skus := make([]string, 0, len(deltas))
	units := make([]int64, 0, len(deltas))
	revenues := make([]int64, 0, len(deltas))
	txIDs := make([]string, 0, len(deltas))
	positions := make([]int64, 0, len(deltas))

	for k, d := range deltas {
		days = append(days, k.day)
		skus = append(skus, k.sku)
		units = append(units, d.unitsSold)
		revenues = append(revenues, d.revenueCents)
		txIDs = append(txIDs, strconv.FormatUint(d.lastTxID, 10))
		positions = append(positions, d.lastPos)
	}

	_, err := tx.Exec(ctx, `
		INSERT INTO product_daily_sales_v1 (sale_date, sku, units_sold, revenue_cents, last_transaction_id, last_global_position)
		SELECT * FROM UNNEST($1::date[], $2::text[], $3::bigint[], $4::bigint[], $5::text[]::xid8[], $6::bigint[])
		ON CONFLICT (sale_date, sku) DO UPDATE
		SET units_sold           = product_daily_sales_v1.units_sold + EXCLUDED.units_sold,
		    revenue_cents        = product_daily_sales_v1.revenue_cents + EXCLUDED.revenue_cents,
		    last_transaction_id  = EXCLUDED.last_transaction_id,
		    last_global_position = EXCLUDED.last_global_position
		WHERE (product_daily_sales_v1.last_transaction_id, product_daily_sales_v1.last_global_position)
		    < (EXCLUDED.last_transaction_id, EXCLUDED.last_global_position)
	`, days, skus, units, revenues, txIDs, positions)
	return err
}
```

Register the batch projection with `registry.Add` or `registry.AddTxBatchProjection`:

```go
_ = registry.AddTxBatchProjection(&ProductDailySalesProjection{}, consumer.OnEventTypes("OrderLineAdded"))
```

### 2. Detached batch projections (`DetachedBatchProjection`)

Use `DetachedBatchProjection` when your read model lives **outside PostgreSQL** and the destination provides a **bulk ingestion API**, such as **Typesense**, Elasticsearch, OpenSearch, or ClickHouse.

Instead of holding a PostgreSQL transaction open during external network calls or issuing hundreds of individual HTTP requests, the daemon:
1. Reads the committed MVCC batch window and releases the database connection.
2. Calls `Handle(ctx, events)` with **no database transaction or row locks held**.
3. Persists the updated composite checkpoint in a short, separate transaction once `Handle` succeeds.

Here is an example indexing catalog events into **Typesense** using its bulk document import endpoint (`upsert` action) rather than singular document mutations:

```go
package projections

import (
	"context"
	"encoding/json"
	"fmt"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/store"
)

type ProductUpserted struct {
	Title       string   `json:"title"`
	Category    string   `json:"category"`
	PriceCents  int64    `json:"price_cents"`
	InStock     bool     `json:"in_stock"`
	SearchTags  []string `json:"search_tags"`
}

type TypesenseProductDoc struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Category      string   `json:"category"`
	PriceCents    int64    `json:"price_cents"`
	InStock       bool     `json:"in_stock"`
	SearchTags    []string `json:"search_tags"`
	StreamVersion int64    `json:"stream_version"`
}

type TypesenseBulkImporter interface {
	ImportDocuments(ctx context.Context, collection string, docs []TypesenseProductDoc) error
}

type TypesenseCatalogProjection struct {
	importer TypesenseBulkImporter
}

func NewTypesenseCatalogProjection(importer TypesenseBulkImporter) *TypesenseCatalogProjection {
	return &TypesenseCatalogProjection{importer: importer}
}

func (p *TypesenseCatalogProjection) Name() string {
	return "typesense_catalog_v1"
}

func (p *TypesenseCatalogProjection) Handle(ctx context.Context, events []store.PersistedEvent) error {
	// Collapse to the latest event per product stream within the batch window
	latestByProduct := make(map[string]TypesenseProductDoc, len(events))

	for _, event := range events {
		var payload ProductUpserted
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			// Malformed JSON cannot be fixed by retrying
			return failure.Permanent(fmt.Errorf("unmarshal product %s: %w", event.StreamID, err))
		}

		latestByProduct[event.StreamID] = TypesenseProductDoc{
			ID:            event.StreamID,
			Title:         payload.Title,
			Category:      payload.Category,
			PriceCents:    payload.PriceCents,
			InStock:       payload.InStock,
			SearchTags:    payload.SearchTags,
			StreamVersion: event.StreamVersion,
		}
	}

	if len(latestByProduct) == 0 {
		return nil
	}

	docs := make([]TypesenseProductDoc, 0, len(latestByProduct))
	for _, doc := range latestByProduct {
		docs = append(docs, doc)
	}

	// Send the entire batch to Typesense's bulk import endpoint in one HTTP request
	if err := p.importer.ImportDocuments(ctx, "products", docs); err != nil {
		return failure.Retryable(fmt.Errorf("typesense bulk import: %w", err))
	}

	return nil
}
```

Register it on the registry:

```go
_ = registry.AddDetachedBatchProjection(
	NewTypesenseCatalogProjection(typesenseClient),
	consumer.OnStreamTypes("Product"),
)
```

### 3. Detached single-event projections (`DetachedProjection`)

Use `DetachedProjection` when your read model lives in an **external data store outside PostgreSQL** (such as Redis, DynamoDB, MongoDB, or an external HTTP API) and event traffic for that projection is low to moderate, or each event maps naturally to a single key/document operation where custom batch-aggregation logic is unnecessary.

Like `DetachedBatchProjection`, the handler runs without holding a PostgreSQL connection or transaction lock, and the checkpoint is persisted in a fast transaction after the batch window completes.

Here is an example maintaining a customer's subscription tier in **Redis**:

```go
package projections

import (
	"context"
	"encoding/json"
	"fmt"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/store"
)

type SubscriptionTierChanged struct {
	PlanTier  string `json:"plan_tier"`
	ExpiresAt string `json:"expires_at"`
}

type RedisTierStore interface {
	SetCustomerTierIfNewer(ctx context.Context, customerID, tier, expiresAt string, streamVersion int64) error
}

type CustomerTierCacheProjection struct {
	cache RedisTierStore
}

func NewCustomerTierCacheProjection(cache RedisTierStore) *CustomerTierCacheProjection {
	return &CustomerTierCacheProjection{cache: cache}
}

func (p *CustomerTierCacheProjection) Name() string {
	return "customer_tier_cache_v1"
}

func (p *CustomerTierCacheProjection) Handle(ctx context.Context, event store.PersistedEvent) error {
	var payload SubscriptionTierChanged
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return failure.Permanent(fmt.Errorf("unmarshal SubscriptionTierChanged: %w", err))
	}

	if err := p.cache.SetCustomerTierIfNewer(
		ctx,
		event.StreamID,
		payload.PlanTier,
		payload.ExpiresAt,
		event.StreamVersion,
	); err != nil {
		return failure.Retryable(fmt.Errorf("redis update customer tier: %w", err))
	}

	return nil
}
```

Register it with `registry.Add` or `registry.AddDetachedProjection`:

```go
_ = registry.AddDetachedProjection(
	NewCustomerTierCacheProjection(redisStore),
	consumer.OnEventTypes("SubscriptionTierChanged"),
)
```

### Detached execution semantics, idempotency, and timeout budgets

Because detached projections (`DetachedProjection` and `DetachedBatchProjection`) apply changes outside the PostgreSQL checkpoint transaction, delivery is **at-least-once**. Events in a batch can be applied more than once if:
- the process crashes after the external apply succeeds but before the checkpoint transaction commits,
- the post-apply checkpoint transaction encounters a serialization conflict or ownership rebalance, or
- a batch fails partway through (`k` of `N` events) and is retried on the next poll cycle.

Follow these guidelines when writing detached handlers:

1. **Idempotent writes with version guards**: Key external documents or cache entries deterministically (for example, by `event.StreamID`) and store `event.StreamVersion` or `event.GlobalPosition` alongside the record so replayed older events never overwrite newer state.
2. **Honor context cancellation**: The daemon bounds external apply execution with `WithDetachedApplyTimeout(d)` (default `30s`, capped by `WithBatchTimeout(d)`). Always pass `ctx` to your HTTP/database client so slow requests abort promptly when the deadline expires.
3. **Independent checkpoint budget**: The post-apply checkpoint transaction uses its own timeout budget (`WithCheckpointTimeout(d)`, default `5s`) rooted in the daemon's lifecycle context rather than inheriting the apply deadline. A slow external destination that finishes just before its deadline will never starve the subsequent PostgreSQL checkpoint write.

### 4. Reactive handlers (`Reactor`) & command dispatch

Use **`Reactor`** (`Name()` + `React(ctx, event)`) when an event triggers side effects (webhooks, notifications, external broker messages) or dispatches follow-up commands inside the same bounded context via `eventsalsa.dev/cqrs/command`. It defaults to settled head; see [Initial start positions (`WithStartFrom*`)](#initial-start-positions-withstartfrom) for replay overrides and `WaitReady` guidance.

- **Separate transaction lifecycle:** `React` runs outside the daemon's checkpoint transaction, so a downstream `cqrs/persistence/postgres` command bus or explicit `InTx` call opens its own short-lived database transaction cleanly.
- **Partial-batch prefix commit:** Unlike `DetachedProjection` (which defaults to failing whole batches for idempotent rebuilds), `Reactor` enables prefix checkpointing by default. If event `E2` in `[E0, E1, E2, E3]` fails, `E0` and `E1` advance the checkpoint immediately so they never replay when `E2` retries, and any poison skip isolates `[E2]` alone before resuming at `E3`. (You can opt a `DetachedProjection` into the same behavior with `consumer.WithPartialBatchCommit()`.)
- **Causal propagation:** When dispatching downstream commands inside the same bounded context, preserve trace and causation IDs with `postgres.ContextWithEventCausation(ctx, event)`:

```go
type OrderConfirmedReactor struct {
	bus *command.Bus
}

func (r *OrderConfirmedReactor) Name() string {
	return "order_confirmed_notification_reactor"
}

func (r *OrderConfirmedReactor) React(ctx context.Context, event store.PersistedEvent) error {
	ctx, err := cqrspostgres.ContextWithEventCausation(ctx, event)
	if err != nil {
		return err
	}
	return r.bus.Dispatch(ctx, SendOrderConfirmationCommand{OrderID: event.StreamID})
}
```

Register reactors with `registry.Add(...)` or `registry.AddReactor(...)` (defaulting to settled head, or passing `consumer.WithStartFromBeginning()` / `consumer.WithStartFromCursor(...)` when replay is intended) and optionally bounding retries with `consumer.WithMaxRetries(n)`:

```go
_ = registry.AddReactor(
	&OrderConfirmedReactor{bus: cmdBus},
	consumer.OnEventTypes("OrderConfirmed"),
	consumer.WithMaxRetries(3),
	consumer.WithPoisonHandler(dlq.Record),
)
```

### 5. Transactional reactive handlers (`TxReactor`)

Use **`TxReactor`** (`Name()` + `React(ctx, tx, event)`) when an intra-service policy writes pure local PostgreSQL rows (such as command outbox rows or local policy state) that must commit **atomically with the daemon's checkpoint update**:

- **Head-start default:** Like `Reactor`, `TxReactor` defaults to `WithStartFromHead()` so deploying a new policy on an existing database skips settled history (empty stores still seed `(0, 0)`). Pass `WithStartFromBeginning()` or `WithStartFromCursor(...)` explicitly when historical replay is desired.
- **Whole-batch rollback & `FailurePolicyFailFast` default:** Returning an error rolls back the entire batch and leaves the checkpoint unchanged (`partialCommit` is disabled; `WithPartialBatchCommit()` returns `ErrUnsupportedPartialCommit`). Unclassified errors default to `FailurePolicyFailFast`; pass `WithMaxRetries(n)` or `WithFailurePolicy(FailurePolicyRetry)` to opt into retry, and `WithPoisonHandler` for whole-batch dead-letter escalation.
- **Fast local SQL only:** Never call `Commit()`/`Rollback()` on `tx`, perform network/HTTP I/O, or dispatch directly to a `command.Bus` inside `TxReactor.React`.

```go
_ = registry.AddTxReactor(
	&OrderOutboxReactor{},
	consumer.OnEventTypes("OrderPlaced"),
	consumer.WithMaxRetries(3),
	consumer.WithPoisonHandler(dlq.RecordBatch),
)
```

### Outbox-free Watermill relay and partitioned concurrency

`eventsalsa.dev/consumer` deliberately does **not** embed an in-process partitioned worker pool, sliding-ack window, or built-in SQL `consumer_dead_letters` table. Each registered handler executes in commit-visibility order so `consumer_checkpoints` remains a clean monotonic high-water mark.

When a downstream pipeline needs **non-blocking execution**, **key-partitioned concurrency** across Kafka/NATS/RabbitMQ partitions, **cross-module contract translation**, or **shared broker dead-letter topics**, use a sequential `Reactor` as an outbox-free relay from PostgreSQL directly into **Watermill**:

```go
type DomainRelayReactor struct {
	pub   message.Publisher
	name  string
	topic string
}

func (r *DomainRelayReactor) Name() string { return r.name }

func (r *DomainRelayReactor) React(ctx context.Context, ev store.PersistedEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	msg, err := MessageFromPersistedEvent(ev)
	if err != nil {
		return failure.Permanent(err)
	}
	if pubErr := r.pub.Publish(r.topic, msg); pubErr != nil {
		if failure.IsPermanent(pubErr) {
			return pubErr
		}
		return failure.Retryable(pubErr)
	}
	return nil
}
```

Wiring `consumer.WithPoisonHandler` alongside **one shared Watermill `Router`** keeps dead-letter operations and bounded-context routing modular without creating a separate router per topic:
- **Relay failures (`consumer`):** Pair `WithMaxRetries` + `NewWatermillPoisonHandler` (`WithPoisonHandler`) so unrecoverable relay failures publish the single failing `store.PersistedEvent` onto `"eventsalsa.poison"` (with `middleware.ReasonForPoisonedKey`, `middleware.PoisonedHandlerKey`, and `eventsalsa_poison_source = "consumer_reactor"`) and advance `consumer_checkpoints` past it. Returning `err` from `PoisonHandler` stops only that handler so broken DLQ infrastructure never silently drops events.
- **Shared `Router` fan-out & module subscribers:** Mount each module's handlers (`ordering/infra/messaging`, `payments/infra/messaging`) onto ONE shared `Router` protected by unified `middleware.Recoverer`, `middleware.Retry.ShouldRetry`, and `middleware.PoisonQueueWithFilter` targeting `"eventsalsa.poison"`, keeping wire decoders isolated in `internal/<module>/infra/subscribers/`. *(Note: if an external integration stream needs independent checkpoint tracking or backpressure isolation from internal subscribers, register a second dedicated `consumer.Reactor` alongside the domain relay.)*
- **Causal propagation across hops:** When a Watermill handler dispatches follow-up commands into `cqrs/command`, rebuild `cqrs.Observability` with `TraceID` and `CausationID = eventsalsa_event_id` while leaving `CommandID` empty (see [Bridging settled events back into follow-up commands](../cqrs/persistence/#bridging-settled-events-back-into-follow-up-commands)).

Because the `events` log and `consumer_checkpoints` already provide atomic event capture behind PostgreSQL's `pg_snapshot_xmin` horizon, event-sourced services avoid creating or polling a separate Watermill SQL outbox table. Inspect the complete schema-isolated two-module implementation (`internal/ordering` + `internal/payments`) in [`cqrs/examples/with-event-sourcing/iteration-5`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-5) (and contrast it with `watermill-sql/v4` outbox tables per module in [`cqrs/examples/without-event-sourcing/iteration-4`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/without-event-sourcing/iteration-4)).

## Error classification, failure policies, and poison handlers

<div class="diagram-light">

![Error classification, exponential backoff retry, poison DLQ escalation, and fail-fast daemon stop flow](../../../../assets/diagrams/consumer-failure-dlq.jpg)

</div>

<div class="diagram-dark">

![Error classification, exponential backoff retry, poison DLQ escalation, and fail-fast daemon stop flow](../../../../assets/diagrams/consumer-failure-dlq-dark.jpg)

</div>

Not all handler failures should be treated the same way. A SQL syntax error in a local transactional projection usually indicates a bug that requires operator attention, whereas a `503 Service Unavailable` from a webhook endpoint or external search cluster should back off and retry without crashing the daemon, and a single malformed historical event payload may need to be routed to a dead-letter queue (DLQ).

### Classifying errors (`consumer/failure`)

Handlers can classify errors explicitly at the failure site using `eventsalsa.dev/consumer/failure`:

- **`failure.Retryable(err)`**: Marks `err` as a transient failure (network timeout, rate limit, HTTP 5xx). The daemon backs off exponentially up to `MaxPollInterval`, retries the batch (or up to `WithMaxRetries` if configured), emits `OnHandlerDegraded`, and **never** treats the failure as fatal.
- **`failure.Permanent(err)`**: Marks `err` as an unrecoverable failure that retrying cannot fix (malformed payload, schema violation). If a poison handler is registered, the failing batch or isolated event is handed to the poison handler and skipped; otherwise, the daemon stops only that handler and keeps all other handlers running.

```go
import "eventsalsa.dev/consumer/failure"

func (r *WebhookReactor) React(ctx context.Context, event store.PersistedEvent) error {
	if err := r.deliver(ctx, event); err != nil {
		if isTransientNetworkError(err) {
			return failure.Retryable(err)
		}
		return failure.Permanent(err)
	}
	return nil
}
```

Both functions wrap the original error, preserving `errors.Is` and `errors.As` inspection across error chains.

### Per-handler failure policies

When a handler returns an **unclassified** error, the daemon consults the handler's `FailurePolicy`. Each handler shape gets a sensible default:

- **Transactional handlers (`TxProjection`, `TxBatchProjection`, `TxReactor`)**: Default to `consumer.FailurePolicyFailFast`. After `WithMaxConsecutiveFailures(n)` (default `5`) consecutive unclassified errors, `daemon.Start(ctx)` returns `consumer.ErrConsecutiveFailures`.
- **Detached projections & reactors (`DetachedProjection`, `DetachedBatchProjection`, `Reactor`)**: Default to `consumer.FailurePolicyRetry`. Unclassified errors are retried with exponential backoff and reported via `OnHandlerDegraded` without crashing the daemon.

You can override the default policy or set a per-event/batch retry cap at registration time:

```go
_ = registry.AddReactor(
	&OrderConfirmedReactor{bus: commandBus},
	consumer.OnEventTypes("OrderConfirmed"),
	consumer.WithMaxRetries(3),
	consumer.WithPoisonHandler(dlq.Record),
)
```

`consumer.WithMaxRetries(n)` caps consecutive retryable or unclassified retry failures at `1 + n` failed attempts (1 initial attempt plus `n` retries) before escalating to `PoisonHandler` (if configured) or stopping only that handler (preserving daemon and sibling liveness). Note that `WithMaxRetries(n)` with `n > 0` defaults unspecified `FailurePolicy` to `FailurePolicyRetry` and cannot be combined with `FailurePolicyFailFast` (`ErrConflictingFailurePolicy`).

| Failure Scenario | Daemon Behavior |
| :--- | :--- |
| `failure.Retryable(err)` or context deadline/cancellation | Back off up to `MaxPollInterval`, retry up to `WithMaxRetries` (or forever if `0`), emit `OnHandlerDegraded` (never fatal). |
| `WithMaxRetries(n)` exhausted (poison handler returns `nil`) | Pass the isolated event (or batch for `DetachedBatchProjection`) to `PoisonHandler`, advance checkpoint past it, emit `OnPoisonBatchSkipped`, reset failures, continue. |
| `WithMaxRetries(n)` exhausted (no poison handler) | Stop only the affected handler and emit `OnHandlerDegraded`; daemon and sibling handlers keep running. |
| `failure.Permanent(err)` (no poison handler) | Stop the affected handler and emit `OnHandlerDegraded`; all other handlers and leadership continue running. |
| `failure.Permanent(err)` (poison handler returns `nil`) | Record the batch (or isolated failing event when partial commit is active) via `PoisonHandler`, advance checkpoint past it, emit `OnPoisonBatchSkipped`, continue. |
| `failure.Permanent(err)` (poison handler returns an error) | Stop the affected handler without advancing the checkpoint. |
| Unclassified error + `FailurePolicyFailFast` | Retry up to `MaxConsecutiveFailures`, then stop the daemon with `ErrConsecutiveFailures`. |
| Unclassified error + `FailurePolicyRetry` | Treated identically to `failure.Retryable(err)`. |

### Poison handlers (dead-letter queues)

Register a `consumer.WithPoisonHandler(...)` callback to capture and skip failures that hit `failure.Permanent(err)` or exhaust `consumer.WithMaxRetries(n)`. For a standalone PostgreSQL dead-letter queue implementation, see [`eventsalsa.dev/dlq`](../dlq/).

```go
_ = registry.AddDetachedBatchProjection(
	NewTypesenseCatalogProjection(typesenseClient),
	consumer.OnStreamTypes("Product"),
	consumer.WithPoisonHandler(func(
		ctx context.Context,
		handlerName string,
		events []store.PersistedEvent,
		cause error,
	) error {
		// Persist the failing events to your dead-letter table or object store
		return dlqStore.RecordBatch(ctx, handlerName, events, cause)
	}),
)
```

For whole-batch shapes (`TxProjection`, `TxBatchProjection`, `TxReactor`, `DetachedBatchProjection`, and default `DetachedProjection`), poison handling operates at the **whole-batch** level: the callback receives every event in the failing batch window and advances the checkpoint past the whole batch. For `Reactor` (and `DetachedProjection` configured with `consumer.WithPartialBatchCommit()` or `consumer.WithMaxRetries(n)`), succeeded prefix events commit first, `PoisonHandler` receives **only the single failing event**, the checkpoint skips past that event alone, and trailing events in the window continue cleanly on the next cycle.

`PoisonHandler` always runs **outside** the checkpoint transaction (`consumer_checkpoints` row locks are not held across external HTTP or broker I/O). Make custom Postgres or external DLQ sinks idempotent on `EventID` or `(handler_name, transaction_id, global_position)` in case a crash happens between recording the poison item and advancing the checkpoint.

### Configuration and registration errors

`consumer.New`, `Registry`, `MultiObserver`, and `consumer/postgres` validate inputs strictly and return explicit sentinel errors:

| Scope | Sentinel / Behavior |
| --- | --- |
| `consumer.New` options | `ErrNilOption`, `ErrNilDB`, `ErrNilStore`, `ErrNilRegistry`, `ErrNilDispatcher`, `ErrInvalidConfig` (including `HeartbeatInterval >= HeartbeatTimeout`), `ErrInvalidLeaderStrategy`, `ErrInvalidDispatcherStrategy`, `ErrInvalidRebalanceInterval` (`RebalanceInterval >= HeartbeatTimeout` under `LeaderStrategyLease`), `ErrMissingNotifyConnectionString`, `ErrMissingNotifyChannel`. |
| Daemon lifecycle | `ErrAlreadyStarted`, `ErrStoppedBeforeReady`, `ErrConsecutiveFailures`, `ErrInvalidPartialApplyState`. |
| `Registry` registration | `ErrNilHandler`, `ErrUnknownHandlerShape`, `ErrEmptyHandlerName`, `ErrDuplicateHandlerName`, `ErrInvalidFilter`, `ErrConflictingStartPosition`, `ErrInvalidStartCursor`, `ErrInvalidFailurePolicy`, `ErrInvalidMaxRetries`, `ErrConflictingFailurePolicy`, `ErrUnsupportedPartialCommit`. `Registry` accumulates multiple errors via `errors.Join`. |
| `consumer/postgres` | `ErrCheckpointNotFound`, `ErrEmptyTableName`, `ErrHandlerAssignmentNotFound`, `ErrInstanceRegistrationMissing`, `ErrLeaseNotHeld`. |
| `MultiObserver` | `ErrEmptyObservers`, `ErrNilObserver`. |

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

- **`BatchStats`**: contains handler name (`HandlerName`), batch execution latency (`Duration`), composite checkpoint cursors (`StartTransactionID`/`StartPosition`, `LastTransactionID`/`LastPosition`, `HeadTransactionID`/`HeadPosition`), calculated event lag (`Lag`), throughput counts (`EventsRead` for the window and `EventsHandled` for events applied after registration filtering), detached execution flag (`Detached`), reactor flag (`IsReactor`), and error status (`Error`). `Lag` is `0` when the checkpoint is at or ahead of the settled head (a head-behind-checkpoint regression is logged as an error rather than clamped silently inside `HeadPosition`); otherwise `Lag` is `HeadPosition - LastPosition`, or `1` when `HeadTransactionID > LastTransactionID` with `HeadPosition <= LastPosition` due to out-of-order sequence allocation. When partial-batch commit saves a prefix before an error, `LastTransactionID`/`LastPosition`, `Lag`, and `EventsHandled` reflect the committed prefix progress alongside the non-nil `Error`.
- **`DaemonStats`**: contains instance UUID (`InstanceID`) and leadership status (`IsLeader`).
- **`DegradedStats`**: contains handler name (`HandlerName`), timestamp of the first failure in the current run (`FirstFailureAt`), consecutive failure count (`ConsecutiveFailures`), reactor flag (`IsReactor`), and the latest error (`LastError`), emitted whenever a handler fails without crashing the daemon.
- **`PoisonBatchStats`**: contains handler name (`HandlerName`), composite checkpoint target skipped to (`TargetTransactionID`, `TargetPosition`), skipped event count (`EventCount`), reactor flag (`IsReactor`), and the failure cause (`Cause`).
- **`UnregisteredHandlerStats`**: contains handler name (`HandlerName`) and instance UUID (`InstanceID`), emitted via `OnUnregisteredHandlerAssigned` when `consumer_assignments` assigns a handler row that is not registered on the current daemon instance.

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
	batchDuration  *prometheus.HistogramVec
	lagGauge       *prometheus.GaugeVec
	eventsHandled  *prometheus.CounterVec
	checkpointPos  *prometheus.GaugeVec
	degradedTotal  *prometheus.CounterVec
	poisonSkipped  *prometheus.CounterVec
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
		degradedTotal: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "consumer_degraded_failures_total",
			Help: "Total non-fatal degraded failures experienced by handler.",
		}, []string{"handler"}),
		poisonSkipped: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "consumer_poison_batches_skipped_total",
			Help: "Total poison batches recorded and skipped by handler.",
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

func (p *PrometheusObserver) OnHandlerDegraded(_ context.Context, stats consumer.DegradedStats) {
	p.degradedTotal.WithLabelValues(stats.HandlerName).Inc()
}

func (p *PrometheusObserver) OnPoisonBatchSkipped(_ context.Context, stats consumer.PoisonBatchStats) {
	p.poisonSkipped.WithLabelValues(stats.HandlerName).Inc()
}
```

## Dispatcher strategy

The dispatcher detects when new events are committed so handler loops wake up immediately without waiting for their idle polling interval.

### Poll dispatcher

`consumer.DispatcherStrategyPoll` is the default. It periodically inspects the committed head cursor (`store.HeadReader.GetHead`) and wakes active handler loops whenever the cursor advances.

This is recommended for:
- standard deployments and microservices
- deployments running behind connection poolers like PgBouncer in transaction pooling mode
- setups requiring minimal connection footprint without dedicated session listeners

### Notify dispatcher

`consumer.DispatcherStrategyNotify` pairs PostgreSQL `LISTEN`/`NOTIFY` with background reconciliation polling. Appends emitting `NOTIFY` wake up the dispatcher with sub-millisecond latency.

```go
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

:::caution
The notify listener connection must hold a dedicated, long-lived PostgreSQL session. If using PgBouncer in transaction pooling mode, route the notification connection string to a direct database port or a session-pooled port.
:::

## Leader election strategies

When running multiple consumer daemon processes, a leader coordinates handler assignment and rebalancing:

### Advisory lock strategy (Default)

`consumer.LeaderStrategyAdvisory` coordinates leadership using PostgreSQL session-level advisory locks (`pg_try_advisory_lock`).

- **Pros**: Zero write overhead for leadership maintenance; lock releases immediately when a process disconnects.
- **Cons**: Requires a dedicated session connection; incompatible with transaction-pooled connection proxies.

### Lease-based strategy (PgBouncer-safe)

`consumer.LeaderStrategyLease` maintains leadership via the `consumer_leader_leases` table using short-lived transactions. The leader regularly renews its lease record during heartbeat cycles.

- **Pros**: Fully compatible with PgBouncer in transaction pooling mode and standard serverless or containerized connection pools.
- **Cons**: Periodic lightweight write transactions for lease renewal.

```go
daemon, err := consumer.New(
	db,
	eventStore,
	registry,
	consumer.WithLeaderStrategy(consumer.LeaderStrategyLease),
)
if err != nil {
	log.Fatal(err)
}
```

## PgBouncer and Transaction Pooling

Deploying consumer daemon processes behind connection proxies requires choosing the right strategies. Note that **both** lease-based leader election (`consumer.LeaderStrategyLease`) and the poll dispatcher (`consumer.DispatcherStrategyPoll`) are required for full PgBouncer transaction-pooling compatibility:

| Consumer Feature | Advisory Lock / Session-based | Lease-based / Polling | PgBouncer Transaction Pooling Compatibility |
| --- | --- | --- | --- |
| **Leader Election** | `consumer.LeaderStrategyAdvisory` | `consumer.LeaderStrategyLease` | Compatible only with **Lease-based strategy**. |
| **Wakeup Dispatcher**| `consumer.DispatcherStrategyNotify` | `consumer.DispatcherStrategyPoll` | Compatible only with **Poll strategy** (or if notify connection bypasses transaction pooling). |
| **Handler Processing**| N/A | N/A | Fully compatible. Transactional projections run within standard database transactions, while detached projections and reactors use short probe and checkpoint transactions. |

To run the daemon in a fully PgBouncer transaction-pooling compatible mode:
1. Set the leader strategy to `consumer.LeaderStrategyLease`.
2. Set the dispatcher strategy to `consumer.DispatcherStrategyPoll`.
3. Ensure consumer tables (including `consumer_leader_leases`) are created via migrations.

### Supported Query Execution Modes

PgBouncer in transaction pooling mode does not support named server-side prepared statements because transactions within the same client session are routed across different database backends.

Configure `pgx` with a supported execution mode on `pgxpool.Config.ConnConfig.DefaultQueryExecMode`:

- **Simple Protocol (`pgx.QueryExecModeSimpleProtocol`)**: **Fully Supported**. Queries execute directly without preparation. Parameter conversions handle JSONB correctly.
- **Extended Protocol Exec (`pgx.QueryExecModeExec`)**: **Fully Supported**. Uses extended protocol parameter binding without preparing statements.
- **Describe Exec (`pgx.QueryExecModeDescribeExec`)**: **Fully Supported**.
- **Cache Describe (`pgx.QueryExecModeCacheDescribe`)**: **Fully Supported**. Caches statement descriptions using unnamed prepared statements (`Parse "" ...`), which are transaction-scoped and safe under PgBouncer.
- **Cache Statement (`pgx.QueryExecModeCacheStatement`)**: **Incompatible** with transaction pooling because it uses named prepared statements.

## Scaling across multiple instances

The consumer scaling model is deterministic: each handler is assigned to exactly one live daemon instance at a time.

If you register ten handlers and run a single daemon instance, that instance runs all ten. When a second instance starts and registers itself, the leader computes a balanced distribution (sorting handler names and live instance IDs, then assigning round-robin). Each instance then runs approximately five handlers.

When an instance joins or leaves:

1. The instance registers and begins heartbeating in `consumer_instances`.
2. The leader detects the cluster membership change during its rebalance loop.
3. Updated assignments are written to `consumer_assignments`.
4. Instances stop handler loops they do not own and start newly assigned ones.
5. If the leader fails or stops heartbeating, another instance assumes leadership and resumes coordination.

## Running multiple domain daemons (`errgroup`)

When building modular monoliths or multi-context services, applications often run multiple independent `Daemon` instances within a single OS process (for example, separate domain stores like `ledger.events` and `billing.events`, each with dedicated handlers, checkpoints, and leases).

The `*consumer.Daemon` integrates cleanly with [`golang.org/x/sync/errgroup`](https://pkg.go.dev/golang.org/x/sync/errgroup) workflows:

- **Clean shutdown**: `daemon.Start(ctx)` returns `nil` when `ctx` is canceled (both during steady-state handler loops and during startup registration), preventing intentional cancellations from polluting `errgroup.Wait()`.
- **Fatal failure propagation**: Unrecoverable faults (such as exceeding `WithMaxConsecutiveFailures` under `FailurePolicyFailFast`) return non-nil errors, immediately triggering `errgroup` context cancellation across sibling daemons.
- **Graceful batch draining**: When `ctx` is canceled, in-flight batches are granted up to `WithShutdownTimeout(d)` (default `5s`) to finish processing and commit before forced cancellation.
- **Startup readiness barrier (`WaitReady`)**: After calling `go daemon.Start(ctx)`, invoke `daemon.WaitReady(readyCtx)` before accepting live writes or opening readiness checks so `consumer_instances`, initial `WithStartFromHead()` checkpoints, handler registrations, and background loops are guaranteed to exist. If startup fails or exits early due to pre-ready cancellation/`Stop()`, `WaitReady` returns that error (or `consumer.ErrStoppedBeforeReady`).
- **State and health inspection**: `daemon.IsRunning()` and `daemon.IsLeader()` allow HTTP readiness, liveness, and status probes (`/healthz`, `/readyz`) to query daemon health directly without executing out-of-band database queries.

### Example: Multi-Daemon worker process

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

	// 1. Initialize domain daemons with lease-based leader election.
	// FromHandlers accepts any of the six consumer handler shapes.
	ledgerDaemon, err := consumer.New(
		db,
		ledgerStore,
		consumer.FromHandlers(ledgerHandlers...),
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

	billingDaemon, err := consumer.New(
		db,
		billingStore,
		consumer.FromHandlers(billingHandlers...),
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

	// Optional: await initialization (including WithStartFromHead checkpoints) before starting producers.
	// for _, d := range daemons {
	// 	if err := d.WaitReady(gCtx); err != nil {
	// 		log.Fatalf("consumer worker failed startup readiness: %v", err)
	// 	}
	// }

	if err := g.Wait(); err != nil {
		log.Fatalf("consumer worker exited with fatal error: %v", err)
	}
}
```

### Operational considerations for multi-daemon processes

1. **Connection Pool Sizing**: `consumer` has no handler-concurrency cap option. Each assigned handler runs in its own goroutine, so up to all assigned handlers in a daemon can execute batches concurrently. Ensure your shared `*pgxpool.Pool` has sufficient connections for all concurrent daemons:
   `PoolSize_min >= NumDaemons * (1 + H_assigned) + Headroom`
   where `H_assigned` is the maximum number of handlers assigned concurrently to a single daemon. Detached handlers (`DetachedProjection`, `DetachedBatchProjection`, and `Reactor`) do not hold a pooled database connection while executing `Handle` or `React`. They acquire connections briefly during their MVCC probe and checkpoint transactions (plus any downstream transaction a reactor opens itself). Transactional projections hold one connection for the duration of each batch transaction, and `consumer.LeaderStrategyAdvisory` pins one additional connection per daemon.
2. **Advisory Lock Namespacing & Lease Tables**: When `consumer.LeaderStrategyAdvisory` runs with schema-qualified or custom consumer tables (e.g. `ledger.consumer_*` and `billing.consumer_*`), each daemon automatically derives a deterministic FNV-1a advisory lock key from its table namespace (preserving `postgres.LeaderLockKey` only for default unqualified/`public` tables). Use `consumer.WithLeaderLockKey(key)` to override the lock key explicitly, or use `consumer.LeaderStrategyLease` with domain-specific lease tables when running behind PgBouncer in transaction pooling mode.
3. **Distinct NOTIFY Channels**: When using `consumer.DispatcherStrategyNotify`, assign each domain daemon a unique channel via `consumer.WithNotifyChannel("domain_events")` to prevent wakeup crosstalk between different domain event streams.
4. **One Registry per Set of Consumer Tables**: Do not share the same consumer metadata tables (`consumer_instances`, `consumer_assignments`, `consumer_leader_leases`, `consumer_checkpoints`) between two daemons with different handler registries. Leader election and handler assignment assume every instance participating in a table namespace registers the same set of handlers; mismatches cause assignment conflicts and missed handlers. Run one daemon per registry, or isolate each daemon with its own schema or table names.

## MVCC visibility horizon and composite cursors

<div class="diagram-light">

![MVCC visibility horizon filtering committed events by transaction_id and global_position](../../../../assets/diagrams/store-mvcc-horizon.jpg)

</div>

<div class="diagram-dark">

![MVCC visibility horizon filtering committed events by transaction_id and global_position](../../../../assets/diagrams/store-mvcc-horizon-dark.jpg)

</div>

In PostgreSQL, sequence values assigned to `global_position` guarantee uniqueness, but **not** transaction commit order. A transaction appending at position `100` can commit before a concurrent transaction appending at position `99`, and rolled-back transactions or savepoints leave permanent holes in the sequence.

If a consumer tailed only by `global_position`, it could permanently miss position `99` or stall waiting on a rolled-back sequence number.

`eventsalsa.dev/consumer` eliminates sequence-order ambiguity completely by relying on PostgreSQL's MVCC snapshot horizon via `store.EventReader` and `store.HeadReader`:

1. Every persisted event carries both PostgreSQL's transaction identifier (`transaction_id xid8`) and sequence number (`global_position`).
2. `ReadEvents` and `GetHead` filter strictly with `transaction_id < pg_snapshot_xmin(pg_current_snapshot())`, ordered ascending by `(transaction_id, global_position)`.
3. Because `pg_snapshot_xmin` stays below any uncommitted transaction holding an XID, committed higher-XID writes wait automatically while older concurrent transactions are in flight. They advance immediately as soon as those older transactions commit or roll back.
4. Checkpoints persist the composite cursor `(last_transaction_id, last_position)` monotonically in `consumer_checkpoints`. This delivers out-of-order commits in exact commit-visibility order without missing lower positions or stalling on aborted writes.

## Operational best practices

- **Stable Handler Names**: `Name()` is the handler's identity for checkpoints and distributed assignments. Keep handler names stable across releases.
- **Choose the Right Consumer Shape**: Use `TxProjection` or `TxBatchProjection` for SQL read models in the same PostgreSQL database so mutations and checkpoints commit atomically; use `DetachedBatchProjection` or `DetachedProjection` for external read models so network I/O never holds PostgreSQL connections or locks; use `Reactor` for side effects or command dispatch needing partial-batch prefix progress and single-event failure isolation; use `TxReactor` for fast local SQL/outbox reactive writes that must commit atomically with the checkpoint under whole-batch rollback.
- **Choose the Right Start Position by Handler Role**: Read-model projections default to `WithStartFromBeginning()` `(0, 0)`, whereas `Reactor`s and `TxReactor`s default to `WithStartFromHead()`. See [Initial start positions (`WithStartFrom*`)](#initial-start-positions-withstartfrom) for replay overrides and `WaitReady`.
- **Keep Write Transactions Short**: `pg_snapshot_xmin(pg_current_snapshot())` reflects the lowest active XID in the database cluster. Avoid holding open or `idle in transaction` write sessions with assigned XIDs so visibility horizon progression is never pinned. Configure `idle_in_transaction_session_timeout` in PostgreSQL.
- **Monitor Consumer Lag and Degradation**: Use the `Observer` interface (`OnBatchProcessed`, `OnHandlerDegraded`, `OnPoisonBatchSkipped`) with Prometheus or structured logs to monitor `Lag`, `Duration`, `IsReactor`, and retry loops.
- **Visualize Multi-Context Flows in Tests**: Wrap handlers with [`eventsalsa.dev/choreo`](../choreo/) (`trace.WrapTxProjection`, `trace.WrapReactor`) inside integration suites to inspect async chains and verify PR choreography diffs without adding production dependencies.

## Runnable examples

Overview and test instructions are in [`consumer/examples/README.md`](https://github.com/eventsalsa/eventsalsa/blob/main/consumer/examples/README.md):

- [`consumer/examples/basic`](https://github.com/eventsalsa/eventsalsa/tree/main/consumer/examples/basic) — `TxProjection` and `TxBatchProjection`, `Daemon.WaitReady`, `WithStartFromBeginning`, `OnStreamTypes`, and `OnEventTypes`.
- [`consumer/examples/reactors`](https://github.com/eventsalsa/eventsalsa/tree/main/consumer/examples/reactors) — `DetachedProjection` (`WithPartialBatchCommit`), `DetachedBatchProjection`, `Reactor` (`WithStartFromHead`, `failure.Retryable`, `failure.Permanent`, `WithMaxRetries`, `WithPoisonHandler`), and `TxReactor`.
- [`consumer/examples/telemetry`](https://github.com/eventsalsa/eventsalsa/tree/main/consumer/examples/telemetry) — `Observer`, `MultiObserver`, `NoopObserver`, `slog` bridging, `Detached`, and `IsReactor` telemetry fields.
- [`consumer/examples/multidaemon`](https://github.com/eventsalsa/eventsalsa/tree/main/consumer/examples/multidaemon) — schema-qualified multi-daemon isolation under `errgroup`, `LeaderStrategyLease`, `DispatcherStrategyNotify`, and `OnEventTypes`.
