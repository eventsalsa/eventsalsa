package bootstrap

import (
	"context"
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/cqrs/command"
	orderingmessaging "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/messaging"
	paymentsmessaging "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/messaging"
)

const topicPoison = "eventsalsa.poison"

// NewRouter constructs the shared Watermill Router with poison-queue dead-lettering,
// bounded retries, and panic recovery.
func NewRouter(poisonPub message.Publisher, logger watermill.LoggerAdapter) (*message.Router, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
	}
	router, err := message.NewRouter(message.RouterConfig{}, logger)
	if err != nil {
		return nil, err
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

	router.AddMiddleware(
		poisonMW,
		retryMW.Middleware,
		middleware.Recoverer,
	)
	return router, nil
}

func registerMessagingRoutes(
	router *message.Router,
	pubsub *gochannel.GoChannel,
	orderingCmds *command.Bus,
	paymentsCmds *command.Bus,
) error {
	if regErr := orderingmessaging.RegisterRoutes(router, pubsub, orderingCmds); regErr != nil {
		return regErr
	}
	return paymentsmessaging.RegisterRoutes(router, pubsub, paymentsCmds)
}

func shouldRetrySubscriberError(err error) bool {
	return !errors.Is(err, context.Canceled) &&
		!errors.Is(err, context.DeadlineExceeded) &&
		!command.IsRejected(err) &&
		!isPermanent(err)
}

func isPermanent(err error) bool {
	var p interface{ IsPermanent() bool }
	return errors.As(err, &p) && p.IsPermanent()
}
