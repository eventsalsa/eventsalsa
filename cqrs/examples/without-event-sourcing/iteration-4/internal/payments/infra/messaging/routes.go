package messaging

import (
	"errors"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/acl"
)

// RegisterHandlers mounts Payments' OrderPlaced subscription onto the shared Watermill router.
func RegisterHandlers(
	router *message.Router,
	sub message.Subscriber,
	cmdBus *command.Bus,
) error {
	if router == nil || sub == nil || cmdBus == nil {
		return errors.New("payments messaging: dependencies cannot be nil")
	}
	orderHandler, err := messaging.NewCommandDispatchHandler(cmdBus, acl.TranslateOrderEvent)
	if err != nil {
		return err
	}
	router.AddConsumerHandler(
		"payments_order_events",
		messaging.TopicOrderingEvents,
		sub,
		orderHandler,
	)
	return nil
}
