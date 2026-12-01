package acl

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/commands"
)

// NewConfirmOrderACL translates public ConfirmOrder Protobuf contracts into internal domain commands.
func NewConfirmOrderACL(next command.Handler[domain.ConfirmOrder]) command.Func[*orderingcommands.ConfirmOrder] {
	return func(ctx context.Context, cmd *orderingcommands.ConfirmOrder) error {
		if cmd == nil {
			return ErrEmptyCommand
		}
		return next.Handle(ctx, domain.ConfirmOrder{
			OrderID: cmd.GetOrderId(),
		})
	}
}
