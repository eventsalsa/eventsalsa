package subscribers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain/events/v1"
)

// NewOrderConfirmedSubscriber decodes internal OrderConfirmed messages, applies domain.FulfillmentPolicy,
// and forwards the resulting command to dispatch.
func NewOrderConfirmedSubscriber(
	dispatch func(context.Context, any) error,
) (message.NoPublishHandlerFunc, error) {
	if dispatch == nil {
		return nil, errors.New("ordering subscribers: dispatch function cannot be nil")
	}
	var policy domain.FulfillmentPolicy
	return func(msg *message.Message) error {
		var ev eventsv1.OrderConfirmed
		if err := json.Unmarshal(msg.Payload, &ev); err != nil {
			return markPermanent(fmt.Errorf("%w: %w", ErrInvalidEvent, err))
		}
		if strings.TrimSpace(ev.OrderID) == "" {
			return markPermanent(ErrInvalidEvent)
		}
		cmd, ok := policy.PlanFulfillment(ev)
		if !ok {
			return nil
		}
		ctx := contextWithEventObservability(msg.Context(), msg)
		return dispatch(ctx, cmd)
	}, nil
}
