// Package bootstrap composes the event-sourced module adapters, projections, buses, consumers,
// HTTP router, and Watermill router.
package bootstrap

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"

	orderingpersistence "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/persistence"
	orderingprojections "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/projections"
	orderingreactors "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/reactors"
	paymentspersistence "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/persistence"
	paymentsreactors "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/reactors"
	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/query"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
	storepostgres "eventsalsa.dev/store/postgres"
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

// App holds the initialized module buses, HTTP edge, consumer daemons, Watermill router, and pool.
type App struct {
	OrderingCommands *command.Bus
	OrderingQueries  *query.Bus
	PaymentsCommands *command.Bus
	HTTPHandler      http.Handler
	Router           *message.Router
	OrderingDaemon   *consumer.Daemon
	PaymentsDaemon   *consumer.Daemon
	pubsub           *gochannel.GoChannel
	pool             *pgxpool.Pool
}

// Close stops consumer daemons, closes the Watermill router and pub/sub, and releases pool connections.
func (a *App) Close() error {
	if a == nil {
		return nil
	}
	if a.OrderingDaemon != nil {
		a.OrderingDaemon.Stop()
	}
	if a.PaymentsDaemon != nil {
		a.PaymentsDaemon.Stop()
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

// OpenPool connects to PostgreSQL and ensures both ordering and payments schemas exist.
func OpenPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if schemaErr := orderingpersistence.EnsureSchema(ctx, pool); schemaErr != nil {
		pool.Close()
		return nil, schemaErr
	}
	if schemaErr := paymentspersistence.EnsureSchema(ctx, pool); schemaErr != nil {
		pool.Close()
		return nil, schemaErr
	}
	return pool, nil
}

// NewPubSub constructs the in-memory Watermill pub/sub bus shared by event relays and subscribers.
func NewPubSub(logger watermill.LoggerAdapter) *gochannel.GoChannel {
	if logger == nil {
		logger = watermill.NopLogger{}
	}
	return gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 64,
		PreserveContext:     false,
	}, logger)
}

// Open connects to PostgreSQL, ensures module schemas exist, and composes the application.
func Open(ctx context.Context, dsn string, logger watermill.LoggerAdapter) (*App, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
	}

	pool, err := OpenPool(ctx, dsn)
	if err != nil {
		return nil, err
	}

	app, err := compose(pool, logger)
	if err != nil {
		pool.Close()
		return nil, err
	}
	return app, nil
}

func compose(pool *pgxpool.Pool, logger watermill.LoggerAdapter) (*App, error) {
	orderingStore := storepostgres.NewStore(orderingpersistence.NewStoreConfig())
	orderingSnaps := snapshotpostgres.NewStore(snapshotpostgres.NewStoreConfig(
		snapshotpostgres.WithSnapshotsTable(orderingpersistence.SnapshotsTable),
	))
	orderAdapter, err := orderingpersistence.NewOrderAdapter(
		pool,
		orderingStore,
		orderingSnaps,
		&orderingprojections.OrderSummaryProjection{},
	)
	if err != nil {
		return nil, err
	}

	orderingCmds, err := NewOrderingCommandBus(orderAdapter)
	if err != nil {
		return nil, err
	}
	orderingQs, err := NewOrderingQueryBus(pool)
	if err != nil {
		return nil, err
	}

	paymentsStore := storepostgres.NewStore(paymentspersistence.NewStoreConfig())
	paymentAdapter, err := paymentspersistence.NewPaymentAdapter(pool, paymentsStore)
	if err != nil {
		return nil, err
	}
	paymentsCmds, err := NewPaymentsCommandBus(paymentAdapter)
	if err != nil {
		return nil, err
	}

	pubsub := NewPubSub(logger)
	router, err := NewRouter(pubsub, logger)
	if err != nil {
		return nil, errors.Join(err, pubsub.Close())
	}

	if regErr := RegisterMessagingRoutes(router, pubsub, orderingCmds, paymentsCmds); regErr != nil {
		return nil, errors.Join(regErr, router.Close(), pubsub.Close())
	}

	orderingRelay, err := orderingreactors.NewEventRelay(pubsub)
	if err != nil {
		return nil, errors.Join(err, router.Close(), pubsub.Close())
	}
	orderingDaemon, err := NewOrderingConsumerDaemon(
		pool,
		orderingStore,
		orderingRelay,
		orderingreactors.NewPoisonHandler(pubsub, TopicPoison),
	)
	if err != nil {
		return nil, errors.Join(err, router.Close(), pubsub.Close())
	}

	paymentsRelay, err := paymentsreactors.NewEventRelay(pubsub)
	if err != nil {
		return nil, errors.Join(err, router.Close(), pubsub.Close())
	}
	paymentsDaemon, err := NewPaymentsConsumerDaemon(
		pool,
		paymentsStore,
		paymentsRelay,
		paymentsreactors.NewPoisonHandler(pubsub, TopicPoison),
	)
	if err != nil {
		return nil, errors.Join(err, router.Close(), pubsub.Close())
	}

	return &App{
		OrderingCommands: orderingCmds,
		OrderingQueries:  orderingQs,
		PaymentsCommands: paymentsCmds,
		HTTPHandler:      NewHTTPHandler(orderingCmds, orderingQs),
		Router:           router,
		OrderingDaemon:   orderingDaemon,
		PaymentsDaemon:   paymentsDaemon,
		pubsub:           pubsub,
		pool:             pool,
	}, nil
}
