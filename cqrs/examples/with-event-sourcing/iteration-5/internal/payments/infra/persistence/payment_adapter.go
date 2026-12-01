package persistence

import (
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/store"
)

// PaymentDecider returns the pure persistence.Decider for Payment streams.
func PaymentDecider() persistence.Decider[domain.Payment, any] {
	return persistence.Decider[domain.Payment, any]{
		Initial: domain.InitialPayment,
		Evolve:  domain.EvolvePayment,
	}
}

// NewPaymentAdapter constructs an event-sourced persistence.Adapter for Payment streams on PostgreSQL.
func NewPaymentAdapter(
	db postgres.TxBeginner,
	eventStore store.EventStore,
	streamType string,
) (persistence.Adapter[domain.Payment, any], error) {
	if streamType == "" {
		streamType = "Payment"
	}
	codec, err := postgres.NewEventMapCodec(MarshalEvent, FromESEventAs[any])
	if err != nil {
		return persistence.Adapter[domain.Payment, any]{}, err
	}
	repo, err := postgres.NewEventRepository(postgres.EventRepositoryConfig[any]{
		DB:         db,
		EventStore: eventStore,
		StreamType: streamType,
		Codec:      codec,
	})
	if err != nil {
		return persistence.Adapter[domain.Payment, any]{}, err
	}
	return persistence.FromEventRepository(repo, PaymentDecider()), nil
}
