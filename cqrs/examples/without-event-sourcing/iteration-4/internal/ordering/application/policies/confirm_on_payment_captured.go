package policies

import (
	"context"
	"errors"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	"eventsalsa.dev/cqrs/persistence"
)

// ConfirmOnPaymentCaptured evaluates PaymentPolicy against current Order state when funds settle.
type ConfirmOnPaymentCaptured struct {
	payments domain.PaymentPolicy
	orders   OrderReader
	bus      CommandDispatcher
}

// NewConfirmOnPaymentCaptured constructs the payment-capture policy handler.
func NewConfirmOnPaymentCaptured(orders OrderReader, bus CommandDispatcher) (*ConfirmOnPaymentCaptured, error) {
	if orders == nil {
		return nil, errors.New("ordering policies: order reader cannot be nil")
	}
	if bus == nil {
		return nil, errors.New("ordering policies: command dispatcher cannot be nil")
	}
	return &ConfirmOnPaymentCaptured{
		orders: orders,
		bus:    bus,
	}, nil
}

// Handle loads the referenced order and dispatches the command chosen by domain.PaymentPolicy.
func (h *ConfirmOnPaymentCaptured) Handle(ctx context.Context, payment domain.CapturedPayment) error {
	order, err := h.orders.Load(ctx, payment.OrderID)
	if errors.Is(err, persistence.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	cmd, ok := h.payments.DecideOnCapture(order, payment)
	if !ok {
		return nil
	}
	return h.bus.Dispatch(ctx, cmd)
}
