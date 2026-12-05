package persistence

import (
	"errors"
	"fmt"
	"uuid"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/public/events"
)

var (
	// ErrUnsupportedEvent indicates an emitted Payment domain event has no registered outbox encoder.
	ErrUnsupportedEvent = errors.New("payments persistence: unsupported domain event")
	// ErrMissingTopic indicates EventEncoder was not configured with a topic for an emitted event.
	ErrMissingTopic = errors.New("payments persistence: event topic cannot be empty")
)

// OutboxEnvelope pairs a target broker topic with its ready-to-publish Watermill message.
type OutboxEnvelope struct {
	Message *message.Message
	Topic   string
}

// Topics configures dedicated public Protobuf topics per Payments event type.
type Topics struct {
	PaymentCapturedPublic string
	PaymentDeclinedPublic string
}

// EventEncoder converts Payment domain events into dedicated-topic public integration envelopes.
type EventEncoder struct {
	Topics Topics
}

// Encode serializes ev as a Watermill Protobuf integration message onto its dedicated topic,
// propagating trace and causation metadata without type-switching headers.
func (e *EventEncoder) Encode(orderID string, ev any, obs cqrs.Observability) ([]OutboxEnvelope, error) {
	topic, integrationProto, err := e.routeEvent(ev)
	if err != nil {
		return nil, err
	}
	if topic == "" {
		return nil, fmt.Errorf("%w: %T", ErrMissingTopic, ev)
	}

	causationID := obs.CommandID
	if causationID == "" {
		causationID = obs.CausationID
	}

	raw, err := proto.Marshal(integrationProto)
	if err != nil {
		return nil, fmt.Errorf("marshal public proto %T: %w", ev, err)
	}

	eventID := uuid.New().String()
	msg := message.NewMessage(eventID, raw)
	msg.Metadata.Set("event_id", eventID)
	msg.Metadata.Set("aggregate_id", orderID)
	msg.Metadata.Set("partition_key", orderID)
	if obs.TraceID != "" {
		msg.Metadata.Set("trace_id", obs.TraceID)
	}
	if causationID != "" {
		msg.Metadata.Set("causation_id", causationID)
	}

	return []OutboxEnvelope{
		{Topic: topic, Message: msg},
	}, nil
}

func (e *EventEncoder) routeEvent(ev any) (topic string, pb proto.Message, err error) {
	switch d := ev.(type) {
	case domain.PaymentCaptured:
		return e.Topics.PaymentCapturedPublic, &paymentsevents.PaymentCaptured{
			PaymentId:   d.PaymentID,
			OrderId:     d.OrderID,
			AmountCents: d.AmountCents,
		}, nil
	case domain.PaymentDeclined:
		return e.Topics.PaymentDeclinedPublic, &paymentsevents.PaymentDeclined{
			PaymentId: d.PaymentID,
			OrderId:   d.OrderID,
			Reason:    d.Reason,
		}, nil
	default:
		return "", nil, fmt.Errorf("%w: %T", ErrUnsupportedEvent, ev)
	}
}
