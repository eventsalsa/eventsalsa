package bootstrap

import (
	"context"
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"

	"eventsalsa.dev/cqrs/command"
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

func isPermanent(err error) bool {
	var p interface{ IsPermanent() bool }
	return errors.As(err, &p) && p.IsPermanent()
}

func rejectionClassifierMiddleware(classify func(error) error) command.Middleware {
	return func(next command.UntypedFunc) command.UntypedFunc {
		return func(ctx context.Context, cmd any) error {
			err := next(ctx, cmd)
			if err == nil {
				return nil
			}
			if mapped := classify(err); mapped != nil {
				return mapped
			}
			return err
		}
	}
}
