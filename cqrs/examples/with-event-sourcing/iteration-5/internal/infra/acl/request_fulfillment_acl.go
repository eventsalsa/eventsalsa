package acl

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/commands"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/domain"
)

// NewRequestFulfillmentACL adapts Protobuf RequestOrderFulfillment contracts into domain commands.
func NewRequestFulfillmentACL(
	next command.Handler[domain.RequestOrderFulfillment],
) command.Func[*commands.RequestOrderFulfillment] {
	return func(ctx context.Context, cmd *commands.RequestOrderFulfillment) error {
		if cmd == nil {
			return ErrEmptyCommand
		}
		return next.Handle(ctx, domain.RequestOrderFulfillment{
			OrderID: cmd.GetOrderId(),
			Carrier: cmd.GetCarrier(),
		})
	}
}
