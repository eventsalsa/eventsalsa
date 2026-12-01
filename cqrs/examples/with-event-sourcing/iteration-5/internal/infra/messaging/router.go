package messaging

import (
	"errors"
	"strings"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/acl"
)

// RouterConfig configures the single shared Watermill Router for the Orders bounded context.
type RouterConfig struct {
	Logger           watermill.LoggerAdapter
	DomainTopic      string
	IntegrationTopic string
	PaymentsTopic    string
	PoisonTopic      string
	DefaultCarrier   string
	MaxRetries       int
	InitialInterval  time.Duration
	MaxInterval      time.Duration
}

// NewRouter builds ONE shared Watermill Router with unified Recoverer, Retry, and PoisonQueue
// middlewares hosting in-BC reactions, outbound integration publishing, and inbound integration ACLs.
//
//nolint:gocritic // hugeParam: value config simplifies caller literals
func NewRouter(
	sub message.Subscriber,
	pub message.Publisher,
	cmdBus *command.Bus,
	cfg RouterConfig,
) (*message.Router, error) {
	if sub == nil || pub == nil || cmdBus == nil {
		return nil, errors.New("messaging: router dependencies cannot be nil")
	}
	if strings.TrimSpace(cfg.DefaultCarrier) == "" {
		return nil, errors.New("messaging: default carrier cannot be blank")
	}
	normalizeRouterConfig(&cfg)

	router, err := message.NewRouter(message.RouterConfig{}, cfg.Logger)
	if err != nil {
		return nil, err
	}

	poisonMW, err := middleware.PoisonQueueWithFilter(
		pub,
		cfg.PoisonTopic,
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
		"order_fulfillment_reaction",
		cfg.DomainTopic,
		sub,
		NewFulfillmentReactionHandler(cmdBus, cfg.DefaultCarrier),
	)
	router.AddHandler(
		"order_outbound_integration",
		cfg.DomainTopic,
		sub,
		cfg.IntegrationTopic,
		pub,
		NewOutboundIntegrationHandler(),
	)
	router.AddConsumerHandler(
		"payments_captured_inbound",
		cfg.PaymentsTopic,
		sub,
		NewPaymentsInboundHandler(cmdBus),
	)

	return router, nil
}

func normalizeRouterConfig(cfg *RouterConfig) {
	if cfg.Logger == nil {
		cfg.Logger = watermill.NopLogger{}
	}
	if strings.TrimSpace(cfg.DomainTopic) == "" {
		cfg.DomainTopic = TopicDomainEvents
	}
	if strings.TrimSpace(cfg.IntegrationTopic) == "" {
		cfg.IntegrationTopic = TopicIntegrationEvents
	}
	if strings.TrimSpace(cfg.PaymentsTopic) == "" {
		cfg.PaymentsTopic = TopicPaymentsInbound
	}
	if strings.TrimSpace(cfg.PoisonTopic) == "" {
		cfg.PoisonTopic = TopicOrdersPoison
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
}

func shouldRetryError(params middleware.RetryParams) bool {
	return !command.IsRejected(params.Err) &&
		!errors.Is(params.Err, acl.ErrInvalidIntegrationEvent) &&
		!errors.Is(params.Err, ErrPermanentDecode) &&
		!errors.Is(params.Err, ErrMissingStreamID)
}
