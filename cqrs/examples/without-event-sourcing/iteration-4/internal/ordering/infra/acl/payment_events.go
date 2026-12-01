package acl

import (
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	orderingcommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/commands"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/payments/events"
)

// TranslatePaymentEvent decodes external Payments integration events and translates them into
// native ordering commands (returning nil, nil for unrecognized events that need no ordering action).
func TranslatePaymentEvent(eventType string, payload []byte) (any, error) {
	switch eventType {
	case "PaymentCaptured":
		var ev paymentsevents.PaymentCaptured
		if err := proto.Unmarshal(payload, &ev); err != nil {
			return nil, messaging.Permanent(fmt.Errorf("%w: %w", ErrInvalidPaymentEvent, err))
		}
		if strings.TrimSpace(ev.GetOrderId()) == "" {
			return nil, messaging.Permanent(ErrInvalidPaymentEvent)
		}
		return &orderingcommands.ConfirmOrder{OrderId: ev.GetOrderId()}, nil

	case "PaymentFailed":
		var ev paymentsevents.PaymentFailed
		if err := proto.Unmarshal(payload, &ev); err != nil {
			return nil, messaging.Permanent(fmt.Errorf("%w: %w", ErrInvalidPaymentEvent, err))
		}
		if strings.TrimSpace(ev.GetOrderId()) == "" {
			return nil, messaging.Permanent(ErrInvalidPaymentEvent)
		}
		reason := strings.TrimSpace(ev.GetReason())
		if reason == "" {
			reason = "payment failed"
		}
		return &orderingcommands.CancelOrder{
			OrderId: ev.GetOrderId(),
			Reason:  reason,
		}, nil

	default:
		return nil, nil
	}
}
