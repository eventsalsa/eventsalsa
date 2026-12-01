package messaging

import (
	"errors"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/messaging"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/acl"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/persistence"
)

// RoutesConfig holds topic names for Payments handlers.
type RoutesConfig struct {
	DomainTopic      string
	IntegrationTopic string
}

// RegisterHandlers mounts Payments' domain-to-integration Protobuf translator onto the shared Router.
func RegisterHandlers(
	router *message.Router,
	sub message.Subscriber,
	pub message.Publisher,
	cfg RoutesConfig,
) error {
	if router == nil || sub == nil || pub == nil {
		return errors.New("payments messaging: dependencies cannot be nil")
	}
	handler, err := messaging.NewIntegrationEventHandler(
		persistence.FromESEvent,
		acl.MarshalPaymentIntegrationEvent,
	)
	if err != nil {
		return err
	}

	router.AddHandler(
		"payments_integration_events",
		cfg.DomainTopic,
		sub,
		cfg.IntegrationTopic,
		pub,
		handler,
	)
	return nil
}
