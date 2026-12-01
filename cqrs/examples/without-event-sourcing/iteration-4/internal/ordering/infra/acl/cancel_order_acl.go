package acl

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/commands"
)

// NewCancelOrderACL translates public CancelOrder Protobuf contracts into internal domain commands.
func NewCancelOrderACL(next command.Handler[domain.CancelOrder]) command.Func[*orderingcommands.CancelOrder] {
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
