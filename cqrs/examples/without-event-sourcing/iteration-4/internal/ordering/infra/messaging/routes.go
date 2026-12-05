package messaging

import (
	"context"
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/components/forwarder"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/persistence"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/subscribers"
)

// Handlers binds Ordering's application policy callbacks without exposing transport details.
type Handlers struct {
	OnPaymentCaptured func(context.Context, domain.CapturedPayment) error
	OnPaymentDeclined func(context.Context, domain.DeclinedPayment) error
	OnOrderConfirmed  func(context.Context, domain.OrderConfirmed) error
}

// Config declares Ordering's dedicated event topics and SQL outbox polling interval.
type Config struct {
	Logger                    watermill.LoggerAdapter
	PaymentCapturedTopic      string
	PaymentDeclinedTopic      string
	OrderConfirmedDomainTopic string
	PollInterval              time.Duration
}

// RegisterRoutes attaches Ordering's PostgreSQL outbox forwarder and typed event subscribers onto router.
func RegisterRoutes(
	router *message.Router,
	pool *pgxpool.Pool,
	pub message.Publisher,
	sub message.Subscriber,
	handlers Handlers,
	cfg Config,
) error {
	if router == nil || pool == nil || pub == nil || sub == nil {
		return errors.New("ordering messaging: dependencies cannot be nil")
	}
	if cfg.PaymentCapturedTopic == "" || cfg.PaymentDeclinedTopic == "" || cfg.OrderConfirmedDomainTopic == "" {
		return errors.New("ordering messaging: subscription topics cannot be empty")
	}
	if cfg.Logger == nil {
		cfg.Logger = watermill.NopLogger{}
	}

	sqlSub, err := persistence.NewOutboxSubscriber(pool, cfg.PollInterval, cfg.Logger)
	if err != nil {
		return err
	}
	if _, fwdErr := forwarder.NewForwarder(
		sqlSub,
		pub,
		cfg.Logger,
		forwarder.Config{
			ForwarderTopic: persistence.OutboxTopic,
			HandlerName:    "ordering_outbox_forwarder",
			Router:         router,
		},
	); fwdErr != nil {
		return fwdErr
	}

	capturedSub, err := subscribers.NewPaymentCapturedSubscriber(handlers.OnPaymentCaptured)
	if err != nil {
		return err
	}
	declinedSub, err := subscribers.NewPaymentDeclinedSubscriber(handlers.OnPaymentDeclined)
	if err != nil {
		return err
	}
	confirmedSub, err := subscribers.NewOrderConfirmedSubscriber(handlers.OnOrderConfirmed)
	if err != nil {
		return err
	}

	routes := []struct {
		handler message.NoPublishHandlerFunc
		name    string
		topic   string
	}{
		{name: "ordering_payment_captured", topic: cfg.PaymentCapturedTopic, handler: capturedSub},
		{name: "ordering_payment_declined", topic: cfg.PaymentDeclinedTopic, handler: declinedSub},
		{name: "ordering_order_confirmed", topic: cfg.OrderConfirmedDomainTopic, handler: confirmedSub},
	}
	for _, rt := range routes {
		router.AddConsumerHandler(rt.name, rt.topic, sub, rt.handler)
	}
	return nil
}
