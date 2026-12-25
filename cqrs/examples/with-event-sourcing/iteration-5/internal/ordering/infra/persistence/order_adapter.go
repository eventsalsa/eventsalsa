package persistence

import (
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/snapshot"
	"eventsalsa.dev/store"
)

const (
	defaultSnapshotInterval = 3
	defaultSchemaVersion    = 1
)

// NewOrderAdapter builds the narrow-transaction snapshotted Order persistence adapter.
func NewOrderAdapter(
	db postgres.TxBeginner,
	eventStore store.EventStore,
	snapStore snapshot.Store,
	inlineProjections ...postgres.Projection,
) (persistence.Adapter[domain.Order, any], error) {
	codec, err := postgres.NewEventMapCodec(MarshalEvent, FromESEventAs[any])
	if err != nil {
		return persistence.Adapter[domain.Order, any]{}, err
	}
	policy, err := snapshot.EveryNEvents(defaultSnapshotInterval)
	if err != nil {
		return persistence.Adapter[domain.Order, any]{}, err
	}
	gzipTransformer, err := snapshot.Gzip()
	if err != nil {
		return persistence.Adapter[domain.Order, any]{}, err
	}

	return postgres.NewSnapshotAdapter(postgres.SnapshotAdapterConfig[domain.Order, any]{
		Decider: persistence.Decider[domain.Order, any]{
			Initial: domain.InitialOrder,
			Evolve:  domain.EvolveOrder,
		},
		EventRepository: postgres.EventRepositoryConfig[any]{
			DB:          db,
			EventStore:  eventStore,
			StreamType:  StreamType,
			Codec:       codec,
			Projections: inlineProjections,
		},
		Snapshot: postgres.SnapshotConfig[domain.Order]{
			Store:         snapStore,
			Codec:         snapshot.JSON[domain.Order](),
			SchemaVersion: defaultSchemaVersion,
			Policy:        policy,
			Version:       func(o domain.Order) int64 { return o.Version },
			Transformers:  []snapshot.PayloadTransformer{gzipTransformer},
		},
	})
}
