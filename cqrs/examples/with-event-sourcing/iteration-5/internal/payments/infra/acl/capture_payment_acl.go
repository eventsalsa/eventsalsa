package acl

import (
	"context"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain"
	paymentscommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/payments/commands"
)

// NewCapturePaymentACL adapts public CapturePayment Protobuf contracts into domain commands.
func NewCapturePaymentACL(next command.Handler[domain.CapturePayment]) command.Func[*paymentscommands.CapturePayment] {
	return func(ctx context.Context, cmd *paymentscommands.CapturePayment) error {
		if cmd == nil {
			return ErrEmptyCommand
		}
		return next.Handle(ctx, domain.CapturePayment{
			OrderID:     cmd.GetOrderId(),
			PaymentID:   cmd.GetPaymentId(),
			AmountCents: cmd.GetAmountCents(),
		})
	}
}
