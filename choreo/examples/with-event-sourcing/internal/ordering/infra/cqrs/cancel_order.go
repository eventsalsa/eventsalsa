package cqrs

import (
	"context"

	"eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/commands"
	"eventsalsa.dev/cqrs/command"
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
