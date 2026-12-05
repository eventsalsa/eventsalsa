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

// NewOrderPlacedSubscriber decodes OrderPlaced integration events from the order placed topic
// and forwards translated order facts directly to handle.
func NewOrderPlacedSubscriber(
	handle func(context.Context, domain.PlacedOrderNotice) error,
) (message.NoPublishHandlerFunc, error) {
	if handle == nil {
		return nil, errors.New("payments subscribers: order placed handler cannot be nil")
	}
	return func(msg *message.Message) error {
		var ev orderingevents.OrderPlaced
		if err := proto.Unmarshal(msg.Payload, &ev); err != nil {
			return markPermanent(fmt.Errorf("%w: %w", ErrInvalidEvent, err))
		}
		if strings.TrimSpace(ev.GetOrderId()) == "" {
			return markPermanent(ErrInvalidEvent)
		}

		ctx := contextWithEventObservability(msg.Context(), msg)
		return handle(ctx, domain.PlacedOrderNotice{
			OrderID:    ev.GetOrderId(),
			CustomerID: ev.GetCustomerId(),
			TotalCents: ev.GetTotalCents(),
		})
	}, nil
}
