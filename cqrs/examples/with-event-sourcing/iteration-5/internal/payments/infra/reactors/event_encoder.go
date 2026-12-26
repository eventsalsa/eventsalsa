package reactors

import (
	"fmt"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/persistence"
	paymentsevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/public/events"
	cqrsmessaging "eventsalsa.dev/cqrs/messaging"
	"eventsalsa.dev/store"
)

const boundedContext = "payments"

// EventEnvelope pairs a target Watermill topic with its encoded message.
type EventEnvelope struct {
	Message *message.Message
	Topic   string
}

// EncodePersistedEvent translates a persisted Payment event into its Watermill integration envelope
// stamped with canonical eventsalsa.dev/cqrs/messaging headers.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func EncodePersistedEvent(pe store.PersistedEvent) ([]EventEnvelope, error) {
	domainEv, err := persistence.FromESEvent(pe)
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
	env := cqrsmessaging.Envelope{
		Kind:        cqrsmessaging.KindEvent,
		Scope:       cqrsmessaging.ScopeContract,
		Type:        pe.EventType,
		BC:          boundedContext,
		ContentType: cqrsmessaging.ContentTypeProtobuf,
		EventID:     eventID,
		Encryption:  cqrsmessaging.EncryptionNone,
	}
	if pe.TraceID.Valid && pe.TraceID.String != "" {
		env.TraceID = pe.TraceID.String
	}
	if pe.CausationID.Valid && pe.CausationID.String != "" {
		env.CausationID = pe.CausationID.String
	}
	if envErr := env.ApplyToMap(msg.Metadata); envErr != nil {
		return nil, envErr
	}
	msg.Metadata.Set("aggregate_id", pe.StreamID)
	msg.Metadata.Set("partition_key", pe.StreamID)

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
