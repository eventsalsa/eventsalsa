package persistence

import (
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/store"
)

// NewPaymentAdapter builds the narrow-transaction EventRepository persistence adapter for Payments.
func NewPaymentAdapter(
	db postgres.TxBeginner,
	eventStore store.EventStore,
) (persistence.Adapter[domain.Payment, any], error) {
	codec, err := postgres.NewEventMapCodec(MarshalEvent, FromESEventAs[any])
	if err != nil {
		return persistence.Adapter[domain.Payment, any]{}, err
	}

	repo, err := postgres.NewEventRepository(postgres.EventRepositoryConfig[any]{
		DB:         db,
		EventStore: eventStore,
		StreamType: StreamType,
		Codec:      codec,
	})
	if err != nil {
		return persistence.Adapter[domain.Payment, any]{}, err
	}

	return persistence.FromEventRepository(repo, persistence.Decider[domain.Payment, any]{
		Initial: domain.InitialPayment,
		Evolve:  domain.EvolvePayment,
	}), nil
}
