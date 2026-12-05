// Package bootstrap wires PostgreSQL pools, schema initialization, module buses, and Watermill routing.
package bootstrap

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/command"
	orderingmessaging "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/messaging"
	orderingpersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/persistence"
	paymentsmessaging "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/messaging"
	paymentspersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/persistence"
	"eventsalsa.dev/cqrs/query"
)

// DefaultDatabaseURL provides the local development PostgreSQL DSN when DATABASE_URL is unset.
//
// #nosec G101 -- local development example default DSN
const DefaultDatabaseURL = "postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" //nolint:gosec // local DSN

// DatabaseURL returns DATABASE_URL from the environment or DefaultDatabaseURL when blank.
func DatabaseURL() string {
	if v := strings.TrimSpace(os.Getenv("DATABASE_URL")); v != "" {
		return v
	}
	return DefaultDatabaseURL
}

// App holds the initialized module buses, Watermill router, and backing database pool.
type App struct {
	OrderingCommands *command.Bus
	OrderingQueries  *query.Bus
	PaymentsCommands *command.Bus
	Router           *message.Router
	pubsub           *gochannel.GoChannel
	pool             *pgxpool.Pool
}

// Close stops the Watermill router, closes pub/sub channels, and releases PostgreSQL connections.
func (a *App) Close() error {
	if a == nil {
		return nil
	}
	var err error
	if a.Router != nil {
		err = errors.Join(err, a.Router.Close())
	}
	if a.pubsub != nil {
		err = errors.Join(err, a.pubsub.Close())
	}
	if a.pool != nil {
		a.pool.Close()
	}
	return err
}

// Open connects to PostgreSQL, ensures both module schemas exist, and composes the application.
func Open(ctx context.Context, dsn string, logger watermill.LoggerAdapter) (*App, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
	}

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if schemaErr := orderingpersistence.EnsureSchema(ctx, pool, logger); schemaErr != nil {
		pool.Close()
		return nil, schemaErr
	}
	if schemaErr := paymentspersistence.EnsureSchema(ctx, pool, logger); schemaErr != nil {
		pool.Close()
		return nil, schemaErr
	}

	app, err := compose(pool, logger)
	if err != nil {
		pool.Close()
		return nil, err
	}
	return app, nil
}

func compose(pool *pgxpool.Pool, logger watermill.LoggerAdapter) (*App, error) {
	orderRepo, err := orderingpersistence.NewOrderRepository(pool, logger)
	if err != nil {
		return nil, err
	}
	orderingCmds, err := newOrderingCommandBus(orderRepo)
	if err != nil {
		return nil, err
	}
	orderingQs, err := newOrderingQueryBus(pool)
	if err != nil {
		return nil, err
	}

	paymentRepo, err := paymentspersistence.NewPaymentRepository(pool, logger)
	if err != nil {
		return nil, err
	}
	paymentsCmds, err := newPaymentsCommandBus(paymentRepo)
	if err != nil {
		return nil, err
	}

	pubsub := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 64,
		PreserveContext:     false,
	}, logger)

	router, err := NewRouter(pubsub, logger)
	if err != nil {
		return nil, errors.Join(err, pubsub.Close())
	}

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
		return nil, errors.Join(regErr, router.Close(), pubsub.Close())
	}

	if regErr := paymentsmessaging.RegisterRoutes(
		router,
		pool,
		pubsub,
		pubsub,
		paymentsCmds,
		paymentsmessaging.Config{
			Logger:       logger,
			PollInterval: 25 * time.Millisecond,
		},
	); regErr != nil {
		return nil, errors.Join(regErr, router.Close(), pubsub.Close())
	}

	return &App{
		OrderingCommands: orderingCmds,
		OrderingQueries:  orderingQs,
		PaymentsCommands: paymentsCmds,
		Router:           router,
		pubsub:           pubsub,
		pool:             pool,
	}, nil
}
