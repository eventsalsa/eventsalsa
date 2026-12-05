package messaging

import (
	"errors"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/command"
	orderingevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/public/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/subscribers"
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
