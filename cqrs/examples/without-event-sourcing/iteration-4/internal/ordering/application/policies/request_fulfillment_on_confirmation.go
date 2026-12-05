package policies

import (
	"context"
	"errors"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
)

// RequestFulfillmentOnConfirmation coordinates FulfillmentPolicy when an order is confirmed.
type RequestFulfillmentOnConfirmation struct {
	bus         CommandDispatcher
	fulfillment domain.FulfillmentPolicy
}

// NewRequestFulfillmentOnConfirmation constructs the confirmation-to-fulfillment policy handler.
func NewRequestFulfillmentOnConfirmation(
	bus CommandDispatcher,
	defaultCarrier string,
) (*RequestFulfillmentOnConfirmation, error) {
	if bus == nil {
		return nil, errors.New("ordering policies: command dispatcher cannot be nil")
	}
	return &RequestFulfillmentOnConfirmation{
		bus:         bus,
		fulfillment: domain.FulfillmentPolicy{DefaultCarrier: defaultCarrier},
	}, nil
}

// Handle asks domain.FulfillmentPolicy whether to schedule shipment for confirmed and dispatches it.
func (h *RequestFulfillmentOnConfirmation) Handle(ctx context.Context, confirmed domain.OrderConfirmed) error {
	cmd, ok := h.fulfillment.PlanFulfillment(confirmed)
	if !ok {
		return nil
	}
	return h.bus.Dispatch(ctx, cmd)
}
