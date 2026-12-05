package cqrs

import (
	"context"

	"eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/commands"
	"eventsalsa.dev/cqrs/command"
)

// NewAddOrderItemHandler adapts public AddOrderItem Protobuf contracts into domain handlers.
func NewAddOrderItemHandler(
	next command.Handler[domain.AddOrderItem],
) command.Func[*orderingcommands.AddOrderItem] {
	return func(ctx context.Context, cmd *orderingcommands.AddOrderItem) error {
		if cmd == nil {
			return ErrEmptyCommand
		}
		return next.Handle(ctx, domain.AddOrderItem{
			OrderID:   cmd.GetOrderId(),
			SKU:       cmd.GetSku(),
			UnitCents: cmd.GetUnitCents(),
			Quantity:  cmd.GetQuantity(),
		})
	}
}
