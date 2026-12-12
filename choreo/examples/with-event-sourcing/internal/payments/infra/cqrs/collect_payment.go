package cqrs

import (
	"context"

	"eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/domain"
	paymentscommands "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/public/commands"
	"eventsalsa.dev/cqrs/command"
)

// NewCollectPaymentHandler adapts public CollectPayment Protobuf contracts into domain handlers.
func NewCollectPaymentHandler(
	next command.Handler[domain.CollectPayment],
) command.Func[*paymentscommands.CollectPayment] {
	return func(ctx context.Context, cmd *paymentscommands.CollectPayment) error {
		if cmd == nil {
			return ErrEmptyCommand
		}
		return next.Handle(ctx, domain.CollectPayment{
			OrderID:     cmd.GetOrderId(),
			CustomerID:  cmd.GetCustomerId(),
			AmountCents: cmd.GetAmountCents(),
		})
	}
}
