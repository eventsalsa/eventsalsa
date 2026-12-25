# eventsalsa/cqrs/persistence/postgres

PostgreSQL persistence adapters, explicit transaction scoping, inline projection hooks, batch `DBTX` event codecs, and causal event helpers for `eventsalsa.dev/cqrs/persistence`.

## Explicit Transaction Ownership

`eventsalsa.dev/cqrs/persistence/postgres` never stores `pgx.Tx` in `context.Context`. Database executors (`pgx.Tx`, `DBTX`) are passed explicitly:

1. **Narrow transactions by default (`NewEventRepository` / `NewSnapshotAdapter`):**
   - `Load` runs inside a short `pgx.ReadOnly` transaction (`InReadTx`) that commits and releases the connection **before** the domain `decide` function runs.
   - `Append` runs `EventCodec.Encode` (with `tx` as `DBTX`), `store.EventStore.Append`, and inline projections inside one short read-write `InTx`, relying on optimistic concurrency (`expectedVersion`) + `command.RetryMiddleware`.
2. **Explicit composition (`InTx` / `InReadTx` + `LoadTx` / `AppendTx`, or `SingleTx`):**
   - When combining event reads/appends with custom SQL writes in a single ACID transaction, open `postgres.InTx(ctx, pool, func(txCtx context.Context, tx pgx.Tx) error { ... })` and call `repo.LoadTx(txCtx, tx, id)` / `repo.AppendTx(txCtx, tx, id, expectedVersion, events)`.
   - For snapshotted aggregates requiring a single write transaction across `Load -> Decide -> Append -> Save`, set `SnapshotAdapterConfig.SingleTx: true`.

## Usage

### Narrow Event Sourcing (`eventsalsa/store` + `eventmap-gen`)

```go
es := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
codec, err := postgres.NewEventMapCodec(MarshalEvent, FromESEventAs[any])
if err != nil {
	return err
}

repo, err := postgres.NewEventRepository(postgres.EventRepositoryConfig[any]{
	DB:          pool,
	EventStore:  es,
	StreamType:  "Order",
	Codec:       codec,
	Projections: []postgres.Projection{&OrderOverviewProjection{}},
})
if err != nil {
	return err
}

orders := persistence.FromEventRepository(repo, persistence.Decider[domain.Order, any]{
	Initial: domain.InitialOrder,
	Evolve:  domain.EvolveOrder,
})
placeHandler := persistence.MustNewCommandHandler(
	orders,
	func(cmd domain.PlaceOrder) string { return cmd.OrderID },
	domain.DecidePlaceOrder,
)
```

### Batch `EventCodec` with Explicit `DBTX`

For encrypted or lookup-backed event codecs (`eventmap-gen -custom`), implement `postgres.EventCodec[E]` (or `postgres.FuncEventCodec[E]`) to receive `db postgres.DBTX` across the entire event batch and keep per-call session caches on the stack (`defer sessions.Close()`). `Append` calls `Codec.Encode` inside `InTx` so keystore queries/writes participate atomically on `tx`.

### Explicit Transaction Composition (`InTx` + `LoadTx` / `AppendTx`)

```go
err := postgres.InTx(ctx, pool, func(txCtx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(txCtx, `INSERT INTO audit_log (message) VALUES ($1)`, "order-created"); err != nil {
		return err
	}
	return repo.AppendTx(txCtx, tx, orderID, 0, []any{ev})
})
```

### State-Based Persistence (`StateRepository[S]`) & Queries

Use `InReadTx` inside read handlers / `Load` and `InTx` inside `Save` for explicit SQL transactions:

```go
func (r *OrderRepo) Load(ctx context.Context, id string) (domain.Order, int64, error) {
	var (
		order domain.Order
		ver   int64
	)
	err := postgres.InReadTx(ctx, r.pool, func(ctx context.Context, tx pgx.Tx) error {
		return r.scanOrder(ctx, tx, id, &order, &ver)
	})
	return order, ver, err
}

func (r *OrderRepo) Save(ctx context.Context, id string, expectedVersion int64, order domain.Order) error {
	return postgres.InTx(ctx, r.pool, func(ctx context.Context, tx pgx.Tx) error {
		return r.upsertOrder(ctx, tx, id, expectedVersion, order)
	})
}
```

### Event Causality Bridging

```go
// When reacting to a persisted event from eventsalsa/consumer:
dispatchCtx, err := postgres.ContextWithEventCausation(ctx, persistedEvent)
if err != nil {
	return err
}
```

### Snapshotted Event Sourcing (`eventsalsa/snapshot`)

Pair `eventsalsa.dev/snapshot` (`snapshotpostgres.NewStore(...)`) with `NewSnapshotAdapter` to get a standard `persistence.Adapter[S, E]` usable with `persistence.NewCommandHandler`:

```go
snapStore, err := snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig())
if err != nil {
	return err
}
policy, err := snapshot.EveryNEvents(50)
if err != nil {
	return err
}
orders, err := postgres.NewSnapshotAdapter(postgres.SnapshotAdapterConfig[domain.Order, any]{
	EventRepository: postgres.EventRepositoryConfig[any]{
		DB:          pool,
		EventStore:  es,
		StreamType:  "Order",
		Codec:       codec,
		Projections: []postgres.Projection{&OrderOverviewProjection{}},
	},
	Decider: decider,
	Snapshot: postgres.SnapshotConfig[domain.Order]{
		Store:         snapStore,
		Codec:         snapshot.JSON[domain.Order](),
		SchemaVersion: 1,
		Policy:        policy,
	},
})
```

Snapshot writes fail loudly and roll back the write transaction atomically by default (`BestEffortSnapshotSave: false`). Opt into `BestEffortSnapshotSave: true` (requiring `Logger` or `OnSnapshotSaveError`; otherwise construction returns `ErrBestEffortSnapshotRequiresSink`) to isolate non-fatal codec/transformer errors inside a PostgreSQL savepoint; context, `pgx`/`pgconn`, `*pgconn.PgError`, `*pgconn.ConnectError`, `net.Error`, version-mismatch, and `IsFatalError`-classified errors always propagate.

## Development

```bash
# Format check, vet, lint, unit tests, PostgreSQL integration tests, gosec, and govulncheck
make check
```
