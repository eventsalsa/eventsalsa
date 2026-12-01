package domain

// ConfirmOrder is the internal domain command confirming a placed order after payment capture.
type ConfirmOrder struct {
	OrderID string
}

// DecideConfirmOrder enforces confirmation invariants and emits OrderConfirmed.
func DecideConfirmOrder(state Order, cmd ConfirmOrder) ([]any, error) {
	if state.Status == "" {
		return nil, ErrNotPlaced
	}
	if state.Status == StatusConfirmed {
		return nil, ErrAlreadyConfirmed
	}
	if state.Status == StatusCanceled {
		return nil, ErrAlreadyCanceled
	}
	return []any{OrderConfirmed(cmd)}, nil
}
