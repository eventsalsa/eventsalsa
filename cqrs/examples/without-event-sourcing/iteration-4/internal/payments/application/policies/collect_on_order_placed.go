package policies

import (
	"context"
	"errors"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
)

// CollectOnOrderPlaced evaluates CollectionPolicy when a new order placement notice arrives.
type CollectOnOrderPlaced struct {
	collection domain.CollectionPolicy
	bus        CommandDispatcher
}

// NewCollectOnOrderPlaced constructs the order-placed payment collection policy handler.
func NewCollectOnOrderPlaced(bus CommandDispatcher) (*CollectOnOrderPlaced, error) {
	if bus == nil {
		return nil, errors.New("payments policies: command dispatcher cannot be nil")
	}
	return &CollectOnOrderPlaced{bus: bus}, nil
}

// Handle asks domain.CollectionPolicy whether to initiate payment collection and dispatches CollectPayment.
func (h *CollectOnOrderPlaced) Handle(ctx context.Context, notice domain.PlacedOrderNotice) error {
	cmd, ok := h.collection.OnOrderPlaced(notice)
	if !ok {
		return nil
	}
	return h.bus.Dispatch(ctx, cmd)
}
