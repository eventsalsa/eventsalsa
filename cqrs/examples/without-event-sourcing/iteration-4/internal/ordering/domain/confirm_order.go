package domain

// ConfirmOrder confirms a placed order after payment capture.
type ConfirmOrder struct {
	OrderID string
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
	return []any{OrderConfirmed(cmd)}, nil
}
