package cqrs

import (
	"context"

	"eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/commands"
	"eventsalsa.dev/cqrs/command"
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
