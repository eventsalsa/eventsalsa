package messaging

import (
	"errors"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/acl"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/queries"
)

// RegisterHandlers mounts Ordering's async domain projection and payment-event ACL routes
// onto the shared Watermill router.
func RegisterHandlers(
	router *message.Router,
	sub message.Subscriber,
	cmdBus *command.Bus,
	projector *queries.SummaryProjector,
) error {
	if router == nil || sub == nil || cmdBus == nil || projector == nil {
		return errors.New("ordering messaging: dependencies cannot be nil")
	}

	paymentHandler, err := messaging.NewCommandDispatchHandler(cmdBus, acl.TranslatePaymentEvent)
	if err != nil {
		return err
	}

	router.AddConsumerHandler(
		"ordering_summary_projection",
		messaging.TopicOrderingDomainEvents,
		sub,
		func(msg *message.Message) error {
			return projector.Apply(msg.Metadata.Get(messaging.HeaderEventType), msg.Payload)
		},
	)
	router.AddConsumerHandler(
		"ordering_payment_events",
		messaging.TopicPaymentsEvents,
		sub,
		paymentHandler,
	)
	return nil
}
