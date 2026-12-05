package domain

import (
	"strings"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
)

// RequestFulfillment dispatches a confirmed order to a shipping carrier.
type RequestFulfillment struct {
	OrderID string
	Carrier string
}

// DecideRequestFulfillment enforces fulfillment invariants and emits events.FulfillmentRequested.
//
//nolint:gocritic // hugeParam: matches persistence.NewCommandHandler value signature
func DecideRequestFulfillment(state Order, cmd RequestFulfillment) ([]any, error) {
	switch state.Status {
	case "", StatusDraft, StatusPlaced:
		return nil, ErrNotConfirmed
	case StatusCanceled:
		return nil, ErrAlreadyCanceled
	case StatusFulfillmentRequested:
		return nil, ErrAlreadyFulfillmentRequested
	case StatusConfirmed:
	}
	if strings.TrimSpace(cmd.Carrier) == "" {
		return nil, ErrEmptyCarrier
	}
	return []any{events.FulfillmentRequested{
		Carrier: cmd.Carrier,
	}}, nil
}
