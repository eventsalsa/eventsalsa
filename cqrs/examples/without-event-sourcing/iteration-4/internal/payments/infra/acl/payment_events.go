package acl

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/payments/events"
)

// MarshalPaymentIntegrationEvent translates internal payment facts into serialized Protobuf contracts.
func MarshalPaymentIntegrationEvent(
	orderID string,
	ev any,
) (eventType string, payload []byte, publish bool, err error) {
	var pb proto.Message
	switch e := ev.(type) {
	case domain.PaymentCaptured:
		eventType = "PaymentCaptured"
		pb = &paymentsevents.PaymentCaptured{
			PaymentId:   e.PaymentID,
			OrderId:     orderID,
			AmountCents: e.AmountCents,
		}
	case domain.PaymentFailed:
		eventType = "PaymentFailed"
		pb = &paymentsevents.PaymentFailed{
			PaymentId: e.PaymentID,
			OrderId:   orderID,
			Reason:    e.Reason,
		}
	default:
		return "", nil, false, fmt.Errorf("%w: %T", ErrUnsupportedEvent, ev)
	}

	raw, err := proto.Marshal(pb)
	if err != nil {
		return "", nil, false, fmt.Errorf("payments acl: marshal %s: %w", eventType, err)
	}
	return eventType, raw, true, nil
}
