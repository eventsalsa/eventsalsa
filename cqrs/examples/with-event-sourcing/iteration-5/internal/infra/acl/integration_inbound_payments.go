package acl

import (
	"errors"
	"strings"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/commands"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/upstream/payments"
)

// ErrInvalidIntegrationEvent indicates an incoming foreign BC event lacked required fields.
var ErrInvalidIntegrationEvent = errors.New("acl: invalid upstream payment integration event")

// TranslatePaymentCaptured maps an external Payments BC confirmation into a native ConfirmOrder.
func TranslatePaymentCaptured(ev *payments.PaymentCaptured) (*commands.ConfirmOrder, error) {
	if ev == nil || strings.TrimSpace(ev.GetOrderId()) == "" {
		return nil, ErrInvalidIntegrationEvent
	}
	return &commands.ConfirmOrder{
		OrderId: ev.GetOrderId(),
	}, nil
}
