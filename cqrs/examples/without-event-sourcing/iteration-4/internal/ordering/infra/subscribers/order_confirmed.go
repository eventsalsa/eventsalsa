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

// NewOrderConfirmedSubscriber decodes internal OrderConfirmed messages and forwards them to handle.
func NewOrderConfirmedSubscriber(
	handle func(context.Context, domain.OrderConfirmed) error,
) (message.NoPublishHandlerFunc, error) {
	if handle == nil {
		return nil, errors.New("ordering subscribers: order confirmed handler cannot be nil")
	}
	return func(msg *message.Message) error {
		var ev domain.OrderConfirmed
		if err := json.Unmarshal(msg.Payload, &ev); err != nil {
			return markPermanent(fmt.Errorf("%w: %w", ErrInvalidEvent, err))
		}
		if strings.TrimSpace(ev.OrderID) == "" {
			return markPermanent(ErrInvalidEvent)
		}

		ctx := contextWithEventObservability(msg.Context(), msg)
		return handle(ctx, ev)
	}, nil
}
