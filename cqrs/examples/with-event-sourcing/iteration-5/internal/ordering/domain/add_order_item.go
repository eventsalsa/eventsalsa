package domain

import (
	"strings"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
)

// AddOrderItem appends line-item units to a draft order.
type AddOrderItem struct {
	OrderID   string
	SKU       string
	UnitCents int64
	Quantity  int64
}

// DecideAddOrderItem validates draft item additions and emits events.OrderItemAdded.
//
//nolint:gocritic // hugeParam: matches persistence.NewCommandHandler value signature
func DecideAddOrderItem(state Order, cmd AddOrderItem) ([]any, error) {
	switch state.Status {
	case "":
		return nil, ErrNotCreated
	case StatusDraft:
	case StatusPlaced:
		return nil, ErrAlreadyPlaced
	case StatusConfirmed, StatusFulfillmentRequested:
		return nil, ErrAlreadyConfirmed
	case StatusCanceled:
		return nil, ErrAlreadyCanceled
	}
	if strings.TrimSpace(cmd.SKU) == "" {
		return nil, ErrEmptySKU
	}
	if cmd.UnitCents <= 0 || cmd.Quantity <= 0 {
		return nil, ErrInvalidAmount
	}
	return []any{events.OrderItemAdded{
		SKU:       cmd.SKU,
		UnitCents: cmd.UnitCents,
		Quantity:  cmd.Quantity,
	}}, nil
}
