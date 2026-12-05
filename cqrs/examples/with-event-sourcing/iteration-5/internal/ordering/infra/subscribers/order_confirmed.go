package subscribers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
)

// NewOrderConfirmedSubscriber decodes internal OrderConfirmed messages, applies domain.FulfillmentPolicy,
// and forwards the resulting command to dispatch.
func NewOrderConfirmedSubscriber(
	dispatch func(context.Context, any) error,
	defaultCarrier string,
) (message.NoPublishHandlerFunc, error) {
	if dispatch == nil {
		return nil, errors.New("ordering subscribers: dispatch function cannot be nil")
	}
	policy := domain.FulfillmentPolicy{DefaultCarrier: defaultCarrier}
	return func(msg *message.Message) error {
		orderID := strings.TrimSpace(msg.Metadata.Get("aggregate_id"))
		if orderID == "" {
			return markPermanent(ErrInvalidEvent)
		}
		var ev events.OrderConfirmed
		if err := json.Unmarshal(msg.Payload, &ev); err != nil {
			return markPermanent(fmt.Errorf("%w: %w", ErrInvalidEvent, err))
		}
		cmd, ok := policy.PlanFulfillment(domain.OrderConfirmedNotice{
			OrderID:         orderID,
			PaidAmountCents: ev.PaidAmountCents,
		})
		if !ok {
			return nil
		}
		ctx := contextWithEventObservability(msg.Context(), msg)
		return dispatch(ctx, cmd)
	}, nil
}
