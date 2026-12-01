package domain

import "strings"

// CancelOrder is the internal domain command canceling a placed order.
type CancelOrder struct {
	OrderID string
	Reason  string
}

// DecideCancelOrder enforces cancellation invariants against current state and emits OrderCanceled.
func DecideCancelOrder(state Order, cmd CancelOrder) ([]any, error) {
	if state.Status == "" {
		return nil, ErrNotPlaced
	}
	if state.Status == StatusConfirmed {
		return nil, ErrAlreadyConfirmed
	}
	if state.Status == StatusCanceled {
		return nil, ErrAlreadyCanceled
	}
	if strings.TrimSpace(cmd.Reason) == "" {
		return nil, ErrCancellationReasonRequired
	}
	return []any{OrderCanceled(cmd)}, nil
}
