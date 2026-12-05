package cqrs

import (
	"context"

	"eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/commands"
	"eventsalsa.dev/cqrs/command"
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
