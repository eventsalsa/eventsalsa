package cqrs

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/public/commands"
)

// NewRequestFulfillmentHandler adapts public RequestFulfillment Protobuf contracts into domain handlers.
func NewRequestFulfillmentHandler(
	next command.Handler[domain.RequestFulfillment],
) command.Func[*orderingcommands.RequestFulfillment] {
	return func(ctx context.Context, cmd *orderingcommands.RequestFulfillment) error {
		if cmd == nil {
			return ErrEmptyCommand
		}
		return next.Handle(ctx, domain.RequestFulfillment{
			OrderID: cmd.GetOrderId(),
			Carrier: cmd.GetCarrier(),
		})
	}
}
