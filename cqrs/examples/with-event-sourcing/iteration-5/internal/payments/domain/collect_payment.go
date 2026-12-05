package domain

import (
	"strings"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"
)

const declinedCustomerID = "cust-declined"

// CollectPayment authorizes and captures funds for a placed order.
type CollectPayment struct {
	OrderID     string
	CustomerID  string
	AmountCents int64
}

// DecideCollectPayment enforces collection invariants and emits PaymentCaptured or PaymentDeclined.
//
//nolint:gocritic // hugeParam: matches persistence.NewCommandHandler value signature
func DecideCollectPayment(state Payment, cmd CollectPayment) ([]any, error) {
	if state.Status != "" {
		return nil, ErrAlreadyProcessed
	}
	if strings.TrimSpace(cmd.CustomerID) == "" {
		return nil, ErrEmptyCustomerID
	}
	if cmd.AmountCents <= 0 {
		return nil, ErrInvalidAmount
	}

	paymentID := "pay-" + cmd.OrderID
	if cmd.CustomerID == declinedCustomerID {
		return []any{events.PaymentDeclined{
			PaymentID:  paymentID,
			CustomerID: cmd.CustomerID,
			Reason:     "card declined",
		}}, nil
	}
	return []any{events.PaymentCaptured{
		PaymentID:   paymentID,
		CustomerID:  cmd.CustomerID,
		AmountCents: cmd.AmountCents,
	}}, nil
}
