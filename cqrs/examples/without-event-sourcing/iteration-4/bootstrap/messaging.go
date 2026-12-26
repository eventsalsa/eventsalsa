package bootstrap

import (
	"context"
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/command"
	orderingmessaging "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/messaging"
	paymentsmessaging "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/messaging"
)

const topicPoison = "eventsalsa.poison"

// NewRouter constructs the shared Watermill Router without global poison or retry middlewares
// so SQL outbox forwarders never have outer envelopes stripped or silently acked on failure.
// Subscriber handlers attach SubscriberMiddlewares explicitly via handler.AddMiddleware.
func NewRouter(logger watermill.LoggerAdapter) (*message.Router, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
	}
	return message.NewRouter(message.RouterConfig{}, logger)
}

// SubscriberMiddlewares returns the per-handler middleware chain (poison queue -> bounded retry -> recoverer)
// for inbound event subscribers, exempting cancellations, deadlines, rejections, and permanent errors from retry.
func SubscriberMiddlewares(poisonPub message.Publisher, logger watermill.LoggerAdapter) ([]message.HandlerMiddleware, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
	}
	poisonMW, err := middleware.PoisonQueueWithFilter(
		poisonPub,
		topicPoison,
		func(err error) bool { return err != nil },
	)
	if err != nil {
		return nil, err
	}

	retryMW := middleware.Retry{
		MaxRetries:      2,
		InitialInterval: 5 * time.Millisecond,
		MaxInterval:     25 * time.Millisecond,
		Multiplier:      2.0,
		Logger:          logger,
		ShouldRetry: func(params middleware.RetryParams) bool {
			return shouldRetrySubscriberError(params.Err)
		},
	}

	return []message.HandlerMiddleware{
		poisonMW,
		retryMW.Middleware,
		middleware.Recoverer,
	}, nil
}

func shouldRetrySubscriberError(err error) bool {
	return !errors.Is(err, context.Canceled) &&
		!errors.Is(err, context.DeadlineExceeded) &&
		!command.IsRejected(err) &&
		!isPermanent(err)
}

func registerMessagingRoutes(
	router *message.Router,
	pool *pgxpool.Pool,
	pubsub *gochannel.GoChannel,
	orderingCmds *command.Bus,
	paymentsCmds *command.Bus,
	subMWs []message.HandlerMiddleware,
	logger watermill.LoggerAdapter,
) error {
	if regErr := orderingmessaging.RegisterRoutes(
		router,
		pool,
		pubsub,
		pubsub,
		orderingCmds,
		orderingmessaging.Config{
			Logger:                logger,
			PollInterval:          25 * time.Millisecond,
			SubscriberMiddlewares: subMWs,
		},
	); regErr != nil {
		return regErr
	}

	return paymentsmessaging.RegisterRoutes(
		router,
		pool,
		pubsub,
		pubsub,
		paymentsCmds,
		paymentsmessaging.Config{
			Logger:                logger,
			PollInterval:          25 * time.Millisecond,
			SubscriberMiddlewares: subMWs,
		},
	)
}

func isPermanent(err error) bool {
	var p interface{ IsPermanent() bool }
	return errors.As(err, &p) && p.IsPermanent()
}
