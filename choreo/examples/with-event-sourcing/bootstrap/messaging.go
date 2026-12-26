package bootstrap

import (
	"context"
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"

	orderingmessaging "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/messaging"
	paymentsmessaging "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/messaging"
	"eventsalsa.dev/cqrs/command"
)

// TopicPoison receives messages after permanent or exhausted handler failures.
const TopicPoison = "eventsalsa.poison"

// NewRouter constructs the shared Watermill Router with poison-queue dead-lettering,
// bounded retries, and panic recovery.
func NewRouter(
	poisonPub message.Publisher,
	logger watermill.LoggerAdapter,
) (*message.Router, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
	}
	router, err := message.NewRouter(message.RouterConfig{}, logger)
	if err != nil {
		return nil, err
	}

	poisonMW, err := middleware.PoisonQueueWithFilter(
		poisonPub,
		TopicPoison,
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
			return !errors.Is(params.Err, context.Canceled) &&
				!errors.Is(params.Err, context.DeadlineExceeded) &&
				!command.IsRejected(params.Err) &&
				!isPermanent(params.Err)
		},
	}

	router.AddMiddleware(
		poisonMW,
		retryMW.Middleware,
		middleware.Recoverer,
	)
	return router, nil
}

// RegisterMessagingRoutes attaches ordering and payments message routes to router.
func RegisterMessagingRoutes(
	router *message.Router,
	sub message.Subscriber,
	orderingCmds *command.Bus,
	paymentsCmds *command.Bus,
) error {
	if regErr := orderingmessaging.RegisterRoutes(router, sub, orderingCmds); regErr != nil {
		return regErr
	}
	return paymentsmessaging.RegisterRoutes(router, sub, paymentsCmds)
}

func isPermanent(err error) bool {
	var p interface{ IsPermanent() bool }
	return errors.As(err, &p) && p.IsPermanent()
}
