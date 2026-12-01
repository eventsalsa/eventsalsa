package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"uuid"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

// OutboxTopics names the internal in-BC topic and outbound inter-BC integration topic written
// into the transactional outbox on every non-empty command decision.
type OutboxTopics struct {
	DomainEvents      string
	IntegrationEvents string
}

// IntegrationMapper translates one internal domain event into its public integration Protobuf contract.
type IntegrationMapper func(orderID string, ev any) (eventName string, msg proto.Message, err error)

// NewOutboxOrderAdapter builds a persistence.Adapter that saves folded Order state AND atomically
// appends both the internal domain event and Outbound-ACL integration Protobuf into MemoryDB outbox.
func NewOutboxOrderAdapter(
	db *MemoryDB,
	decider cqrspersistence.Decider[domain.Order, any],
	topics OutboxTopics,
	mapIntegration IntegrationMapper,
) (cqrspersistence.Adapter[domain.Order, any], error) {
	if db == nil {
		return cqrspersistence.Adapter[domain.Order, any]{}, cqrspersistence.ErrNilRepository
	}
	if decider.Initial == nil {
		return cqrspersistence.Adapter[domain.Order, any]{}, cqrspersistence.ErrNilInitial
	}
	if decider.Evolve == nil {
		return cqrspersistence.Adapter[domain.Order, any]{}, cqrspersistence.ErrNilEvolve
	}
	if strings.TrimSpace(topics.DomainEvents) == "" || strings.TrimSpace(topics.IntegrationEvents) == "" {
		return cqrspersistence.Adapter[domain.Order, any]{}, errors.New("persistence: outbox topics must not be blank")
	}
	if mapIntegration == nil {
		return cqrspersistence.Adapter[domain.Order, any]{}, errors.New("persistence: integration mapper cannot be nil")
	}

	return cqrspersistence.NewAdapter(
		func(ctx context.Context, id string, decide func(domain.Order) ([]any, error)) error {
			state, version, err := db.Load(ctx, id)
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

			records, err := buildOutboxRecords(ctx, id, emitted, topics, mapIntegration)
			if err != nil {
				return err
			}
			return db.SaveWithOutbox(ctx, id, version, nextState, records)
		},
	), nil
}

func buildOutboxRecords(
	ctx context.Context,
	orderID string,
	emitted []any,
	topics OutboxTopics,
	mapIntegration IntegrationMapper,
) ([]OutboxRecord, error) {
	obs, _ := cqrs.ObservabilityFromContext(ctx)
	causationID := obs.CommandID
	if causationID == "" {
		causationID = obs.CausationID
	}

	records := make([]OutboxRecord, 0, len(emitted)*2)
	for i := range emitted {
		ev := emitted[i]
		domainPayload, err := json.Marshal(ev)
		if err != nil {
			return nil, fmt.Errorf("marshal domain event %T: %w", ev, err)
		}

		// 1. Append the original internal domain event for asynchronous in-BC reactions.
		domainEventName := reflect.TypeOf(ev).Name()
		records = append(records, OutboxRecord{
			ID:          uuid.New().String(),
			Topic:       topics.DomainEvents,
			EventName:   domainEventName,
			OrderID:     orderID,
			TraceID:     obs.TraceID,
			CausationID: causationID,
			Payload:     domainPayload,
		})

		// 2. Append the Outbound-ACL integration Protobuf event for external bounded contexts.
		intName, intProto, err := mapIntegration(orderID, ev)
		if err != nil {
			return nil, err
		}
		intPayload, err := proto.Marshal(intProto)
		if err != nil {
			return nil, fmt.Errorf("marshal integration event %s: %w", intName, err)
		}
		records = append(records, OutboxRecord{
			ID:          uuid.New().String(),
			Topic:       topics.IntegrationEvents,
			EventName:   intName,
			OrderID:     orderID,
			TraceID:     obs.TraceID,
			CausationID: causationID,
			Payload:     intPayload,
		})
	}
	return records, nil
}
