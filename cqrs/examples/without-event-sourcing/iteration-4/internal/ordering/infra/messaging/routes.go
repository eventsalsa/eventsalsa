package messaging

import (
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/components/forwarder"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/persistence"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/subscribers"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/public/events"
)

// Config declares Ordering's SQL outbox polling interval, logger, and per-subscriber middlewares.
type Config struct {
	Logger                watermill.LoggerAdapter
	SubscriberMiddlewares []message.HandlerMiddleware
	PollInterval          time.Duration
}

// RegisterRoutes attaches Ordering's PostgreSQL outbox forwarder and event subscribers onto router.
func RegisterRoutes(
	router *message.Router,
	pool *pgxpool.Pool,
	pub message.Publisher,
	sub message.Subscriber,
	bus *command.Bus,
	cfg Config,
) error {
	if router == nil || pool == nil || pub == nil || sub == nil || bus == nil {
		return errors.New("ordering messaging: dependencies cannot be nil")
	}
	logger := cfg.Logger
	if logger == nil {
		logger = watermill.NopLogger{}
	}

	if err := registerOutboxForwarder(router, pool, pub, cfg.PollInterval, logger); err != nil {
		return err
	}
	return registerSubscribers(router, sub, bus, cfg.SubscriberMiddlewares)
}

func registerOutboxForwarder(
	router *message.Router,
	pool *pgxpool.Pool,
	pub message.Publisher,
	pollInterval time.Duration,
	logger watermill.LoggerAdapter,
) error {
	sqlSub, err := persistence.NewOutboxSubscriber(pool, pollInterval, logger)
	if err != nil {
		return err
	}
	_, err = forwarder.NewForwarder(
		sqlSub,
		pub,
		logger,
		forwarder.Config{
			ForwarderTopic: persistence.OutboxTopic,
			HandlerName:    "ordering_outbox_forwarder",
			Router:         router,
		},
	)
	return err
}

func registerSubscribers(
	router *message.Router,
	sub message.Subscriber,
	bus *command.Bus,
	mws []message.HandlerMiddleware,
) error {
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
		{name: "ordering_order_confirmed", topic: InternalOrderConfirmedTopic, handler: confirmedSub},
	}
	for _, rt := range routes {
		h := router.AddConsumerHandler(rt.name, rt.topic, sub, rt.handler)
		if len(mws) > 0 {
			h.AddMiddleware(mws...)
		}
	}
	return nil
}
