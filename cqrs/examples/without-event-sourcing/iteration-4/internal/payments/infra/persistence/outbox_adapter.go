package persistence

import (
	"context"
	"errors"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

// IntegrationEventEncoder translates Payments domain facts into serialized Protobuf contracts.
type IntegrationEventEncoder func(
	orderID string,
	ev any,
) (eventType string, payload []byte, publish bool, err error)

// NewPaymentAdapter builds a persistence.Adapter committing Payment state and public integration
// events atomically into Payments' outbox log.
func NewPaymentAdapter(
	store *PaymentStore,
	decider cqrspersistence.Decider[domain.Payment, any],
	encodeIntegration IntegrationEventEncoder,
) (cqrspersistence.Adapter[domain.Payment, any], error) {
	if store == nil {
		return cqrspersistence.Adapter[domain.Payment, any]{}, cqrspersistence.ErrNilRepository
	}
	if decider.Initial == nil {
		return cqrspersistence.Adapter[domain.Payment, any]{}, cqrspersistence.ErrNilInitial
	}
	if decider.Evolve == nil {
		return cqrspersistence.Adapter[domain.Payment, any]{}, cqrspersistence.ErrNilEvolve
	}
	if encodeIntegration == nil {
		return cqrspersistence.Adapter[domain.Payment, any]{}, errors.New("persistence: integration encoder cannot be nil")
	}

	return cqrspersistence.NewAdapter(
		func(ctx context.Context, orderID string, decide func(domain.Payment) ([]any, error)) error {
			state, version, err := store.Load(ctx, orderID)
			if errors.Is(err, cqrspersistence.ErrNotFound) {
				state = decider.Initial(orderID)
				version = 0
				err = nil
			}
			if err != nil {
				return err
			}

			emitted, err := decide(state)
			if err != nil {
				return err
			}
			if len(emitted) == 0 {
				return nil
			}

			nextState := state
			records := make([]messaging.OutboxRecord, 0, len(emitted))
			for i := range emitted {
				nextState = decider.Evolve(nextState, emitted[i])
				eventType, raw, publish, encErr := encodeIntegration(orderID, emitted[i])
				if encErr != nil {
					return encErr
				}
				if publish {
					records = append(records, messaging.NewOutboxRecord(
						ctx,
						messaging.TopicPaymentsEvents,
						eventType,
						orderID,
						raw,
					))
				}
			}
			return store.SaveWithOutbox(ctx, orderID, version, nextState, records)
		},
	), nil
}
