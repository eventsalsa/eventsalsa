package acl

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	domainevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"
	paymentsevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/payments/events"
)

// MarshalPaymentIntegrationEvent translates internal payment facts into public Protobuf events.
func MarshalPaymentIntegrationEvent(
	orderID string,
	ev any,
) (eventType string, payload []byte, publish bool, err error) {
	switch e := ev.(type) {
	case domainevents.PaymentCaptured:
		raw, err := proto.Marshal(&paymentsevents.PaymentCaptured{
			PaymentId:   e.PaymentID,
			OrderId:     orderID,
			AmountCents: e.AmountCents,
		})
		if err != nil {
			return "", nil, false, fmt.Errorf("payments acl: marshal PaymentCaptured: %w", err)
		}
		return "PaymentCaptured", raw, true, nil
	default:
		return "", nil, false, fmt.Errorf("%w: %T", ErrUnsupportedEvent, ev)
	}
}
