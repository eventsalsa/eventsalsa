package policies

import (
	"context"
	"errors"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
)

// CancelOnPaymentDeclined applies PaymentPolicy when payment authorization is refused.
type CancelOnPaymentDeclined struct {
	payments domain.PaymentPolicy
	bus      CommandDispatcher
}

// NewCancelOnPaymentDeclined constructs the payment-decline policy handler.
func NewCancelOnPaymentDeclined(bus CommandDispatcher) (*CancelOnPaymentDeclined, error) {
	if bus == nil {
		return nil, errors.New("ordering policies: command dispatcher cannot be nil")
	}
	return &CancelOnPaymentDeclined{bus: bus}, nil
}

// Handle dispatches CancelOrder with the reason chosen by domain.PaymentPolicy.
func (h *CancelOnPaymentDeclined) Handle(ctx context.Context, payment domain.DeclinedPayment) error {
	return h.bus.Dispatch(ctx, h.payments.DecideOnDecline(payment))
}
