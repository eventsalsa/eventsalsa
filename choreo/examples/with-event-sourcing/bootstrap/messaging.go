package bootstrap

import (
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/choreo"
	orderingmessaging "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/messaging"
	paymentsmessaging "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/messaging"
	"eventsalsa.dev/cqrs/command"
)

const topicPoison = "eventsalsa.poison"

// NewRouter constructs the shared Watermill Router with poison-queue dead-lettering,
// bounded retries, panic recovery, and optional test-time choreography tracing.
func NewRouter(
	poisonPub message.Publisher,
	logger watermill.LoggerAdapter,
	rec *choreo.Recorder,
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
	if rec != nil {
		router.AddMiddleware(traceRouterMiddleware(rec))
	}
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

func isPermanent(err error) bool {
	var p interface{ IsPermanent() bool }
	return errors.As(err, &p) && p.IsPermanent()
}
