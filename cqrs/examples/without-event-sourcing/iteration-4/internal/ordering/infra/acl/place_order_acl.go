package acl

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/commands"
)

// NewPlaceOrderACL translates public PlaceOrder Protobuf contracts into internal domain commands.
func NewPlaceOrderACL(next command.Handler[domain.PlaceOrder]) command.Func[*orderingcommands.PlaceOrder] {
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
