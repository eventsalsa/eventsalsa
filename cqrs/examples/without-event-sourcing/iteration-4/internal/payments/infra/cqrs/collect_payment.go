package cqrs

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	paymentscommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/public/commands"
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
