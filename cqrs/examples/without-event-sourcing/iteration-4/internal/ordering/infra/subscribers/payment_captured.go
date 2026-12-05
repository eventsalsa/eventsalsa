package subscribers

import (
	"context"
	"errors"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/public/events"
)

// NewPaymentCapturedSubscriber decodes PaymentCaptured messages from the payment captured topic
// and forwards domain facts directly to handle.
func NewPaymentCapturedSubscriber(
	handle func(context.Context, domain.CapturedPayment) error,
) (message.NoPublishHandlerFunc, error) {
	if handle == nil {
		return nil, errors.New("ordering subscribers: payment captured handler cannot be nil")
	}
	return func(msg *message.Message) error {
		var ev paymentsevents.PaymentCaptured
		ctx, err := decodeOrderScopedProto(msg, &ev)
		if err != nil {
			return err
		}
		return handle(ctx, domain.CapturedPayment{
			PaymentID:   ev.GetPaymentId(),
			OrderID:     ev.GetOrderId(),
			AmountCents: ev.GetAmountCents(),
		})
	}, nil
}
