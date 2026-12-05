package domain

import "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"

// ConfirmOrder confirms a placed order with verified captured funds.
type ConfirmOrder struct {
	OrderID         string
	PaidAmountCents int64
}

// DecideConfirmOrder enforces confirmation invariants and emits events.OrderConfirmed.
//
//nolint:gocritic // hugeParam: matches persistence.NewCommandHandler value signature
func DecideConfirmOrder(state Order, cmd ConfirmOrder) ([]any, error) {
	switch state.Status {
	case "", StatusDraft:
		return nil, ErrNotPlaced
	case StatusPlaced:
	case StatusConfirmed, StatusFulfillmentRequested:
		return nil, ErrAlreadyConfirmed
	case StatusCanceled:
		return nil, ErrAlreadyCanceled
	}
	if cmd.PaidAmountCents <= 0 {
		return nil, ErrInvalidPaymentAmount
	}
	if cmd.PaidAmountCents < state.TotalCents {
		return nil, ErrInsufficientPayment
	}
	return []any{events.OrderConfirmed{
		PaidAmountCents: cmd.PaidAmountCents,
	}}, nil
}
