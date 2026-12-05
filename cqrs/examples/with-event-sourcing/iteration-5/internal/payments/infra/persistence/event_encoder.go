package persistence

import (
	"fmt"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"
	paymentsevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/public/events"
	"eventsalsa.dev/store"
)

// EventEnvelope pairs a target Watermill topic with its encoded message.
type EventEnvelope struct {
	Message *message.Message
	Topic   string
}

// EncodePersistedEvent translates a persisted Payment event into its Watermill integration envelope.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func EncodePersistedEvent(pe store.PersistedEvent) ([]EventEnvelope, error) {
	domainEv, err := FromESEvent(pe)
	if err != nil {
		return nil, err
	}

	topic, integrationProto, err := toIntegrationProto(pe.StreamID, domainEv)
	if err != nil {
		return nil, err
	}

	raw, err := proto.Marshal(integrationProto)
	if err != nil {
		return nil, fmt.Errorf("marshal integration proto %s: %w", pe.EventType, err)
	}

	eventID := pe.EventID.String()
	msg := message.NewMessage(eventID, raw)
	msg.Metadata.Set("event_id", eventID)
	msg.Metadata.Set("aggregate_id", pe.StreamID)
	msg.Metadata.Set("partition_key", pe.StreamID)
	if pe.TraceID.Valid && pe.TraceID.String != "" {
		msg.Metadata.Set("trace_id", pe.TraceID.String)
	}
	if pe.CausationID.Valid && pe.CausationID.String != "" {
		msg.Metadata.Set("causation_id", pe.CausationID.String)
	}

	return []EventEnvelope{{Topic: topic, Message: msg}}, nil
}

func toIntegrationProto(orderID string, ev any) (topic string, pb proto.Message, err error) {
	switch d := ev.(type) {
	case events.PaymentCaptured:
		return paymentsevents.PaymentCapturedTopic, &paymentsevents.PaymentCaptured{
			PaymentId:   d.PaymentID,
			OrderId:     orderID,
			AmountCents: d.AmountCents,
		}, nil
	case events.PaymentDeclined:
		return paymentsevents.PaymentDeclinedTopic, &paymentsevents.PaymentDeclined{
			PaymentId: d.PaymentID,
			OrderId:   orderID,
			Reason:    d.Reason,
		}, nil
	default:
		return "", nil, fmt.Errorf("%w: unsupported domain event %T", store.ErrUnknownEvent, ev)
	}
}
