package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

// IntegrationEventEncoder maps an internal domain event into its serialized public Protobuf contract.
type IntegrationEventEncoder func(
	orderID string,
	ev any,
) (eventType string, payload []byte, publish bool, err error)

// NewOrderAdapter builds a persistence.Adapter that saves folded Order state and dual-appends
// both internal domain events and ACL-encoded public integration events atomically into store.
func NewOrderAdapter(
	store *OrderStore,
	decider cqrspersistence.Decider[domain.Order, any],
	encodeIntegration IntegrationEventEncoder,
) (cqrspersistence.Adapter[domain.Order, any], error) {
	if store == nil {
		return cqrspersistence.Adapter[domain.Order, any]{}, cqrspersistence.ErrNilRepository
	}
	if decider.Initial == nil {
		return cqrspersistence.Adapter[domain.Order, any]{}, cqrspersistence.ErrNilInitial
	}
	if decider.Evolve == nil {
		return cqrspersistence.Adapter[domain.Order, any]{}, cqrspersistence.ErrNilEvolve
	}
	if encodeIntegration == nil {
		return cqrspersistence.Adapter[domain.Order, any]{}, errors.New("persistence: integration encoder cannot be nil")
	}

	return cqrspersistence.NewAdapter(
		func(ctx context.Context, id string, decide func(domain.Order) ([]any, error)) error {
			state, version, err := store.Load(ctx, id)
			if errors.Is(err, cqrspersistence.ErrNotFound) {
				state = decider.Initial(id)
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
			for i := range emitted {
				nextState = decider.Evolve(nextState, emitted[i])
			}

			records, err := buildDualOutboxRecords(ctx, id, emitted, encodeIntegration)
			if err != nil {
				return err
			}
			return store.SaveWithOutbox(ctx, id, version, nextState, records)
		},
	), nil
}

func buildDualOutboxRecords(
	ctx context.Context,
	orderID string,
	emitted []any,
	encodeIntegration IntegrationEventEncoder,
) ([]messaging.OutboxRecord, error) {
	records := make([]messaging.OutboxRecord, 0, len(emitted)*2)
	for i := range emitted {
		ev := emitted[i]

		domainRaw, err := json.Marshal(ev)
		if err != nil {
			return nil, fmt.Errorf("marshal domain event %T: %w", ev, err)
		}
		records = append(records, messaging.NewOutboxRecord(
			ctx,
			messaging.TopicOrderingDomainEvents,
			domainEventName(ev),
			orderID,
			domainRaw,
		))

		eventType, integrationRaw, publish, err := encodeIntegration(orderID, ev)
		if err != nil {
			return nil, err
		}
		if publish {
			records = append(records, messaging.NewOutboxRecord(
				ctx,
				messaging.TopicOrderingEvents,
				eventType,
				orderID,
				integrationRaw,
			))
		}
	}
	return records, nil
}

func domainEventName(ev any) string {
	t := reflect.TypeOf(ev)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || strings.TrimSpace(t.Name()) == "" {
		return "unknown"
	}
	return t.Name()
}
