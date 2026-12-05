package cqrs

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/public/commands"
)

// NewCreateOrderHandler adapts public CreateOrder Protobuf contracts into domain handlers.
func NewCreateOrderHandler(
	next command.Handler[domain.CreateOrder],
) command.Func[*orderingcommands.CreateOrder] {
	return func(ctx context.Context, cmd *orderingcommands.CreateOrder) error {
		if cmd == nil {
			return ErrEmptyCommand
		}
		return next.Handle(ctx, domain.CreateOrder{
			OrderID:    cmd.GetOrderId(),
			CustomerID: cmd.GetCustomerId(),
		})
	}
}
