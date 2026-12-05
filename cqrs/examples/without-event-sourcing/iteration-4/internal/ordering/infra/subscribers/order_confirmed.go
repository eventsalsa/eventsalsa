package subscribers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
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
		var ev domain.OrderConfirmed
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
