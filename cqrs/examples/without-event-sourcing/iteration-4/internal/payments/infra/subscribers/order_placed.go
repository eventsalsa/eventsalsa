package subscribers

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	orderingevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/public/events"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
)

// NewOrderPlacedSubscriber decodes OrderPlaced integration events, applies domain.CollectionPolicy,
// and forwards the resulting command to dispatch.
func NewOrderPlacedSubscriber(
	dispatch func(context.Context, any) error,
) (message.NoPublishHandlerFunc, error) {
	if dispatch == nil {
		return nil, errors.New("payments subscribers: dispatch function cannot be nil")
	}
	var policy domain.CollectionPolicy
	return func(msg *message.Message) error {
		var ev orderingevents.OrderPlaced
		if err := proto.Unmarshal(msg.Payload, &ev); err != nil {
			return markPermanent(fmt.Errorf("%w: %w", ErrInvalidEvent, err))
		}
		if strings.TrimSpace(ev.GetOrderId()) == "" {
			return markPermanent(ErrInvalidEvent)
		}

		cmd, ok := policy.OnOrderPlaced(domain.PlacedOrderNotice{
			OrderID:    ev.GetOrderId(),
			CustomerID: ev.GetCustomerId(),
			TotalCents: ev.GetTotalCents(),
		})
		if !ok {
			return nil
		}
		ctx := contextWithEventObservability(msg.Context(), msg)
		return dispatch(ctx, cmd)
	}, nil
}
