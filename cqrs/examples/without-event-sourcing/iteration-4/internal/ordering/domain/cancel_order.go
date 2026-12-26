package domain

import (
	"strings"

	eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain/events/v1"
)

// CancelOrder cancels an unconfirmed order with an explicit business reason.
type CancelOrder struct {
	OrderID string
	Reason  string
}

// DecideCancelOrder enforces cancellation invariants and emits OrderCanceled.
//
//nolint:gocritic // hugeParam: matches persistence.NewCommandHandler value signature
func DecideCancelOrder(state Order, cmd CancelOrder) ([]any, error) {
	if state.Status == "" {
		return nil, ErrNotPlaced
	}
	if state.Status == StatusConfirmed || state.Status == StatusFulfillmentRequested {
		return nil, ErrAlreadyConfirmed
	}
	if state.Status == StatusCanceled {
		return nil, ErrAlreadyCanceled
	}
	if strings.TrimSpace(cmd.Reason) == "" {
		return nil, ErrCancellationReasonRequired
	}
	return []any{eventsv1.OrderCanceled(cmd)}, nil
}
