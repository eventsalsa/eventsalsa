package cqrs

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/public/commands"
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
