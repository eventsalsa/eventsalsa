package domain

import (
	"strings"

	eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain/events/v1"
)

// RequestFulfillment initiates shipment scheduling for a confirmed order.
type RequestFulfillment struct {
	OrderID string
	Carrier string
}

// DecideRequestFulfillment enforces fulfillment readiness and emits FulfillmentRequested.
//
//nolint:gocritic // hugeParam: matches persistence.NewCommandHandler value signature
func DecideRequestFulfillment(state Order, cmd RequestFulfillment) ([]any, error) {
	if state.Status == "" {
		return nil, ErrNotPlaced
	}
	if state.Status == StatusCanceled {
		return nil, ErrAlreadyCanceled
	}
	if state.Status == StatusFulfillmentRequested {
		return nil, ErrAlreadyFulfillmentRequested
	}
	if state.Status != StatusConfirmed {
		return nil, ErrNotConfirmed
	}
	if strings.TrimSpace(cmd.Carrier) == "" {
		return nil, ErrEmptyCarrier
	}
	return []any{eventsv1.FulfillmentRequested(cmd)}, nil
}
