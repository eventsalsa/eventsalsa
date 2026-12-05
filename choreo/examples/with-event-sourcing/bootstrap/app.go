// Package bootstrap composes the event-sourced module adapters, projections, buses, consumers,
// HTTP router, and Watermill router with optional test-time eventsalsa/choreo tracing.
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
	paymentspersistence "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/persistence"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/query"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
	"eventsalsa.dev/store"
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

// Open connects to PostgreSQL, ensures module schemas exist, and composes the application.
func Open(ctx context.Context, dsn string, logger watermill.LoggerAdapter, opts ...Option) (*App, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
	}
	var cfg openConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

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

	app, err := compose(pool, logger, cfg)
	if err != nil {
		pool.Close()
		return nil, err
	}
	return app, nil
}

func compose(pool *pgxpool.Pool, logger watermill.LoggerAdapter, cfg openConfig) (*App, error) {
	rec := cfg.recorder

	orderingRawStore := storepostgres.NewStore(orderingpersistence.NewStoreConfig())
	var orderingEventStore store.EventStore = orderingRawStore
	if rec != nil {
		orderingEventStore = trace.WrapEventStore(rec, "ordering", orderingRawStore)
	}
	orderingSnaps := snapshotpostgres.NewStore(snapshotpostgres.NewStoreConfig(
		snapshotpostgres.WithSnapshotsTable(orderingpersistence.SnapshotsTable),
	))
	orderSummaryProj := trace.WrapInlineProjection(
		rec,
		"ordering",
		"ordering.order_summaries",
		&orderingprojections.OrderSummaryProjection{},
	)
	orderAdapter, err := orderingpersistence.NewOrderAdapter(
		pool,
		orderingEventStore,
		orderingSnaps,
		orderSummaryProj,
	)
	if err != nil {
		return nil, err
	}

	orderingCmds, err := newOrderingCommandBus(orderAdapter, rec)
	if err != nil {
		return nil, err
	}
	orderingQs, err := newOrderingQueryBus(pool)
	if err != nil {
		return nil, err
	}

	paymentsRawStore := storepostgres.NewStore(paymentspersistence.NewStoreConfig())
	var paymentsEventStore store.EventStore = paymentsRawStore
	if rec != nil {
		paymentsEventStore = trace.WrapEventStore(rec, "payments", paymentsRawStore)
	}
	paymentAdapter, err := paymentspersistence.NewPaymentAdapter(pool, paymentsEventStore)
	if err != nil {
		return nil, err
	}
	paymentsCmds, err := newPaymentsCommandBus(paymentAdapter, rec)
	if err != nil {
		return nil, err
	}

	pubsub := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 64,
		PreserveContext:     false,
	}, logger)

	router, err := NewRouter(pubsub, logger, rec)
	if err != nil {
		return nil, errors.Join(err, pubsub.Close())
	}

	if regErr := registerMessagingRoutes(router, pubsub, orderingCmds, paymentsCmds); regErr != nil {
		return nil, errors.Join(regErr, router.Close(), pubsub.Close())
	}

	orderingDaemon, err := newOrderingConsumerDaemon(pool, orderingRawStore, pubsub, rec)
	if err != nil {
		return nil, errors.Join(err, router.Close(), pubsub.Close())
	}

	paymentsDaemon, err := newPaymentsConsumerDaemon(pool, paymentsRawStore, pubsub, rec)
	if err != nil {
		return nil, errors.Join(err, router.Close(), pubsub.Close())
	}

	return &App{
		OrderingCommands: orderingCmds,
		OrderingQueries:  orderingQs,
		PaymentsCommands: paymentsCmds,
		HTTPHandler:      newHTTPHandler(rec, orderingCmds, orderingQs),
		Router:           router,
		OrderingDaemon:   orderingDaemon,
		PaymentsDaemon:   paymentsDaemon,
		pubsub:           pubsub,
		pool:             pool,
	}, nil
}
