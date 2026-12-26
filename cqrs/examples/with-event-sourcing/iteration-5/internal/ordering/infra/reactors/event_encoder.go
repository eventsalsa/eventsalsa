package reactors

import (
	"fmt"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	orderingevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/public/events"
	cqrsmessaging "eventsalsa.dev/cqrs/messaging"
	"eventsalsa.dev/store"
)

const boundedContext = "ordering"

// InternalOrderConfirmedTopic carries private OrderConfirmed notifications for Ordering subscribers.
const InternalOrderConfirmedTopic = "ordering.internal.order_confirmed"

// EventEnvelope pairs a target Watermill topic with its encoded message.
type EventEnvelope struct {
	Message *message.Message
	Topic   string
}

// EncodePersistedEvent translates a persisted Ordering store event into zero or more Watermill envelopes
// stamped with canonical eventsalsa.dev/cqrs/messaging headers.
// Internal-only setup events (OrderCreated, OrderItemAdded) return nil so they never leave the module.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func EncodePersistedEvent(pe store.PersistedEvent) ([]EventEnvelope, error) {
	domainEv, err := persistence.FromESEvent(pe)
	if err != nil {
		return nil, err
	}

	switch d := domainEv.(type) {
	case events.OrderCreated, events.OrderItemAdded:
		return nil, nil
	case events.OrderPlaced:
		return marshalIntegration(pe, orderingevents.OrderPlacedTopic, &orderingevents.OrderPlaced{
			OrderId:    pe.StreamID,
			CustomerId: d.CustomerID,
			TotalCents: d.TotalCents,
		})
	case events.OrderConfirmed:
		integrationEnvs, mErr := marshalIntegration(pe, orderingevents.OrderConfirmedTopic, &orderingevents.OrderConfirmed{
			OrderId:         pe.StreamID,
			PaidAmountCents: d.PaidAmountCents,
		})
		if mErr != nil {
			return nil, mErr
		}
		internalMsg, envErr := newEventMessage(pe, pe.Payload, cqrsmessaging.ScopeInternal, cqrsmessaging.ContentTypeJSON)
		if envErr != nil {
			return nil, envErr
		}
		return append([]EventEnvelope{{Topic: InternalOrderConfirmedTopic, Message: internalMsg}}, integrationEnvs...), nil
	case events.OrderCanceled:
		return marshalIntegration(pe, orderingevents.OrderCanceledTopic, &orderingevents.OrderCanceled{
			OrderId: pe.StreamID,
			Reason:  d.Reason,
		})
	case events.FulfillmentRequested:
		return marshalIntegration(pe, orderingevents.FulfillmentRequestedTopic, &orderingevents.FulfillmentRequested{
			OrderId: pe.StreamID,
			Carrier: d.Carrier,
		})
	default:
		return nil, fmt.Errorf("%w: unsupported domain event %T", store.ErrUnknownEvent, domainEv)
	}
}

//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func marshalIntegration(pe store.PersistedEvent, topic string, pb proto.Message) ([]EventEnvelope, error) {
	raw, err := proto.Marshal(pb)
	if err != nil {
		return nil, fmt.Errorf("marshal integration proto %s: %w", pe.EventType, err)
	}
	msg, envErr := newEventMessage(pe, raw, cqrsmessaging.ScopeContract, cqrsmessaging.ContentTypeProtobuf)
	if envErr != nil {
		return nil, envErr
	}
	return []EventEnvelope{{Topic: topic, Message: msg}}, nil
}

//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func newEventMessage(
	pe store.PersistedEvent,
	payload []byte,
	scope cqrsmessaging.Scope,
	contentType cqrsmessaging.ContentType,
) (*message.Message, error) {
	eventID := pe.EventID.String()
	msg := message.NewMessage(eventID, payload)
	env := cqrsmessaging.Envelope{
		Kind:        cqrsmessaging.KindEvent,
		Scope:       scope,
		Type:        pe.EventType,
		BC:          boundedContext,
		ContentType: contentType,
		EventID:     eventID,
		Encryption:  cqrsmessaging.EncryptionNone,
	}
	if pe.TraceID.Valid && pe.TraceID.String != "" {
		env.TraceID = pe.TraceID.String
	}
	if pe.CausationID.Valid && pe.CausationID.String != "" {
		env.CausationID = pe.CausationID.String
	}
	if err := env.ApplyToMap(msg.Metadata); err != nil {
		return nil, err
	}
	msg.Metadata.Set("aggregate_id", pe.StreamID)
	msg.Metadata.Set("partition_key", pe.StreamID)
	return msg, nil
}
