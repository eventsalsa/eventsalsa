package cqrs

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/public/commands"
)

// NewPlaceOrderHandler adapts public PlaceOrder Protobuf contracts into domain handlers.
func NewPlaceOrderHandler(next command.Handler[domain.PlaceOrder]) command.Func[*orderingcommands.PlaceOrder] {
	return func(ctx context.Context, cmd *orderingcommands.PlaceOrder) error {
		if cmd == nil {
			return ErrEmptyCommand
		}
		return next.Handle(ctx, domain.PlaceOrder{
			OrderID:    cmd.GetOrderId(),
			CustomerID: cmd.GetCustomerId(),
			TotalCents: cmd.GetTotalCents(),
		})
	}
}
