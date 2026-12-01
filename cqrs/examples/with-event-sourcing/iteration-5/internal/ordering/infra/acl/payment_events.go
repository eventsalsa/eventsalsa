package acl

import (
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/messaging"
	orderingcommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/ordering/commands"
	paymentsevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/payments/events"
)

// TranslatePaymentEvent decodes foreign Payments integration events into native Ordering commands.
func TranslatePaymentEvent(eventType string, payload []byte) (any, error) {
	if eventType != "PaymentCaptured" {
		return nil, nil
	}
	var ev paymentsevents.PaymentCaptured
	if err := proto.Unmarshal(payload, &ev); err != nil {
		return nil, messaging.Permanent(fmt.Errorf("%w: %w", ErrInvalidPaymentEvent, err))
	}
	if strings.TrimSpace(ev.GetOrderId()) == "" {
		return nil, messaging.Permanent(ErrInvalidPaymentEvent)
	}
	return &orderingcommands.ConfirmOrder{OrderId: ev.GetOrderId()}, nil
}
