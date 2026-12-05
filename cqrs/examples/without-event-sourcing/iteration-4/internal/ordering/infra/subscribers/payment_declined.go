package subscribers

import (
	"context"
	"errors"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/public/events"
)

// NewPaymentDeclinedSubscriber decodes PaymentDeclined messages, applies domain.PaymentPolicy,
// and forwards the resulting command to dispatch.
func NewPaymentDeclinedSubscriber(
	dispatch func(context.Context, any) error,
) (message.NoPublishHandlerFunc, error) {
	if dispatch == nil {
		return nil, errors.New("ordering subscribers: dispatch function cannot be nil")
	}
	var policy domain.PaymentPolicy
	return func(msg *message.Message) error {
		var ev paymentsevents.PaymentDeclined
		ctx, err := decodeOrderScopedProto(msg, &ev)
		if err != nil {
			return err
		}
		cmd := policy.DecideOnDecline(domain.DeclinedPayment{
			PaymentID: ev.GetPaymentId(),
			OrderID:   ev.GetOrderId(),
			Reason:    ev.GetReason(),
		})
		return dispatch(ctx, cmd)
	}, nil
}
