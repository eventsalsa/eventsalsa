package messaging

import (
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/acl"
)

// RouterConfig configures the shared Watermill Router, middlewares, and topic handlers.
type RouterConfig struct {
	Logger          watermill.LoggerAdapter
	MaxRetries      int
	InitialInterval time.Duration
	MaxInterval     time.Duration
}

// NewRouter builds ONE shared Watermill Router hosting both in-BC async domain event
// consumption and inbound integration event handlers behind unified Retry & Poison middlewares.
func NewRouter(
	sub message.Subscriber,
	poisonPub message.Publisher,
	cmdBus *command.Bus,
	auditStore *DomainAuditStore,
	cfg RouterConfig,
) (*message.Router, error) {
	if sub == nil || poisonPub == nil || cmdBus == nil || auditStore == nil {
		return nil, errors.New("messaging: router dependencies cannot be nil")
	}
	if cfg.Logger == nil {
		cfg.Logger = watermill.NopLogger{}
	}
	if cfg.MaxRetries <= 0 {
		cfg.MaxRetries = 2
	}
	if cfg.InitialInterval <= 0 {
		cfg.InitialInterval = 5 * time.Millisecond
	}
	if cfg.MaxInterval <= 0 {
		cfg.MaxInterval = 25 * time.Millisecond
	}

	router, err := message.NewRouter(message.RouterConfig{}, cfg.Logger)
	if err != nil {
		return nil, err
	}

	poisonMW, err := middleware.PoisonQueueWithFilter(
		poisonPub,
		TopicOrdersPoison,
		func(err error) bool { return err != nil },
	)
	if err != nil {
		return nil, err
	}

	retryMW := middleware.Retry{
		MaxRetries:      cfg.MaxRetries,
		InitialInterval: cfg.InitialInterval,
		MaxInterval:     cfg.MaxInterval,
		Multiplier:      2.0,
		Logger:          cfg.Logger,
		ShouldRetry:     shouldRetryError,
	}

	router.AddMiddleware(
		poisonMW,
		retryMW.Middleware,
		middleware.Recoverer,
	)

	router.AddConsumerHandler(
		"orders_domain_audit",
		TopicDomainEvents,
		sub,
		auditStore.Handle,
	)
	router.AddConsumerHandler(
		"payments_failed_inbound",
		TopicPaymentsInbound,
		sub,
		NewPaymentsInboundHandler(cmdBus),
	)

	return router, nil
}

func shouldRetryError(params middleware.RetryParams) bool {
	return !command.IsRejected(params.Err) &&
		!errors.Is(params.Err, acl.ErrInvalidIntegrationEvent) &&
		!errors.Is(params.Err, ErrPermanentDecode)
}
