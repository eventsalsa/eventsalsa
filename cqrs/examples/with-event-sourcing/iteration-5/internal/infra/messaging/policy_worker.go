package messaging

import (
	"errors"
	"strings"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/commands"
)

// ErrInvalidPolicyEvent indicates an upstream message is missing required routing identity.
var ErrInvalidPolicyEvent = errors.New("messaging: event message missing stream_id")

// FulfillmentPolicyConfig configures Watermill policy execution over relayed Order events.
type FulfillmentPolicyConfig struct {
	Logger          watermill.LoggerAdapter
	EventsTopic     string
	PoisonTopic     string
	DefaultCarrier  string
	MaxRetries      int
	InitialInterval time.Duration
	MaxInterval     time.Duration
}

// NewFulfillmentPolicyRouter subscribes to relayed Order events and triggers RequestOrderFulfillment
// asynchronously with Watermill retries and PoisonQueue routing.
//
// policyBus should enable command.WithPassthroughErrors() alongside an inline rejection-wrapping
// middleware so deterministic domain rejections bypass Watermill retries and land directly on PoisonTopic.
//
//nolint:gocritic // hugeParam: value config simplifies caller literals
func NewFulfillmentPolicyRouter(
	sub message.Subscriber,
	poisonPub message.Publisher,
	policyBus *command.Bus,
	cfg FulfillmentPolicyConfig,
) (*message.Router, error) {
	if sub == nil {
		return nil, errors.New("messaging: subscriber cannot be nil")
	}
	if poisonPub == nil {
		return nil, errors.New("messaging: poison publisher cannot be nil")
	}
	if policyBus == nil {
		return nil, errors.New("messaging: policy command bus cannot be nil")
	}
	if strings.TrimSpace(cfg.EventsTopic) == "" {
		return nil, errors.New("messaging: events topic cannot be blank")
	}
	if strings.TrimSpace(cfg.PoisonTopic) == "" {
		return nil, errors.New("messaging: poison topic cannot be blank")
	}
	if strings.TrimSpace(cfg.DefaultCarrier) == "" {
		return nil, errors.New("messaging: default carrier cannot be blank")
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
		ShouldRetry: func(params middleware.RetryParams) bool {
			return !command.IsRejected(params.Err) && !errors.Is(params.Err, ErrInvalidPolicyEvent)
		},
	}

	router.AddMiddleware(
		poisonMW,
		retryMW.Middleware,
		middleware.Recoverer,
	)

	router.AddConsumerHandler(
		"order_confirmed_fulfillment_policy",
		cfg.EventsTopic,
		sub,
		func(msg *message.Message) error {
			return handleRelayedOrderEvent(msg, policyBus, cfg.DefaultCarrier)
		},
	)

	return router, nil
}

func handleRelayedOrderEvent(msg *message.Message, policyBus *command.Bus, carrier string) error {
	if msg.Metadata.Get(HeaderEventType) != "OrderConfirmed" {
		return nil
	}
	orderID := strings.TrimSpace(msg.Metadata.Get(HeaderStreamID))
	if orderID == "" {
		return ErrInvalidPolicyEvent
	}
	execCtx := ContextWithMessageEventCausation(msg.Context(), msg)
	return policyBus.Dispatch(execCtx, &commands.RequestOrderFulfillment{
		OrderId: orderID,
		Carrier: carrier,
	})
}
