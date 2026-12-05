package messaging

import (
	"errors"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/subscribers"
	paymentsevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/public/events"
)

// RegisterRoutes attaches Ordering's typed Watermill subscribers onto router.
func RegisterRoutes(
	router *message.Router,
	sub message.Subscriber,
	bus *command.Bus,
) error {
	if router == nil || sub == nil || bus == nil {
		return errors.New("ordering messaging: router dependencies cannot be nil")
	}

	capturedSub, err := subscribers.NewPaymentCapturedSubscriber(bus.Dispatch)
	if err != nil {
		return err
	}
	declinedSub, err := subscribers.NewPaymentDeclinedSubscriber(bus.Dispatch)
	if err != nil {
		return err
	}
	confirmedSub, err := subscribers.NewOrderConfirmedSubscriber(bus.Dispatch)
	if err != nil {
		return err
	}

	routes := []struct {
		handler message.NoPublishHandlerFunc
		name    string
		topic   string
	}{
		{name: "ordering_payment_captured", topic: paymentsevents.PaymentCapturedTopic, handler: capturedSub},
		{name: "ordering_payment_declined", topic: paymentsevents.PaymentDeclinedTopic, handler: declinedSub},
		{name: "ordering_order_confirmed", topic: persistence.InternalOrderConfirmedTopic, handler: confirmedSub},
	}
	for _, rt := range routes {
		router.AddConsumerHandler(rt.name, rt.topic, sub, rt.handler)
	}
	return nil
}
