package domain

import (
	"strings"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
)

// CancelOrder cancels an unconfirmed order with an explicit business reason.
type CancelOrder struct {
	OrderID string
	Reason  string
}

// DecideCancelOrder enforces cancellation invariants and emits events.OrderCanceled.
//
//nolint:gocritic // hugeParam: matches persistence.NewCommandHandler value signature
func DecideCancelOrder(state Order, cmd CancelOrder) ([]any, error) {
	switch state.Status {
	case "", StatusDraft:
		return nil, ErrNotPlaced
	case StatusPlaced:
	case StatusConfirmed, StatusFulfillmentRequested:
		return nil, ErrAlreadyConfirmed
	case StatusCanceled:
		return nil, ErrAlreadyCanceled
	}
	if strings.TrimSpace(cmd.Reason) == "" {
		return nil, ErrCancellationReasonRequired
	}
	return []any{events.OrderCanceled{
		Reason: cmd.Reason,
	}}, nil
}
