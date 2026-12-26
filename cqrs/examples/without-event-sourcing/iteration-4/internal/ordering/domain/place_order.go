package domain

import eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain/events/v1"

// PlaceOrder creates a new customer order.
type PlaceOrder struct {
	OrderID    string
	CustomerID string
	TotalCents int64
}

// DecidePlaceOrder enforces creation invariants and emits OrderPlaced.
//
//nolint:gocritic // hugeParam: matches persistence.NewCommandHandler value signature
func DecidePlaceOrder(state Order, cmd PlaceOrder) ([]any, error) {
	if state.Status != "" {
		return nil, ErrAlreadyPlaced
	}
	if cmd.TotalCents <= 0 {
		return nil, ErrInvalidOrderTotal
	}
	return []any{eventsv1.OrderPlaced(cmd)}, nil
}
