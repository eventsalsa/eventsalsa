package acl

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	paymentscommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/payments/commands"
)

// NewProcessPaymentACL translates public ProcessPayment Protobuf contracts into domain commands.
func NewProcessPaymentACL(next command.Handler[domain.ProcessPayment]) command.Func[*paymentscommands.ProcessPayment] {
	return func(ctx context.Context, cmd *paymentscommands.ProcessPayment) error {
		if cmd == nil {
			return ErrEmptyCommand
		}
		return next.Handle(ctx, domain.ProcessPayment{
			OrderID:     cmd.GetOrderId(),
			CustomerID:  cmd.GetCustomerId(),
			AmountCents: cmd.GetAmountCents(),
		})
	}
}
