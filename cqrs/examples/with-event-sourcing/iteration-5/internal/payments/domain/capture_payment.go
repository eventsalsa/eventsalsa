package domain

import (
	"strings"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"
)

// CapturePayment requests capturing funds for an order.
type CapturePayment struct {
	OrderID     string
	PaymentID   string
	AmountCents int64
}

// DecideCapturePayment enforces payment capture invariants and emits PaymentCaptured.
func DecideCapturePayment(state Payment, cmd CapturePayment) ([]any, error) {
	if state.Captured {
		return nil, ErrAlreadyCaptured
	}
	if strings.TrimSpace(cmd.PaymentID) == "" {
		return nil, ErrMissingPaymentID
	}
	if cmd.AmountCents <= 0 {
		return nil, ErrInvalidAmount
	}
	return []any{events.PaymentCaptured{
		PaymentID:   cmd.PaymentID,
		OrderID:     cmd.OrderID,
		AmountCents: cmd.AmountCents,
	}}, nil
}
