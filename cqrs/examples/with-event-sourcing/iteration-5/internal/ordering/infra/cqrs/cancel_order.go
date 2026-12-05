package cqrs

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/public/commands"
)

// NewCancelOrderHandler adapts public CancelOrder Protobuf contracts into domain handlers.
func NewCancelOrderHandler(
	next command.Handler[domain.CancelOrder],
) command.Func[*orderingcommands.CancelOrder] {
	return func(ctx context.Context, cmd *orderingcommands.CancelOrder) error {
		if cmd == nil {
			return ErrEmptyCommand
		}
		return next.Handle(ctx, domain.CancelOrder{
			OrderID: cmd.GetOrderId(),
			Reason:  cmd.GetReason(),
		})
	}
}
