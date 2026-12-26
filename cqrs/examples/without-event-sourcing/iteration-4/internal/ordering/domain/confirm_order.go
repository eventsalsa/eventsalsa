package domain

import eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain/events/v1"

// ConfirmOrder confirms a placed order with verified captured funds.
type ConfirmOrder struct {
	OrderID         string
	PaidAmountCents int64
}

// DecideConfirmOrder enforces confirmation invariants and emits OrderConfirmed.
//
//nolint:gocritic // hugeParam: matches persistence.NewCommandHandler value signature
func DecideConfirmOrder(state Order, cmd ConfirmOrder) ([]any, error) {
	if state.Status == "" {
		return nil, ErrNotPlaced
	}
	if state.Status == StatusConfirmed || state.Status == StatusFulfillmentRequested {
		return nil, ErrAlreadyConfirmed
	}
	if state.Status == StatusCanceled {
		return nil, ErrAlreadyCanceled
	}
	if cmd.PaidAmountCents <= 0 {
		return nil, ErrInvalidPaymentAmount
	}
	if cmd.PaidAmountCents < state.TotalCents {
		return nil, ErrInsufficientPayment
	}
	return []any{eventsv1.OrderConfirmed(cmd)}, nil
}
