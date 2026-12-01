package domain

import (
	"strings"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
)

// RequestOrderFulfillment is an internal domain command triggered reactively on OrderConfirmed.
type RequestOrderFulfillment struct {
	OrderID string
	Carrier string
}

// DecideRequestOrderFulfillment validates fulfillment invariants and emits OrderFulfillmentRequested once.
func DecideRequestOrderFulfillment(state Order, cmd RequestOrderFulfillment) ([]any, error) {
	if !state.Placed {
		return nil, ErrNotPlaced
	}
	if !state.Confirmed {
		return nil, ErrNotConfirmed
	}
	carrier := strings.TrimSpace(cmd.Carrier)
	if carrier == "" {
		return nil, ErrEmptyCarrier
	}
	if state.FulfillmentRequested {
		return nil, nil
	}
	return []any{events.OrderFulfillmentRequested{Carrier: carrier}}, nil
}
