package subscribers

import (
	"context"
	"errors"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/public/events"
)

// NewPaymentDeclinedSubscriber decodes PaymentDeclined messages from the payment declined topic
// and forwards domain facts directly to handle.
func NewPaymentDeclinedSubscriber(
	handle func(context.Context, domain.DeclinedPayment) error,
) (message.NoPublishHandlerFunc, error) {
	if handle == nil {
		return nil, errors.New("ordering subscribers: payment declined handler cannot be nil")
	}
	return func(msg *message.Message) error {
		var ev paymentsevents.PaymentDeclined
		ctx, err := decodeOrderScopedProto(msg, &ev)
		if err != nil {
			return err
		}
		return handle(ctx, domain.DeclinedPayment{
			PaymentID: ev.GetPaymentId(),
			OrderID:   ev.GetOrderId(),
			Reason:    ev.GetReason(),
		})
	}, nil
}
