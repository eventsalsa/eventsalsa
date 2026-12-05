package domain

import "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"

// PlaceOrder locks draft items and submits the order for payment collection.
type PlaceOrder struct {
	OrderID string
}

// DecidePlaceOrder enforces placement invariants and emits events.OrderPlaced.
//
//nolint:gocritic // hugeParam: matches persistence.NewCommandHandler value signature
func DecidePlaceOrder(state Order, _ PlaceOrder) ([]any, error) {
	switch state.Status {
	case "":
		return nil, ErrNotCreated
	case StatusDraft:
	case StatusPlaced:
		return nil, ErrAlreadyPlaced
	case StatusConfirmed, StatusFulfillmentRequested:
		return nil, ErrAlreadyConfirmed
	case StatusCanceled:
		return nil, ErrAlreadyCanceled
	}
	if state.ItemCount <= 0 || state.TotalCents <= 0 {
		return nil, ErrEmptyOrder
	}
	return []any{events.OrderPlaced{
		CustomerID: state.CustomerID,
		TotalCents: state.TotalCents,
	}}, nil
}
