package messaging

import (
	"errors"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/messaging"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/acl"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
)

// RoutesConfig holds topic names and carrier defaults for Ordering handlers.
type RoutesConfig struct {
	DomainTopic      string
	IntegrationTopic string
	PaymentsTopic    string
	DefaultCarrier   string
}

// RegisterHandlers mounts Ordering's in-BC reaction, integration publishing ACL, and foreign
// Payments subscription onto the shared Watermill Router.
func RegisterHandlers(
	router *message.Router,
	sub message.Subscriber,
	pub message.Publisher,
	cmdBus *command.Bus,
	cfg RoutesConfig,
) error {
	if router == nil || sub == nil || pub == nil || cmdBus == nil {
		return errors.New("ordering messaging: dependencies cannot be nil")
	}
	integrationHandler, err := messaging.NewIntegrationEventHandler(
		persistence.FromESEvent,
		acl.MarshalOrderIntegrationEvent,
	)
	if err != nil {
		return err
	}
	paymentsHandler, err := messaging.NewCommandDispatchHandler(cmdBus, acl.TranslatePaymentEvent)
	if err != nil {
		return err
	}

	router.AddConsumerHandler(
		"ordering_fulfillment_reaction",
		cfg.DomainTopic,
		sub,
		NewFulfillmentReactionHandler(cmdBus, cfg.DefaultCarrier),
	)
	router.AddHandler(
		"ordering_integration_events",
		cfg.DomainTopic,
		sub,
		cfg.IntegrationTopic,
		pub,
		integrationHandler,
	)
	router.AddConsumerHandler(
		"ordering_payment_events",
		cfg.PaymentsTopic,
		sub,
		paymentsHandler,
	)
	return nil
}
