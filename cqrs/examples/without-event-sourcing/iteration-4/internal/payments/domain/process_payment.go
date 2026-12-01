package domain

import "strings"

// ProcessPayment authorizes and either captures or declines payment for an order.
type ProcessPayment struct {
	OrderID     string
	CustomerID  string
	AmountCents int64
}

// DecideProcessPayment enforces idempotency/amount checks and emits PaymentCaptured or PaymentFailed.
func DecideProcessPayment(state Payment, cmd ProcessPayment) ([]any, error) {
	if state.Status != "" {
		return nil, ErrAlreadyProcessed
	}
	if cmd.AmountCents <= 0 {
		return nil, ErrInvalidAmount
	}

	paymentID := "pay-" + cmd.OrderID
	if strings.Contains(cmd.CustomerID, "declined") {
		return []any{PaymentFailed{
			PaymentID: paymentID,
			OrderID:   cmd.OrderID,
			Reason:    "card declined",
		}}, nil
	}
	return []any{PaymentCaptured{
		PaymentID:   paymentID,
		OrderID:     cmd.OrderID,
		AmountCents: cmd.AmountCents,
	}}, nil
}
