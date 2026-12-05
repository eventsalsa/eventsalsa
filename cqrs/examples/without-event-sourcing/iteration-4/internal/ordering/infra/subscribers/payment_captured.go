package subscribers

import (
	"context"
	"errors"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/public/events"
)

// NewPaymentCapturedSubscriber decodes PaymentCaptured messages, applies domain.PaymentPolicy,
// and forwards the resulting command to dispatch.
func NewPaymentCapturedSubscriber(
	dispatch func(context.Context, any) error,
) (message.NoPublishHandlerFunc, error) {
	if dispatch == nil {
		return nil, errors.New("ordering subscribers: dispatch function cannot be nil")
	}
	var policy domain.PaymentPolicy
	return func(msg *message.Message) error {
		var ev paymentsevents.PaymentCaptured
		ctx, err := decodeOrderScopedProto(msg, &ev)
		if err != nil {
			return err
		}
		cmd, ok := policy.DecideOnCapture(domain.CapturedPayment{
			PaymentID:   ev.GetPaymentId(),
			OrderID:     ev.GetOrderId(),
			AmountCents: ev.GetAmountCents(),
		})
		if !ok {
			return nil
		}
		return dispatch(ctx, cmd)
	}, nil
}
