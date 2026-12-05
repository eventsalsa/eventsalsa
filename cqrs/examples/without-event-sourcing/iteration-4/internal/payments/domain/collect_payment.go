package domain

import "strings"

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
		return []any{PaymentDeclined{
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
