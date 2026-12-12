package messaging

import (
	"errors"

	"github.com/ThreeDotsLabs/watermill/message"

	orderingevents "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/events"
	"eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/subscribers"
	"eventsalsa.dev/cqrs/command"
)

// RegisterRoutes attaches Payments' typed Watermill subscriber onto router.
func RegisterRoutes(router *message.Router, sub message.Subscriber, bus *command.Bus) error {
	if router == nil || sub == nil || bus == nil {
		return errors.New("payments messaging: router dependencies cannot be nil")
	}

	orderSub, err := subscribers.NewOrderPlacedSubscriber(bus.Dispatch)
	if err != nil {
		return err
	}

	router.AddConsumerHandler(
		"payments_order_placed",
		orderingevents.OrderPlacedTopic,
		sub,
		orderSub,
	)
	return nil
}
