# Event-Sourced Persistence & Consumer Reference

## `go.mod` Tool Pins & `//go:generate`

```go
// go.mod
tool (
	eventsalsa.dev/store/cmd/eventmap-gen
	eventsalsa.dev/store/cmd/migrate-gen // optional offline manual scaffolding
)
```

```go
// internal/<ctx>/infra/persistence/generate.go
package persistence

// Omit -module so eventmap-gen derives the import path from go.mod.
// Pass one comma-separated -custom flag (and -upcast for evolved versions); repeated flags overwrite earlier values.
//go:generate go tool eventmap-gen -input ../../domain/events -output . -package persistence
```

Invoke `migrate-gen` manually with its module-qualified path (`go tool eventsalsa.dev/store/cmd/migrate-gen` or `go run eventsalsa.dev/store/cmd/migrate-gen@latest`).

## `cqrspostgres` Event Repository & Snapshot Adapter

```go
rawStore := storepostgres.NewStore(storepostgres.NewStoreConfig(
	storepostgres.WithEventsTable("<bc>.events"),
	storepostgres.WithStreamHeadsTable("<bc>.stream_heads"),
))
snapStore, err := snapshotpostgres.NewStore(snapshotpostgres.NewStoreConfig(
	snapshotpostgres.WithSnapshotsTable("<bc>.snapshots"),
))
if err != nil {
	return err
}
// Load snapshot cadence from app config (defaulting to the .choreo `snapshot every N` hint).
everyN, err := snapshot.EveryNEvents(cfg.OrderSnapshotEvery)
if err != nil {
	return err
}
codec, err := cqrspostgres.NewEventMapCodec(MarshalEvent, decodeAndUpcast)
if err != nil {
	return err
}

adapter, err := cqrspostgres.NewSnapshotAdapter(cqrspostgres.SnapshotAdapterConfig[domain.Order, any]{
	Decider: persistence.Decider[domain.Order, any]{
		Initial: domain.InitialOrder,
		Evolve:  domain.EvolveOrder,
	},
	EventRepository: cqrspostgres.EventRepositoryConfig[any]{
		DB:          pool,
		EventStore:  rawStore, // wrap with trace.WrapEventStore only in integration tests
		Codec:       codec,
		StreamType:  "order",
		Projections: []cqrspostgres.Projection{summaryProj},
	},
	Snapshot: cqrspostgres.SnapshotConfig[domain.Order]{
		Store:                  snapStore,
		Codec:                  snapshot.JSON[domain.Order](),
		Policy:                 everyN,
		SchemaVersion:          1,
		BestEffortSnapshotSave: false, // fail loudly and roll back atomically by default
	},
})
```

For a specific lifecycle handler that needs extra SQL inside the write transaction (for example key creation or erasure cleanup), open one explicit transaction instead of wrapping every handler:

```go
err := cqrspostgres.InTx(ctx, pool, func(txCtx context.Context, tx pgx.Tx) error {
	history, ver, loadErr := repo.LoadTx(txCtx, tx, streamID)
	if loadErr != nil {
		return loadErr
	}
	state := fold(decider.Initial(streamID), history)
	emitted, decideErr := decide(state, cmd)
	if decideErr != nil || len(emitted) == 0 {
		return decideErr
	}
	if appendErr := repo.AppendTx(txCtx, tx, streamID, ver, emitted); appendErr != nil {
		return appendErr
	}
	return extraInTxSQL(txCtx, tx)
})
```

## `consumer.Daemon` (Per-BC Tables & PgBouncer-Safe Defaults)

```go
registry := consumer.NewRegistry()
if err := registry.Add(
	relay,
	consumer.OnStreamTypes("order"),
	consumer.OnEventTypes("OrderPlaced", "OrderConfirmed"),
	consumer.WithStartFromHead(), // projections use WithStartFromBeginning()
	consumer.WithMaxRetries(3),
	consumer.WithPoisonHandler(poisonHandler),
); err != nil {
	return err
}

daemon, err := consumer.New(
	pool,
	rawStore, // always pass the raw *storepostgres.Store (never a trace wrapper)
	registry,
	consumer.WithLeaderStrategy(consumer.LeaderStrategyLease),
	consumer.WithDispatcherStrategy(consumer.DispatcherStrategyPoll),
	consumer.WithInstancesTable("<bc>.consumer_instances"),
	consumer.WithAssignmentsTable("<bc>.consumer_assignments"),
	consumer.WithCheckpointsTable("<bc>.consumer_checkpoints"),
	consumer.WithLeaderLeasesTable("<bc>.consumer_leader_leases"),
)
if err != nil {
	return err
}
```

For direct in-process `Reactor` policies, restore event causation via `cqrspostgres.ContextWithEventCausation(ctx, pe)` before dispatching follow-up commands. For `projection` handlers, register with `consumer.WithStartFromBeginning()`. Pair `pgx.QueryExecModeExec` (or `SimpleProtocol`, `DescribeExec`, `CacheDescribe`) with PgBouncer transaction pooling—never `CacheStatement`.
