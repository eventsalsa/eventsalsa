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

var (
	// ErrUnsupportedEvent indicates an emitted Order domain event has no registered outbox encoder.
	ErrUnsupportedEvent = errors.New("ordering persistence: unsupported domain event")
	// ErrMissingTopic indicates EventEncoder was not configured with a topic for an emitted event.
	ErrMissingTopic = errors.New("ordering persistence: event topic cannot be empty")
)

// OutboxEnvelope pairs a target broker topic with its ready-to-publish Watermill message.
type OutboxEnvelope struct {
	Message *message.Message
	Topic   string
}

// Topics configures dedicated domain JSON and public Protobuf topics per Ordering event type.
type Topics struct {
	OrderPlacedDomain          string
	OrderConfirmedDomain       string
	OrderCanceledDomain        string
	FulfillmentRequestedDomain string
	OrderPlacedPublic          string
	OrderConfirmedPublic       string
	OrderCanceledPublic        string
	FulfillmentRequestedPublic string
}

// EventEncoder converts one domain event into dedicated-topic internal and public outbox envelopes.
type EventEncoder struct {
	Topics Topics
}

// Encode serializes ev into a dedicated internal domain topic message and a dedicated public
// Protobuf topic message, propagating trace and causation metadata without type-switching headers.
func (e *EventEncoder) Encode(orderID string, ev any, obs cqrs.Observability) ([]OutboxEnvelope, error) {
	domainTopic, publicTopic, integrationProto, err := e.routeEvent(orderID, ev)
	if err != nil {
		return nil, err
	}
	if domainTopic == "" || publicTopic == "" {
		return nil, fmt.Errorf("%w: %T", ErrMissingTopic, ev)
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

func (e *EventEncoder) routeEvent(
	orderID string,
	ev any,
) (domainTopic, publicTopic string, pb proto.Message, err error) {
	switch d := ev.(type) {
	case domain.OrderPlaced:
		return e.Topics.OrderPlacedDomain, e.Topics.OrderPlacedPublic, &orderingevents.OrderPlaced{
			OrderId:    d.OrderID,
			CustomerId: d.CustomerID,
			TotalCents: d.TotalCents,
		}, nil
	case domain.OrderConfirmed:
		return e.Topics.OrderConfirmedDomain, e.Topics.OrderConfirmedPublic, &orderingevents.OrderConfirmed{
			OrderId:         d.OrderID,
			PaidAmountCents: d.PaidAmountCents,
		}, nil
	case domain.OrderCanceled:
		return e.Topics.OrderCanceledDomain, e.Topics.OrderCanceledPublic, &orderingevents.OrderCanceled{
			OrderId: d.OrderID,
			Reason:  d.Reason,
		}, nil
	case domain.FulfillmentRequested:
		return e.Topics.FulfillmentRequestedDomain,
			e.Topics.FulfillmentRequestedPublic,
			&orderingevents.FulfillmentRequested{
				OrderId: d.OrderID,
				Carrier: d.Carrier,
			},
			nil
	default:
		return "", "", nil, fmt.Errorf("%w: %T (order=%s)", ErrUnsupportedEvent, ev, orderID)
	}
}
