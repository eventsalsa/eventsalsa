package cqrs

import (
	"context"

	"eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/commands"
	"eventsalsa.dev/cqrs/command"
)

// NewConfirmOrderHandler adapts public ConfirmOrder Protobuf contracts into domain handlers.
func NewConfirmOrderHandler(
	next command.Handler[domain.ConfirmOrder],
) command.Func[*orderingcommands.ConfirmOrder] {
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
