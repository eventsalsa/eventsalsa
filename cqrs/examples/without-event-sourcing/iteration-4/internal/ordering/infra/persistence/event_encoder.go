package persistence

import (
	"encoding/json"
	"errors"
	"fmt"
	"uuid"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/public/events"
)

// InternalOrderConfirmedTopic carries private OrderConfirmed notifications for Ordering subscribers.
const InternalOrderConfirmedTopic = "ordering.internal.order_confirmed"

// ErrUnsupportedEvent indicates an emitted Order domain event has no registered outbox encoder.
var ErrUnsupportedEvent = errors.New("ordering persistence: unsupported domain event")

// OutboxEnvelope pairs a target broker topic with its ready-to-publish Watermill message.
type OutboxEnvelope struct {
	Message *message.Message
	Topic   string
}

// EncodeEvent serializes ev onto its target internal and/or public integration topics,
// propagating trace and causation metadata.
func EncodeEvent(orderID string, ev any, obs cqrs.Observability) ([]OutboxEnvelope, error) {
	internalTopic, integrationTopic, integrationProto, err := routeEvent(orderID, ev)
	if err != nil {
		return nil, err
	}

	causationID := obs.CommandID
	if causationID == "" {
		causationID = obs.CausationID
	}

	var envelopes []OutboxEnvelope
	if internalTopic != "" {
		raw, mErr := json.Marshal(ev)
		if mErr != nil {
			return nil, fmt.Errorf("marshal internal event %T: %w", ev, mErr)
		}
		envelopes = append(envelopes, OutboxEnvelope{
			Topic:   internalTopic,
			Message: newOutboxMessage(raw, orderID, obs.TraceID, causationID),
		})
	}
	if integrationTopic != "" {
		raw, mErr := proto.Marshal(integrationProto)
		if mErr != nil {
			return nil, fmt.Errorf("marshal integration proto %T: %w", ev, mErr)
		}
		envelopes = append(envelopes, OutboxEnvelope{
			Topic:   integrationTopic,
			Message: newOutboxMessage(raw, orderID, obs.TraceID, causationID),
		})
	}
	return envelopes, nil
}

func newOutboxMessage(payload []byte, orderID, traceID, causationID string) *message.Message {
	eventID := uuid.New().String()
	msg := message.NewMessage(eventID, payload)
	msg.Metadata.Set("event_id", eventID)
	msg.Metadata.Set("aggregate_id", orderID)
	msg.Metadata.Set("partition_key", orderID)
	if traceID != "" {
		msg.Metadata.Set("trace_id", traceID)
	}
	if causationID != "" {
		msg.Metadata.Set("causation_id", causationID)
	}
	return msg
}

func routeEvent(
	orderID string,
	ev any,
) (internalTopic, integrationTopic string, pb proto.Message, err error) {
	switch d := ev.(type) {
	case domain.OrderPlaced:
		return "", orderingevents.OrderPlacedTopic, &orderingevents.OrderPlaced{
			OrderId:    d.OrderID,
			CustomerId: d.CustomerID,
			TotalCents: d.TotalCents,
		}, nil
	case domain.OrderConfirmed:
		return InternalOrderConfirmedTopic, orderingevents.OrderConfirmedTopic, &orderingevents.OrderConfirmed{
			OrderId:         d.OrderID,
			PaidAmountCents: d.PaidAmountCents,
		}, nil
	case domain.OrderCanceled:
		return "", orderingevents.OrderCanceledTopic, &orderingevents.OrderCanceled{
			OrderId: d.OrderID,
			Reason:  d.Reason,
		}, nil
	case domain.FulfillmentRequested:
		return "",
			orderingevents.FulfillmentRequestedTopic,
			&orderingevents.FulfillmentRequested{
				OrderId: d.OrderID,
				Carrier: d.Carrier,
			},
			nil
	default:
		return "", "", nil, fmt.Errorf("%w: %T (order=%s)", ErrUnsupportedEvent, ev, orderID)
	}
}
