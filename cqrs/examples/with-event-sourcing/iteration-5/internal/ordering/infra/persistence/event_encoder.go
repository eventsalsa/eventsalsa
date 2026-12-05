package persistence

import (
	"fmt"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
	orderingevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/public/events"
	"eventsalsa.dev/store"
)

// InternalOrderConfirmedTopic carries private OrderConfirmed notifications for Ordering subscribers.
const InternalOrderConfirmedTopic = "ordering.internal.order_confirmed"

// EventEnvelope pairs a target Watermill topic with its encoded message.
type EventEnvelope struct {
	Message *message.Message
	Topic   string
}

// EncodePersistedEvent translates a persisted Ordering store event into zero or more Watermill envelopes.
// Internal-only setup events (OrderCreated, OrderItemAdded) return nil so they never leave the module.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func EncodePersistedEvent(pe store.PersistedEvent) ([]EventEnvelope, error) {
	domainEv, err := FromESEvent(pe)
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
		internalMsg := newEventMessage(pe, pe.Payload)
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
	return []EventEnvelope{{Topic: topic, Message: newEventMessage(pe, raw)}}, nil
}

//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func newEventMessage(pe store.PersistedEvent, payload []byte) *message.Message {
	eventID := pe.EventID.String()
	msg := message.NewMessage(eventID, payload)
	msg.Metadata.Set("event_id", eventID)
	msg.Metadata.Set("aggregate_id", pe.StreamID)
	msg.Metadata.Set("partition_key", pe.StreamID)
	if pe.TraceID.Valid && pe.TraceID.String != "" {
		msg.Metadata.Set("trace_id", pe.TraceID.String)
	}
	if pe.CausationID.Valid && pe.CausationID.String != "" {
		msg.Metadata.Set("causation_id", pe.CausationID.String)
	}
	return msg
}
