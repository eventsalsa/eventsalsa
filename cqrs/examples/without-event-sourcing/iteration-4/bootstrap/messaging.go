package bootstrap

import (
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
			return !command.IsRejected(params.Err) && !isPermanent(params.Err)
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
	pool *pgxpool.Pool,
	pubsub *gochannel.GoChannel,
	orderingCmds *command.Bus,
	paymentsCmds *command.Bus,
	logger watermill.LoggerAdapter,
) error {
	if regErr := orderingmessaging.RegisterRoutes(
		router,
		pool,
		pubsub,
		pubsub,
		orderingCmds,
		orderingmessaging.Config{
			Logger:       logger,
			PollInterval: 25 * time.Millisecond,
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
			Logger:       logger,
			PollInterval: 25 * time.Millisecond,
		},
	)
}

func isPermanent(err error) bool {
	var p interface{ IsPermanent() bool }
	return errors.As(err, &p) && p.IsPermanent()
}
