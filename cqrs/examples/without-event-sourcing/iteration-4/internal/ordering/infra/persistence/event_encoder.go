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

// Internal domain event topics published inside Ordering's outbox.
const (
	DomainOrderPlacedTopic          = "ordering.domain.order_placed"
	DomainOrderConfirmedTopic       = "ordering.domain.order_confirmed"
	DomainOrderCanceledTopic        = "ordering.domain.order_canceled"
	DomainFulfillmentRequestedTopic = "ordering.domain.fulfillment_requested"
)

// ErrUnsupportedEvent indicates an emitted Order domain event has no registered outbox encoder.
var ErrUnsupportedEvent = errors.New("ordering persistence: unsupported domain event")

// OutboxEnvelope pairs a target broker topic with its ready-to-publish Watermill message.
type OutboxEnvelope struct {
	Message *message.Message
	Topic   string
}

// EncodeEvent serializes ev into its dedicated internal domain topic message and dedicated public
// Protobuf topic message, propagating trace and causation metadata.
func EncodeEvent(orderID string, ev any, obs cqrs.Observability) ([]OutboxEnvelope, error) {
	domainTopic, publicTopic, integrationProto, err := routeEvent(orderID, ev)
	if err != nil {
		return nil, err
	}

	causationID := obs.CommandID
	if causationID == "" {
		causationID = obs.CausationID
	}

	domainRaw, err := json.Marshal(ev)
	if err != nil {
		return nil, fmt.Errorf("marshal domain event %T: %w", ev, err)
	}
	domainMsg := newOutboxMessage(domainRaw, orderID, obs.TraceID, causationID)

	integrationRaw, err := proto.Marshal(integrationProto)
	if err != nil {
		return nil, fmt.Errorf("marshal public proto %T: %w", ev, err)
	}
	integrationMsg := newOutboxMessage(integrationRaw, orderID, obs.TraceID, causationID)

	return []OutboxEnvelope{
		{Topic: domainTopic, Message: domainMsg},
		{Topic: publicTopic, Message: integrationMsg},
	}, nil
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
) (domainTopic, publicTopic string, pb proto.Message, err error) {
	switch d := ev.(type) {
	case domain.OrderPlaced:
		return DomainOrderPlacedTopic, orderingevents.OrderPlacedTopic, &orderingevents.OrderPlaced{
			OrderId:    d.OrderID,
			CustomerId: d.CustomerID,
			TotalCents: d.TotalCents,
		}, nil
	case domain.OrderConfirmed:
		return DomainOrderConfirmedTopic, orderingevents.OrderConfirmedTopic, &orderingevents.OrderConfirmed{
			OrderId:         d.OrderID,
			PaidAmountCents: d.PaidAmountCents,
		}, nil
	case domain.OrderCanceled:
		return DomainOrderCanceledTopic, orderingevents.OrderCanceledTopic, &orderingevents.OrderCanceled{
			OrderId: d.OrderID,
			Reason:  d.Reason,
		}, nil
	case domain.FulfillmentRequested:
		return DomainFulfillmentRequestedTopic,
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
