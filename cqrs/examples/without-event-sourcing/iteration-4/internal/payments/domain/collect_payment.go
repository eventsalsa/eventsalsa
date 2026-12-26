package domain

import (
	"strings"

	eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain/events/v1"
)

// CollectPayment authorizes and settles payment collection for one order.
type CollectPayment struct {
	OrderID     string
	CustomerID  string
	AmountCents int64
}

// DecideCollectPayment enforces idempotency/amount checks and emits PaymentCaptured or PaymentDeclined.
func DecideCollectPayment(state Payment, cmd CollectPayment) ([]any, error) {
	if state.Status != "" {
		return nil, ErrAlreadyCollected
	}
	if cmd.AmountCents <= 0 {
		return nil, ErrInvalidAmount
	}

	paymentID := "pay-" + cmd.OrderID
	if strings.Contains(cmd.CustomerID, "declined") {
		return []any{eventsv1.PaymentDeclined{
			PaymentID: paymentID,
			OrderID:   cmd.OrderID,
			Reason:    "card declined",
		}}, nil
	}
	return []any{eventsv1.PaymentCaptured{
		PaymentID:   paymentID,
		OrderID:     cmd.OrderID,
		AmountCents: cmd.AmountCents,
	}}, nil
}
