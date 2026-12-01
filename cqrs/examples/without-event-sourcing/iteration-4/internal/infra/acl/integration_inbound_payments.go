package acl

import (
	"errors"
	"strings"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/commands"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/upstream/payments"
)

// ErrInvalidIntegrationEvent indicates an incoming foreign BC event lacked required fields.
var ErrInvalidIntegrationEvent = errors.New("acl: invalid upstream payment integration event")

// TranslatePaymentFailed maps an external Payments BC failure event into a native CancelOrder.
func TranslatePaymentFailed(ev *payments.PaymentFailed) (*commands.CancelOrder, error) {
	if ev == nil || strings.TrimSpace(ev.GetOrderId()) == "" {
		return nil, ErrInvalidIntegrationEvent
	}
	reason := strings.TrimSpace(ev.GetReason())
	if reason == "" {
		reason = "payment failed"
	}
	return &commands.CancelOrder{
		OrderId: ev.GetOrderId(),
		Reason:  reason,
	}, nil
}
