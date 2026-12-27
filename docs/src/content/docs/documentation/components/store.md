---
title: Store
description: Append, read, and project events with eventsalsa.dev/store.
---

`eventsalsa.dev/store` is the append-only event store in the eventsalsa bundle. It is intentionally small: it gives you immutable event persistence, optimistic concurrency, stream reads, global log reads, and a PostgreSQL implementation that works inside your own transaction (`pgx.Tx`).

That shape matters. The store does not try to own your domain model, your application services, or your transaction boundaries. It gives you a reliable event log and the primitives around it, then gets out of the way.

At a practical level, the component covers:

- appending one or more events for a single stream instance
- optimistic concurrency through expected versions and stream heads
- reading a stream back in version order
- reading the global log for projections and subscribers
- migration generation for standard and partitioned PostgreSQL schemas
- event mapping code generation through `eventmap-gen`

## Installation

Add `eventsalsa.dev/store` and `pgx/v5` (Go 1.27.4+):

```bash
go get eventsalsa.dev/store
go get github.com/jackc/pgx/v5
```

## Appending events

Appending is the write operation at the heart of the store. You construct one or more `store.Event` values, open a SQL transaction, and call `Append`.

Every append is scoped to one stream instance: the events in a single append call must all share the same `StreamType` and `StreamID`. That matches the shape of a command in a typical event-sourced system: one command loads one aggregate, makes a decision, emits one or more events, and commits them atomically to the stream.

In a healthy codebase, this usually lives in a repository adapter or persistence adapter rather than directly in an HTTP handler or service layer.

### What is in a store event?

Before persistence, you work with `store.Event`. After persistence, the store returns `store.PersistedEvent`, which adds the values assigned by the database during append.

| Field | Meaning |
| --- | --- |
| `StreamType` | The logical type of the stream, for example `Order`. Keep it stable. |
| `StreamID` | The identifier of one stream instance, for example an order ID. |
| `StreamVersion` | The event's position inside that stream. The store assigns it during append. |
| `GlobalPosition` | The event's position in the global log. The store assigns it during append. Useful for projections and global log readers. |
| `TransactionID` | The PostgreSQL transaction identifier (`xid8` scanned as `uint64`) that persisted the event, useful for snapshot-aware / transaction-ordered global reads. |
| `EventType` | The logical event name, for example `OrderPlaced`. |
| `EventVersion` | The schema version of the payload for that event type. |
| `Payload` | The serialized event body. In the examples below it is JSON, but the field itself is just `[]byte`. |
| `Metadata` | Cross-cutting metadata such as actor, tenant, request information, or audit context. With the default PostgreSQL schema, JSON bytes are the natural fit here. |
| `TraceID` | Optional tracing identifier grouping all hops of an end-to-end execution flow (partially indexed via `idx_events_trace`). Leave `store.NullString` invalid when absent; `Valid: true` with an empty or whitespace-only value is rejected with `store.ErrEmptyTraceID`. |
| `CausationID` | Optional identifier for the direct cause of this event, often a command ID or upstream event ID. Leave `store.NullString` invalid when absent; `Valid: true` with an empty or whitespace-only value is rejected with `store.ErrEmptyCausationID`. |
| `EventID` | A unique identifier for the event itself, typed as Go 1.27 stdlib `uuid.UUID`. |
| `CreatedAt` | The timestamp carried with the event. |

Two values deserve special attention because they are easy to conflate:

- **`StreamVersion`** is local to one stream. It starts at `1` for the first event of a given stream and then increases by one for each subsequent event in that stream.
- **`GlobalPosition`** is global to the store. It is assigned from the event log sequence and is useful for reading the whole log in order.

If an order stream is currently at stream version `7` and a command appends two new events, those events will be stored at stream versions `8` and `9`. At the same time, they also get global positions in the shared event log.

:::caution
Direct SQL consumers and custom readers must **not** tail or checkpoint `events` by raw `global_position` alone. PostgreSQL sequences guarantee uniqueness, not transaction commit order: a concurrent writer holding a lower `global_position` can commit after a higher `global_position` is already visible, and rolled-back transactions leave permanent sequence holes.

Instead, consume the global log using the composite **`(transaction_id, global_position)`** cursor (`store.Cursor`) bounded by PostgreSQL's MVCC visibility horizon (`transaction_id < pg_snapshot_xmin(pg_current_snapshot())`). This is available directly through `EventReader.ReadEvents`, `HeadReader.GetHead`, and [`eventsalsa.dev/consumer`](../consumer/).
:::

### Optimistic concurrency

The store uses expected versions for optimistic concurrency. When you append, you tell the store what version you believe the stream is currently at. If reality does not match that expectation, the append fails with `store.ErrOptimisticConcurrency`.

That is the normal safety mechanism for command handling in event sourcing. You load the aggregate, make a decision based on its current state, and append only if nobody else has changed that stream in the meantime.

`eventsalsa.dev/store` gives you three expected-version modes:

| Call | Meaning | Typical use |
| --- | --- | --- |
| `store.NoStream()` | The stream must not exist yet. | Creating a new stream (e.g., initial aggregate creation). |
| `store.Exact(n)` | The stream must currently be at version `n`. | Normal updates to an existing stream. |
| `store.Any()` | Skip version validation entirely. | Specialized cases such as imports or internal tooling. |

`NoStream()` is the clearest way to express stream creation, and `Exact(0)` is equivalent.

In practice, optimistic concurrency looks like this:

```go
expected := store.NoStream()
if order.Version > 0 {
	expected = store.Exact(order.Version)
}

result, err := eventStore.Append(ctx, tx, expected, events)
if err != nil {
	return err
}

newVersion := result.ToVersion()
```

If two requests both load an order at version `7`, one of them can win and append version `8`. The other still tries `store.Exact(7)`, sees that the stream has moved on, and gets `store.ErrOptimisticConcurrency` instead of silently writing over someone else's decision.

#### Authoritative `stream_heads` reservation

`eventsalsa.dev/store` enforces optimistic concurrency by atomically checking and reserving the version range on the `stream_heads` table inside the caller's transaction before inserting any events:

1. **`NoStream()` / `Exact(0)`**: Executes an `INSERT INTO stream_heads (stream_type, stream_id, stream_version, updated_at) VALUES ($1, $2, $numEvents, NOW()) ON CONFLICT (stream_type, stream_id) DO NOTHING`. If the stream head row already exists, zero rows are affected and the store returns `store.ErrOptimisticConcurrency` without aborting the caller's transaction.
2. **`Exact(n)`**: Executes an `UPDATE stream_heads SET stream_version = stream_version + $numEvents, updated_at = NOW() WHERE stream_type = $1 AND stream_id = $2 AND stream_version = $n`. If the stream does not exist or its current version does not match `n`, zero rows are updated and the store returns `store.ErrOptimisticConcurrency`.
3. **`Any()`**: Executes an atomic UPSERT (`INSERT INTO stream_heads ... ON CONFLICT (stream_type, stream_id) DO UPDATE SET stream_version = stream_heads.stream_version + EXCLUDED.stream_version RETURNING stream_version`), allocating consecutive version numbers even under concurrent writes.

Because version validation executes against `stream_heads` within the caller's transaction, a row-level lock on `(stream_type, stream_id)` is held until commit or rollback. This ensures strict serializability per stream and prevents race conditions between validation and insertion.

On standard unpartitioned tables, the database-level `UNIQUE (stream_type, stream_id, stream_version)` constraint on `events` serves as a secondary safety net. On partitioned tables where cross-partition unique constraints cannot span the entire table, `stream_heads` provides 100% authoritative concurrency control.

### A repository adapter example

This is the kind of code you would typically keep in an infrastructure adapter for an `Order` aggregate:

```go
package persistence

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"
	"eventsalsa.dev/store/postgres"
	orderes "github.com/acme/shop/internal/infrastructure/order/persistence/generated"
)

type CommandMetadata struct {
	CommandID string
	TraceID   string
}

type OrderRepository struct {
	db         *pgxpool.Pool
	eventStore *postgres.Store
}

func (r *OrderRepository) Save(ctx context.Context, order *Order, meta CommandMetadata) error {
	events, err := orderes.ToESEvents(
		"Order",
		order.ID,
		order.PendingEvents(),
		orderes.WithCausationID(meta.CommandID),
		orderes.WithTraceID(meta.TraceID),
	)
	if err != nil {
		return err
	}

	expected := store.NoStream()
	if order.Version > 0 {
		expected = store.Exact(order.Version)
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	result, err := r.eventStore.Append(ctx, tx, expected, events)
	if err != nil {
		return err
	}

	order.Version = result.ToVersion()

	if err := tx.Commit(ctx); err != nil {
		return err
	}

	order.ClearPendingEvents()
	return nil
}
```

The important part is not the exact repository shape. The important part is the flow:

1. build store events from the aggregate's pending event bag
2. choose the expected version from the aggregate's current version
3. append inside a short transaction
4. clear the pending event bag only after commit succeeds
5. treat `store.ErrOptimisticConcurrency` as a normal business race, not as a mysterious infrastructure problem

## Mapping domain events with `eventmap-gen`

Manually maintaining event type strings, payload marshalling, payload unmarshalling, and version dispatch gets old quickly. It is also easy to make avoidable mistakes. A typo in `"OrderConfirmed"` or a forgotten branch in a string-based switch will usually show up much later than you want.

This is why `eventsalsa.dev/store` ships `eventmap-gen`. It generates the mapping code between your domain event structs and `store.Event` / `store.PersistedEvent`.

That buys you two things at once:

- you keep domain events as plain Go types in the domain layer
- you stop hand-writing repetitive mapping code in the infrastructure layer

It also lets you switch on concrete Go types after decoding, which is usually easier to refactor and harder to get wrong than a large string switch.

### Install it as a Go tool

If you want the generator available to the project, add it as a tool dependency:

```bash
go get -tool eventsalsa.dev/store/cmd/eventmap-gen
```

That gives you a stable project-local way to run it with `go tool eventmap-gen`.

### Drive it through `go generate`

One clean pattern is to keep the code generation directive in the infrastructure package that owns the generated code:

```go
package persistence

//go:generate go tool eventmap-gen -input ../../../domain/order/events -output . -package persistence
```

From there, `go generate ./...` will regenerate the mapping code whenever the event set changes.

:::tip
Keep both the `go:generate` directive and the generated file in the infrastructure layer of your application.

The domain layer should own the event structs themselves, but it should not need to import store-specific code. `eventmap-gen` exists so that infrastructure concerns stay in infrastructure.
:::

### What the generator produces

The generated package includes generic helpers such as:

- `EventTypeOf(...)`
- `MarshalEvent(...)`
- `ToESEvents(...)`
- `FromESEvent(...)`
- `FromESEventAs[T](...)`
- `FromESEvents(...)`

It also emits per-event helpers such as `ToOrderPlacedV1(...)` and `FromOrderPlacedV1(...)`.

That gives you a clean write-side mapping:

```go
events, err := orderes.ToESEvents(
	"Order",
	orderID,
	[]any{
		orderv1.OrderPlaced{CustomerID: "cust_42", Currency: "EUR"},
		orderv1.OrderLineAdded{SKU: "sku-coffee-grinder", Quantity: 1, UnitPriceCents: 12900},
	},
	orderes.WithTraceID(traceID),
	orderes.WithCausationID(commandID),
)
```

`WithTraceID` and `WithCausationID` require non-empty, non-whitespace strings and record `store.ErrEmptyTraceID` or `store.ErrEmptyCausationID` (preserving the first error) for `To<Event>V<N>`, `ToESEvents`, and `(*Codec[D]).Encode` to return; omit those options when the identifier is absent.

And it gives you a type-safe read-side mapping:

```go
domainEvent, err := orderes.FromESEvent(event)
if err != nil {
	return err
}

switch e := domainEvent.(type) {
case orderv1.OrderPlaced:
	// work with the concrete Go type
case orderv1.OrderLineAdded:
	// work with the concrete Go type
default:
	return fmt.Errorf("unexpected order event %T", e)
}
```

### Version detection

`eventmap-gen` also detects event versions from your package layout. If your domain events live under versioned directories such as `v1`, `v2`, and so on, the generator will emit the matching `EventVersion` value automatically.

For example:

```text
internal/domain/order/events/
  v1/
    order_placed.go
    order_line_added.go
    order_confirmed.go
  v2/
    order_placed.go
```

Events in `events/v1/` become `EventVersion: 1`. Events in `events/v2/` become `EventVersion: 2`. If no version directory is present, the default is version `1`.

:::tip
Version events from day one.

Even if your first release only has `v1`, the explicit directory makes the intent obvious and keeps future schema evolution boring instead of dramatic.
:::

### Event upcasting (`-upcast`)

When persisted events evolve across versions (for example `UserRegistered` from `v1` to `v2`), pass a single comma-separated `-upcast` flag listing `Event` (chains consecutive declared versions `v1->v2->...`) or `Event.vM->vN`:

```go
//go:generate go tool eventmap-gen -input ../../../domain/user/events -output . -package persistence -upcast UserRegistered.v1->v2
```

With `-upcast` set, `eventmap-gen` generates:

- `Upcasters` struct with compile-time-typed callbacks (for example `UserRegisteredV1ToV2 func(v1.UserRegistered) (v2.UserRegistered, error)`) and `Validate() error`
- `NewDecoder(upcasters Upcasters) (*Decoder, error)` to validate non-nil callbacks up front
- `(*Decoder).Decode(pe)`, `DecodeWith[T](d, pe)`, and `DecodeEventsWith[T](d, events)` to decode and upcast older rows deterministically

Legacy plain helpers (`FromESEvent`, `FromESEvents`, `FromESEventAs`) fail closed with an error on upcasted older versions so callers cannot accidentally bypass an upcaster.

### Custom field codecs (`-custom`)

When specific event fields need custom wire encoding (such as field-level envelope encryption via [`eventsalsa.dev/encryption`](../encryption/)), pass one comma-separated `-custom` flag listing `Event.Field` (matches every version declaring `Field`) or `Event.vN.Field` (pins a single version):

```go
//go:generate go tool eventmap-gen -input ../../../domain/user/events -output . -package persistence -custom UserRegistered.Email,UserRegistered.v1.Secret
```

Pass all specs in a single comma-separated `-custom` flag because Go's `flag` parser overwrites repeated flags. With `-custom` set, `eventmap-gen` preserves uncustomized fields verbatim on internal wire DTOs, swaps customized fields to `json.RawMessage`, and generates `FieldCodec[D, E, V]`, `CustomCodecs[D]`, `NewCodec[D]`, `(*Codec[D]).Encode`, `(*Codec[D]).Decode`, and `DecodeAs[T, D]`. Plain helpers (`MarshalEvent`, `ToESEvents`, `FromESEvent`, `FromESEvents`, `FromESEventAs`, `To<Event>V<N>`, `From<Event>V<N>`) fail closed on customized events while continuing to work unchanged for uncustomized events. See [`eventsalsa check-events` (`EVENT006`)](../kit/#event-schema-verification-eventsalsa-check-events) for spec parity verification.

### Breaking-change linting (`eventsalsa check-events`)

Once a `v1` or `vN` domain event struct has been committed and mapped with `eventmap-gen`, mutating its JSON wire keys or field types can break replay of persisted historical events. [`eventsalsa check-events`](../kit/#event-schema-verification-eventsalsa-check-events) uses `eventmap-gen`'s exact directory versioning rules (`events/v<N>/*.go` -> `vN`, flat `events/*.go` -> `v1`) to catch breaking changes before they reach production:

```bash
# Block deleted events, removed/renamed JSON keys, incompatible types, or committed vN edits against main
eventsalsa check-events -dir . -against main

# Check .choreo spec parity (EVENT005) without a git baseline
eventsalsa check-events -dir .
```

Instead of editing a committed `v1` struct, add `events/v2/<event>.go` and upgrade `v1 -> v2` in your persistence read path (or snapshot upcaster) so historical rows continue to decode cleanly.

## Configuring the store

The PostgreSQL implementation lives in `eventsalsa.dev/store/postgres`. Most applications can start with `postgres.DefaultStoreConfig()`, but the component also exposes a small set of configuration options when you need to tailor table names, notifications, or logging.

```go
config := postgres.NewStoreConfig(
	postgres.WithEventsTable("events"),
	postgres.WithStreamHeadsTable("stream_heads"),
	postgres.WithNotifyChannel("eventsalsa_events"),
	postgres.WithLogger(ZapLogger{logger: zapLogger}),
)

eventStore := postgres.NewStore(config)
```

Here is what each option controls:

| Option | Meaning | When to change it |
| --- | --- | --- |
| `WithEventsTable(...)` | Sets the event log table name. | Rename when your schema conventions require a different table name. |
| `WithStreamHeadsTable(...)` | Sets the stream heads table name used for O(1) version lookups and atomic optimistic concurrency control. | Rename when your schema conventions require it. |
| `WithNotifyChannel(...)` | Sends a PostgreSQL `NOTIFY` on successful append. | Useful when projections or background dispatchers wake up through `LISTEN/NOTIFY` instead of polling. |
| `WithLogger(...)` | Plugs in store-level logging. | Useful for operational visibility in production and troubleshooting. |

`WithNotifyChannel(...)` is worth calling out. The notification is emitted inside the append transaction, which means listeners only wake up after the transaction commits. That avoids phantom work on rolled-back writes.

:::caution
`WithNotifyChannel(...)` is a good fit when listeners hold real PostgreSQL connections and can safely `LISTEN` on the same database.

If your consumer instances connect through PgBouncer in transaction-pooling mode, they should rely on the consumer's polling strategy instead of the notify-based wakeup, or connect the listener connection to a session-pooled port or directly to the database.
:::

## PgBouncer and Transaction Pooling

`eventsalsa.dev/store` is fully compatible with connection poolers like PgBouncer.

### Supported Modes

- **Transaction Pooling**: Fully supported for all core store operations (`Append`, `ReadEvents`, `ReadStream`). Since the store relies entirely on standard SQL statements executed within the caller-provided `pgx.Tx` transaction, it does not depend on session-level state.
- **Session Pooling**: Fully supported.

### Supported Query Execution Modes

PgBouncer in transaction pooling mode is incompatible with server-side prepared statements because different transactions within the same client session can be routed to different database connections. 

To support transaction pooling, you must configure `pgx` to use a query execution mode that does not rely on named server-side prepared statements. `eventsalsa` supports the following execution modes configured on your `pgxpool.Config` (via `ConnConfig.DefaultQueryExecMode`):

- **Simple Protocol Mode (`pgx.QueryExecModeSimpleProtocol`)**: **Fully Supported**. This mode executes queries without preparing them first. `eventsalsa.dev/store` is designed to be fully compatible with this mode; for instance, it automatically converts metadata byte parameters (`[]byte`) to standard string representations to ensure JSONB values bind correctly without binary description round-trips.
- **Extended Protocol Exec Mode (`pgx.QueryExecModeExec`)**: **Fully Supported**. This mode uses the extended protocol to bind parameters but skips preparing the statement on the server.
- **Describe Exec Mode (`pgx.QueryExecModeDescribeExec`)**: **Fully Supported**.
- **Cache Describe Mode (`pgx.QueryExecModeCacheDescribe`)**: **Fully Supported**. Caches statement result descriptions using unnamed prepared statements (`Parse "" ...`), which are transaction-scoped and safe under PgBouncer transaction pooling.
- **Cache Statement Mode (`pgx.QueryExecModeCacheStatement`)**: **Incompatible** with PgBouncer transaction pooling because it uses named prepared statements. Do not use this mode if routing through a transaction-pooled proxy.

### LISTEN/NOTIFY and PgBouncer

If you enable transaction-level notifications using `WithNotifyChannel(...)`, the `NOTIFY` is emitted using `pg_notify(...)` within the transaction. This is transaction-safe and works under PgBouncer transaction pooling.

However, receiving notifications (`LISTEN`) is a session-level operation. Any process listening for wakeups (such as the notify-based consumer dispatcher) must bypass transaction pooling, either by using PgBouncer in session pooling mode or by connecting directly to the database.

## Reading streams

Reading a stream is what you do when you want the most accurate view of one aggregate's state. That is the normal path for command handling: load the stream, replay it into an entity, make a decision, and then append new events with an expected version derived from that entity.

It is a good fit for:

- command handling
- invariants that need the aggregate's exact current state
- rebuilding one aggregate for debugging or audit purposes
- partial replays over a known version range

It is **not** a good fit for:

- list pages
- search screens
- dashboards
- reports that need to scan many aggregates at once

Those cases are where read models and projections come in.

### Load one stream

`ReadStream` returns the events for one stream instance ordered by `stream_version`:

```go
tx, err := db.Begin(ctx)
if err != nil {
	return err
}
defer tx.Rollback(ctx) //nolint:errcheck

stream, err := eventStore.ReadStream(ctx, tx, "Order", orderID, nil, nil)
if err != nil {
	return err
}

if err := tx.Commit(ctx); err != nil {
	return err
}
```

The version bounds are optional and inclusive. That is useful when you want to replay a slice of history instead of the whole stream:

```go
fromVersion := int64(5)
toVersion := int64(9)

stream, err := eventStore.ReadStream(ctx, tx, "Order", orderID, &fromVersion, &toVersion)
```

### Load and replay with generated helpers

Two layers are involved here, and keeping them separate simplifies testing:

The repository adapter is responsible for reading the stream and translating persisted events into domain events. The aggregate is responsible for applying already-decoded domain events.

In the infrastructure layer, a `Load` function can do the stream read and the decoding:

```go
package persistence

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/acme/shop/internal/domain/order"
	orderes "github.com/acme/shop/internal/infrastructure/order/persistence/generated"
)

func (r *OrderRepository) Load(ctx context.Context, orderID string) (*order.Order, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	stream, err := r.eventStore.ReadStream(ctx, tx, "Order", orderID, nil, nil)
	if err != nil {
		return nil, err
	}

	decoded, err := orderes.FromESEvents[any](stream.Events)
	if err != nil {
		return nil, err
	}

	aggregate := &order.Order{}
	for i, event := range decoded {
		if err := aggregate.Apply(event); err != nil {
			return nil, fmt.Errorf("apply order event %d: %w", i, err)
		}
	}

	aggregate.Version = stream.Version()

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return aggregate, nil
}
```

Inside the domain, `Apply` can now stay focused on domain events and nothing else:

```go
package order

import (
	"fmt"

	orderv1 "github.com/acme/shop/internal/domain/order/events/v1"
)

type Order struct {
	ID         string
	CustomerID string
	Currency   string
	Status     string
	LineCount  int
	TotalCents int64
	Version    int64
}

func (o *Order) Apply(event any) error {
	switch e := event.(type) {
	case orderv1.OrderPlaced:
		o.ID = e.OrderID
		o.CustomerID = e.CustomerID
		o.Currency = e.Currency
		o.Status = "pending"

	case orderv1.OrderLineAdded:
		o.LineCount += e.Quantity
		o.TotalCents += int64(e.Quantity) * e.UnitPriceCents

	case orderv1.OrderConfirmed:
		o.Status = "confirmed"

	default:
		return fmt.Errorf("unexpected order event %T", e)
	}

	return nil
}
```

That keeps the boundary clean. The infrastructure layer knows how to read and decode persisted events. The domain layer only knows how to apply business facts.

When business logic needs a precise, authoritative state snapshot, replaying the stream is the safe place to stand. For broad query workloads, however, rebuilding many aggregates on demand is usually the wrong tool.

## Reading the global log for async consumers

For cross-aggregate queries, integrations, and background workers, read committed events sequentially from the global log using `EventReader.ReadEvents` and `HeadReader.GetHead` with a composite `store.Cursor` (`TransactionID`, `GlobalPosition`). See [Understanding event sourcing](../../event-sourcing/understanding-event-sourcing/) for the conceptual model behind streams, read models, and reactions.

PostgreSQL sequences guarantee uniqueness on `global_position`, not commit order: a transaction holding a higher `global_position` can commit before a concurrent transaction holding a lower one, and rolled-back writes leave holes. `ReadEvents` and `GetHead` filter strictly by `transaction_id < pg_snapshot_xmin(pg_current_snapshot())` and order ascending by `(transaction_id, global_position)`:

<div class="diagram-light">

![MVCC visibility horizon filtering committed events by transaction_id and global_position](../../../../assets/diagrams/store-mvcc-horizon.jpg)

</div>

<div class="diagram-dark">

![MVCC visibility horizon filtering committed events by transaction_id and global_position](../../../../assets/diagrams/store-mvcc-horizon-dark.jpg)

</div>

```go
tx, err := db.Begin(ctx)
if err != nil {
	return err
}
defer tx.Rollback(ctx) //nolint:errcheck

head, err := eventStore.GetHead(ctx, tx)
if err != nil {
	return err
}

if cursor.Before(head) {
	batch, err := eventStore.ReadEvents(ctx, tx, cursor, 100)
	if err != nil {
		return err
	}
	for _, ev := range batch {
		// Process ev and advance the checkpoint cursor atomically.
		cursor = store.Cursor{
			TransactionID:  ev.TransactionID,
			GlobalPosition: ev.GlobalPosition,
		}
	}
}

return tx.Commit(ctx)
```

For production read models and workflows, choose the execution model that fits your consistency requirement:

- **Inline projections (same transaction):** Update cheap local PostgreSQL read models atomically with the append via [CQRS and Persistence](../cqrs/persistence/#inline-projections-inside-the-append-transaction).
- **Async projections and reactors (eventual consistency):** Run distributed checkpointing, rebalancing, retry policies, and dead-letter handling out of band with [`eventsalsa.dev/consumer`](../consumer/).

## Error sentinels and strictness

| Sentinel / Check | Behavior |
| --- | --- |
| `store.ErrOptimisticConcurrency` | Returned when `ExpectedVersion` (`NoStream`, `Exact(n)`) fails on `stream_heads` or conflicts on insert. |
| `store.ErrDuplicateEventID` | Returned when reusing an existing `event_id` on an unpartitioned `events` table (`PartitionStrategyNone`). Matched against PostgreSQL SQLSTATE `23505` with the exact `<table_name>_event_id_key` constraint name. Partitioned tables (`RANGE (global_position)`) omit a global `UNIQUE (event_id)` constraint and rely on `stream_heads` plus caller deduplication. |
| `store.ErrNoEvents` | Returned when `Append` receives an empty event slice. |
| `store.ErrUnknownEvent` | Returned by `eventmap-gen` helpers for unknown event types, unknown versions, or nil events. |
| `store.ErrEmptyTraceID` | Returned when `TraceID.Valid` is `true` with an empty or whitespace-only string (including via `WithTraceID`). |
| `store.ErrEmptyCausationID` | Returned when `CausationID.Valid` is `true` with an empty or whitespace-only string (including via `WithCausationID`). |
| `ReadEvents` limit check | Returns an error when `limit <= 0`. |
| `eventmap-gen` module detection | Fails when the input directory cannot be mapped to a `go.mod` path (pass `-module` explicitly) or when imports are ambiguous. |

## Observability

The store keeps observability deliberately simple. It exposes a small logger interface for logging store operations.

### Logging store operations

`eventsalsa.dev/store` accepts a `store.Logger`. If you already standardize on Zap, the adapter can stay small:

```go
type ZapLogger struct {
	logger *zap.Logger
}

func (l ZapLogger) Debug(_ context.Context, msg string, keyvals ...interface{}) {
	l.logger.Debug(msg, zapFields(keyvals)...)
}

func (l ZapLogger) Info(_ context.Context, msg string, keyvals ...interface{}) {
	l.logger.Info(msg, zapFields(keyvals)...)
}

func (l ZapLogger) Error(_ context.Context, msg string, keyvals ...interface{}) {
	l.logger.Error(msg, zapFields(keyvals)...)
}

func zapFields(keyvals []interface{}) []zap.Field {
	fields := make([]zap.Field, 0, len(keyvals)/2)
	for i := 0; i+1 < len(keyvals); i += 2 {
		key, ok := keyvals[i].(string)
		if !ok {
			continue
		}
		fields = append(fields, zap.Any(key, keyvals[i+1]))
	}
	return fields
}
```

That is enough for append, read, and concurrency-conflict logs to show up in the same logging pipeline as the rest of the application. For real-time telemetry, lag tracking, and Prometheus metrics on asynchronous projection pipelines, see the [Observability and telemetry](../consumer/#observability-and-telemetry) section in the Consumer documentation.

## Migration generation

The quickest way to create the store schema is `migrate-gen`:

```bash
go run eventsalsa.dev/store/cmd/migrate-gen -output migrations
```

That command writes a PostgreSQL migration creating the `events` table and the `stream_heads` table. You can also set a stable file name:

```bash
go run eventsalsa.dev/store/cmd/migrate-gen \
  -output migrations \
  -filename 001_event_store.sql
```

If you want to customize table names from the CLI, flags are available:

```bash
go run eventsalsa.dev/store/cmd/migrate-gen \
  -output migrations \
  -events-table events \
  -stream-heads-table stream_heads
```

### Advanced migration generation

The CLI covers standard workflows. For programmatic generation or integration with deployment tooling, use the `migrations` package directly. Call `migrations.SQL(&config)` to render the DDL string in memory (useful for runtime or test schema bootstrapping), or `migrations.GeneratePostgres(&config)` to write a migration file:

```go
config := migrations.DefaultConfig()
config.OutputFolder = "db/migrations"
config.OutputFilename = "001_event_store.sql"
config.EventsTable = "events"
config.StreamHeadsTable = "stream_heads"

ddl, err := migrations.SQL(&config)
if err != nil {
	return err
}
_ = ddl

if err := migrations.GeneratePostgres(&config); err != nil {
	return err
}
```

`migrate-gen` validates partitioning enum flags against the documented values (`none`, `native`, `partman` and `none`, `pg_cron`, `bgw`) and rejects non-positive `-partition-size` and `-initial-partitions` values before creating files. Use `-partman-schema` when `pg_partman` is installed in a schema other than `partman`.

:::caution
If you change the generated table names, change the store configuration too.

`migrations.Config` and `postgres.StoreConfig` need to stay aligned. A migration that creates `event_log` is not useful if the running store is still configured to read and write `events`.
:::

## Declarative Range Partitioning

`eventsalsa.dev/store` supports declarative PostgreSQL range partitioning on the `events` table by `global_position`. This allows event stores scaling to hundreds of millions or billions of events to maintain fast B-tree index scans, optimize autovacuum, and maximize write throughput.

### Why partition on `global_position`?

1. **Append-Only Monotonic Order**: All appends write sequentially into the newest active partition. Older partition indexes become read-only and stay hot in the OS page cache without ongoing index churn.
2. **Sequential Log and Projection Pagination**: Readers scanning `ReadEvents(ctx, tx, afterCursor, limit)` advance monotonically across commits using composite `(transaction_id, global_position)` predicates localized to recent partitions.
3. **Cross-Partition Optimistic Concurrency**: In PostgreSQL, parent tables partitioned by `RANGE (global_position)` cannot enforce cross-partition unique constraints on columns that do not include the partition key (i.e. `UNIQUE (stream_type, stream_id, stream_version)` cannot span partitions). `eventsalsa.dev/store` resolves this by using the unpartitioned `stream_heads` table to atomically reserve version ranges before writing to `events`.

### Native Range Partitioning

Native partitioning creates a sequence and pre-allocates a configured number of partition child tables with zero-padded boundaries.

```bash
go run eventsalsa.dev/store/cmd/migrate-gen \
  -output migrations \
  -partition-strategy native \
  -partition-size 10000000 \
  -initial-partitions 4
```

This generates:
- `events_global_position_seq`
- Parent `events` table with `PARTITION BY RANGE (global_position)`
- Pre-created initial partitions:
  - `events_p0000000001_p0010000000` (values from 1 to 10,000,001)
  - `events_p0010000001_p0020000000` (values from 10,000,001 to 20,000,001)
  - `events_p0020000001_p0030000000` (values from 20,000,001 to 30,000,001)
  - `events_p0030000001_p0040000000` (values from 30,000,001 to 40,000,001)
- `stream_heads` table and parent indexes (automatically applied to all child partitions).

Programmatic configuration with `migrations.Config`:

```go
config := migrations.DefaultConfig()
config.Partitioning.Strategy = migrations.PartitionStrategyNative
config.Partitioning.PartitionSize = 10000000
config.Partitioning.InitialPartitions = 4

if err := migrations.GeneratePostgres(&config); err != nil {
	return err
}
```

### `pg_partman` Dynamic Partitioning

For automated partition creation without manual intervention, `eventsalsa.dev/store` integrates with [`pg_partman`](https://github.com/pgpartman/pg_partman).

#### Option A: Automated Maintenance with `pg_cron`

```bash
go run eventsalsa.dev/store/cmd/migrate-gen \
  -output migrations \
  -partition-strategy partman \
  -partman-maintenance pg_cron \
  -partition-size 10000000 \
  -initial-partitions 4
```

This generates the `pg_partman` schema, registers the table via `partman.create_parent(...)`, and schedules maintenance hourly with `cron.schedule(...)`:

```sql
CREATE EXTENSION IF NOT EXISTS pg_partman WITH SCHEMA partman;
CREATE EXTENSION IF NOT EXISTS pg_cron;

SELECT partman.create_parent(
    p_parent_table => 'public.events',
    p_control => 'global_position',
    p_type => 'native',
    p_interval => '10000000',
    p_premake => 4
);

SELECT cron.schedule('partman-maintenance-events', '0 * * * *', $$CALL partman.run_maintenance_proc()$$);
```

#### Option B: Automated Maintenance with Background Worker (`pg_partman_bgw`)

```bash
go run eventsalsa.dev/store/cmd/migrate-gen \
  -output migrations \
  -partition-strategy partman \
  -partman-maintenance bgw
```

Configure `postgresql.conf` on your PostgreSQL server:
```ini
shared_preload_libraries = 'pg_partman_bgw'
pg_partman_bgw.interval = 3600
pg_partman_bgw.role = 'postgres'
pg_partman_bgw.dbname = 'mydb'
```

#### Option C: External / Manual Maintenance

```bash
go run eventsalsa.dev/store/cmd/migrate-gen \
  -output migrations \
  -partition-strategy partman \
  -partman-maintenance none
```

Run or schedule the procedure periodically from an external job scheduler (such as a Kubernetes CronJob or systemd timer):

```sql
CALL partman.run_maintenance_proc();
```

### DBA Runbook & Operations

#### Monitoring Sequence Growth

When using range partitioning, monitor the global position sequence value:

```sql
SELECT last_value FROM events_global_position_seq;
```

#### Pre-Creating Partitions (Native Mode)

In native mode, ensure new partitions are provisioned before `global_position` reaches the boundary of the highest existing partition:

```sql
-- Example: creating partition for 40,000,001 to 50,000,000
CREATE TABLE IF NOT EXISTS events_p0040000001_p0050000000 PARTITION OF events
    FOR VALUES FROM (40000001) TO (50000001);
```

## Transactional outbox

`eventsalsa` uses the event log and `eventsalsa.dev/consumer` directly rather than shipping a separate transactional outbox module. Depending on your architecture, choose one of these patterns:

- **Without Event Sourcing (state-based CQRS):** When mutating folded state rows without an event store, write aggregate state and outbox messages inside the same PostgreSQL transaction (for example via `watermill-sql/v4` `TxFromPgx` + `forwarder.NewPublisher`), then relay pending outbox rows to Watermill via `forwarder.NewForwarder`. See [`without-event-sourcing/iteration-4`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/without-event-sourcing/iteration-4).
- **With Event Sourcing without `eventsalsa.dev/consumer`:** Your append already runs inside a caller-owned SQL transaction, so you can write outbox rows in that same transaction and publish them with Watermill's forwarder pattern ([Publishing messages in transactions with the Watermill Forwarder](https://watermill.io/advanced/forwarder/)).
- **With Event Sourcing + [`eventsalsa.dev/consumer`](../consumer/):** Avoid a separate outbox table altogether. Use sequential `consumer.Reactor` instances behind PostgreSQL's `pg_snapshot_xmin` horizon as **outbox-free relays** publishing settled events directly onto a shared Watermill `Router` across modules (see [`with-event-sourcing/iteration-5`](https://github.com/eventsalsa/eventsalsa/tree/main/cqrs/examples/with-event-sourcing/iteration-5) and [Outbox-free Watermill relay and partitioned concurrency](../consumer/#outbox-free-watermill-relay-and-partitioned-concurrency)).

## Runnable examples

- [`store/examples/basic`](https://github.com/eventsalsa/eventsalsa/tree/main/store/examples/basic) — `migrations.SQL`, `NewStoreConfig` options, `TraceID`/`CausationID`, `ErrOptimisticConcurrency`, `ErrDuplicateEventID`, bounded `ReadStream`, `GetHead`, and `store.Cursor` pagination.
- [`store/examples/eventmap-codegen`](https://github.com/eventsalsa/eventsalsa/tree/main/store/examples/eventmap-codegen) — `eventmap-gen` with `-upcast UserRegistered.v1->v2` (`Upcasters`, `NewDecoder`, `DecodeWith`, fail-closed legacy decoding) and `-custom UserRegistered.Email` (`FieldCodec`, `NewCodec[D]`, `DecodeAs[T, D]`).
