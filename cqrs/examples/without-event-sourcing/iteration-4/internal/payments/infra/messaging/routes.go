package messaging

import (
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/components/forwarder"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/command"
	orderingevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/public/events"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/persistence"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/subscribers"
)

// Config declares Payments' SQL outbox polling tuning and per-subscriber middlewares.
type Config struct {
	Logger                watermill.LoggerAdapter
	SubscriberMiddlewares []message.HandlerMiddleware
	PollInterval          time.Duration
}

// RegisterRoutes attaches Payments' PostgreSQL outbox forwarder and event subscriber onto router.
func RegisterRoutes(
	router *message.Router,
	pool *pgxpool.Pool,
	pub message.Publisher,
	sub message.Subscriber,
	bus *command.Bus,
	cfg Config,
) error {
	if router == nil || pool == nil || pub == nil || sub == nil || bus == nil {
		return errors.New("payments messaging: dependencies cannot be nil")
	}
	logger := cfg.Logger
	if logger == nil {
		logger = watermill.NopLogger{}
	}

	sqlSub, err := persistence.NewOutboxSubscriber(pool, cfg.PollInterval, logger)
	if err != nil {
		return err
	}
	if _, fwdErr := forwarder.NewForwarder(
		sqlSub,
		pub,
		logger,
		forwarder.Config{
			ForwarderTopic: persistence.OutboxTopic,
			HandlerName:    "payments_outbox_forwarder",
			Router:         router,
		},
	); fwdErr != nil {
		return fwdErr
	}

	orderSub, err := subscribers.NewOrderPlacedSubscriber(bus.Dispatch)
	if err != nil {
		return err
	}

	h := router.AddConsumerHandler(
		"payments_order_placed",
		orderingevents.OrderPlacedTopic,
		sub,
		orderSub,
	)
	if len(cfg.SubscriberMiddlewares) > 0 {
		h.AddMiddleware(cfg.SubscriberMiddlewares...)
	}
	return nil
}
