package messaging

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/commands"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/acl"
)

// Async command topics and poison queue topic handled by the Order worker router.
const (
	TopicPlaceOrder   = "commands.orders.place"
	TopicCancelOrder  = "commands.orders.cancel"
	TopicOrdersPoison = "commands.orders.poison"
)

// ErrPermanentUnmarshal indicates a corrupt payload that should go straight to PoisonQueue.
var ErrPermanentUnmarshal = errors.New("messaging: corrupt protobuf command payload")

// IsPermanentUnmarshal reports whether err indicates an unrecoverable payload decode failure.
func IsPermanentUnmarshal(err error) bool {
	return errors.Is(err, ErrPermanentUnmarshal)
}

// CommandPublisher dispatches public Protobuf commands asynchronously onto Watermill topics.
type CommandPublisher struct {
	pub message.Publisher
}

// NewCommandPublisher constructs an async Watermill publisher for Order commands.
func NewCommandPublisher(pub message.Publisher) (*CommandPublisher, error) {
	if pub == nil {
		return nil, errors.New("messaging: publisher cannot be nil")
	}
	return &CommandPublisher{pub: pub}, nil
}

// PlaceOrder publishes a PlaceOrder command onto TopicPlaceOrder without waiting on domain rules.
func (p *CommandPublisher) PlaceOrder(ctx context.Context, cmd *commands.PlaceOrder) error {
	if cmd == nil {
		return acl.ErrEmptyCommand
	}
	msg, err := CommandToMessage(ctx, TopicPlaceOrder, cmd, cmd.GetOrderId())
	if err != nil {
		return err
	}
	return p.pub.Publish(TopicPlaceOrder, msg)
}

// CancelOrder publishes a CancelOrder command onto TopicCancelOrder without waiting on domain rules.
func (p *CommandPublisher) CancelOrder(ctx context.Context, cmd *commands.CancelOrder) error {
	if cmd == nil {
		return acl.ErrEmptyCommand
	}
	msg, err := CommandToMessage(ctx, TopicCancelOrder, cmd, cmd.GetOrderId())
	if err != nil {
		return err
	}
	return p.pub.Publish(TopicCancelOrder, msg)
}

// WorkerConfig configures Watermill router retry and poison-queue handling around command.Bus.
type WorkerConfig struct {
	Logger          watermill.LoggerAdapter
	MaxRetries      int
	InitialInterval time.Duration
	MaxInterval     time.Duration
}

// NewCommandWorkerRouter wires Watermill subscriptions into workerBus with poison-queue routing.
//
// workerBus must be configured with command.WithPassthroughErrors() so domain rejections marked
// via command.Reject reach ShouldRetry (skipping backoff retries) and PoisonQueueWithFilter.
func NewCommandWorkerRouter(
	sub message.Subscriber,
	poisonPub message.Publisher,
	workerBus *command.Bus,
	cfg WorkerConfig,
) (*message.Router, error) {
	if sub == nil {
		return nil, errors.New("messaging: subscriber cannot be nil")
	}
	if poisonPub == nil {
		return nil, errors.New("messaging: poison publisher cannot be nil")
	}
	if workerBus == nil {
		return nil, errors.New("messaging: command bus cannot be nil")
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
		ShouldRetry: func(params middleware.RetryParams) bool {
			return !command.IsRejected(params.Err) &&
				!errors.Is(params.Err, acl.ErrEmptyCommand) &&
				!IsPermanentUnmarshal(params.Err)
		},
	}

	router.AddMiddleware(
		poisonMW,
		retryMW.Middleware,
		middleware.Recoverer,
	)

	router.AddConsumerHandler(
		"place_order_worker",
		TopicPlaceOrder,
		sub,
		makeCommandHandler(workerBus, func() *commands.PlaceOrder { return &commands.PlaceOrder{} }),
	)
	router.AddConsumerHandler(
		"cancel_order_worker",
		TopicCancelOrder,
		sub,
		makeCommandHandler(workerBus, func() *commands.CancelOrder { return &commands.CancelOrder{} }),
	)

	return router, nil
}

func makeCommandHandler[M proto.Message](
	workerBus *command.Bus,
	newMsg func() M,
) message.NoPublishHandlerFunc {
	return func(msg *message.Message) error {
		instance := newMsg()
		if err := proto.Unmarshal(msg.Payload, instance); err != nil {
			return fmt.Errorf("%w: %w", ErrPermanentUnmarshal, err)
		}
		execCtx := ContextWithMessageObservability(msg.Context(), msg)
		return workerBus.Dispatch(execCtx, instance)
	}
}
