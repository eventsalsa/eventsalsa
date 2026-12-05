package domain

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
	return []any{OrderPlaced(cmd)}, nil
}
