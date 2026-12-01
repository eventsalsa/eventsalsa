package acl

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/ordering/commands"
)

// NewRequestFulfillmentACL adapts Protobuf RequestOrderFulfillment contracts into domain commands.
func NewRequestFulfillmentACL(
	next command.Handler[domain.RequestOrderFulfillment],
) command.Func[*orderingcommands.RequestOrderFulfillment] {
	return func(ctx context.Context, cmd *orderingcommands.RequestOrderFulfillment) error {
		if cmd == nil {
			return ErrEmptyCommand
		}
		return next.Handle(ctx, domain.RequestOrderFulfillment{
			OrderID: cmd.GetOrderId(),
			Carrier: cmd.GetCarrier(),
		})
	}
}
