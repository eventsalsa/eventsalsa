package messaging

import (
	"context"
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/components/forwarder"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/persistence"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/subscribers"
)

// Handlers binds Payments' application policy callbacks without exposing transport details.
type Handlers struct {
	OnOrderPlaced func(context.Context, domain.PlacedOrderNotice) error
}

// Config declares Payments' dedicated event topic subscriptions and SQL outbox polling interval.
type Config struct {
	Logger           watermill.LoggerAdapter
	OrderPlacedTopic string
	PollInterval     time.Duration
}

// RegisterRoutes attaches Payments' PostgreSQL outbox forwarder and typed event subscriber onto router.
func RegisterRoutes(
	router *message.Router,
	pool *pgxpool.Pool,
	pub message.Publisher,
	sub message.Subscriber,
	handlers Handlers,
	cfg Config,
) error {
	if router == nil || pool == nil || pub == nil || sub == nil {
		return errors.New("payments messaging: dependencies cannot be nil")
	}
	if cfg.OrderPlacedTopic == "" {
		return errors.New("payments messaging: subscription topics cannot be empty")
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
			HandlerName:    "payments_outbox_forwarder",
			Router:         router,
		},
	); fwdErr != nil {
		return fwdErr
	}

	orderSub, err := subscribers.NewOrderPlacedSubscriber(handlers.OnOrderPlaced)
	if err != nil {
		return err
	}

	router.AddConsumerHandler(
		"payments_order_placed",
		cfg.OrderPlacedTopic,
		sub,
		orderSub,
	)
	return nil
}
