package cqrs

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/public/commands"
)

// NewConfirmOrderHandler adapts public ConfirmOrder Protobuf contracts into domain handlers.
func NewConfirmOrderHandler(next command.Handler[domain.ConfirmOrder]) command.Func[*orderingcommands.ConfirmOrder] {
	return func(ctx context.Context, cmd *orderingcommands.ConfirmOrder) error {
		if cmd == nil {
			return ErrEmptyCommand
		}
		return next.Handle(ctx, domain.ConfirmOrder{
			OrderID:         cmd.GetOrderId(),
			PaidAmountCents: cmd.GetPaidAmountCents(),
		})
	}
}
