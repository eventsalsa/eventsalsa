// Package bootstrap composes the event-sourced module adapters, buses, relays, and Watermill router.
package bootstrap

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/command"
	orderingmessaging "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/messaging"
	orderingpersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	paymentsmessaging "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/messaging"
	paymentspersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/persistence"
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

type rebalanceReadyObserver struct {
	consumer.NoopObserver
	ready chan struct{}
	once  sync.Once
}

func newRebalanceReadyObserver() *rebalanceReadyObserver {
	return &rebalanceReadyObserver{ready: make(chan struct{})}
}

func (o *rebalanceReadyObserver) OnRebalance(_ context.Context, assignments map[string]uuid.UUID) {
	if len(assignments) > 0 {
		o.once.Do(func() { close(o.ready) })
	}
}

// App holds the initialized module buses, relay daemons, Watermill router, and backing database pool.
type App struct {
	OrderingCommands *command.Bus
	OrderingQueries  *query.Bus
	PaymentsCommands *command.Bus
	Router           *message.Router
	OrderingDaemon   *consumer.Daemon
	PaymentsDaemon   *consumer.Daemon
	OrderingReady    <-chan struct{}
	PaymentsReady    <-chan struct{}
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
func Open(ctx context.Context, dsn string, logger watermill.LoggerAdapter) (*App, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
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
	orderAdapter, err := orderingpersistence.NewOrderAdapter(pool, orderingStore, orderingSnaps)
	if err != nil {
		return nil, err
	}

	orderingCmds, err := newOrderingCommandBus(orderAdapter)
	if err != nil {
		return nil, err
	}
	orderingQs, err := newOrderingQueryBus(pool)
	if err != nil {
		return nil, err
	}

	paymentsStore := storepostgres.NewStore(paymentspersistence.NewStoreConfig())
	paymentAdapter, err := paymentspersistence.NewPaymentAdapter(pool, paymentsStore)
	if err != nil {
		return nil, err
	}
	paymentsCmds, err := newPaymentsCommandBus(paymentAdapter)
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

	if regErr := orderingmessaging.RegisterRoutes(router, pubsub, orderingCmds); regErr != nil {
		return nil, errors.Join(regErr, router.Close(), pubsub.Close())
	}
	if regErr := paymentsmessaging.RegisterRoutes(router, pubsub, paymentsCmds); regErr != nil {
		return nil, errors.Join(regErr, router.Close(), pubsub.Close())
	}

	orderingObs := newRebalanceReadyObserver()
	orderingDaemon, err := orderingmessaging.NewRelayDaemon(
		pool,
		orderingStore,
		pubsub,
		orderingmessaging.RelayConfig{
			Observer:          orderingObs,
			PoisonTopic:       topicPoison,
			PollInterval:      25 * time.Millisecond,
			RebalanceInterval: 50 * time.Millisecond,
			HeartbeatInterval: 500 * time.Millisecond,
		},
	)
	if err != nil {
		return nil, errors.Join(err, router.Close(), pubsub.Close())
	}

	paymentsObs := newRebalanceReadyObserver()
	paymentsDaemon, err := paymentsmessaging.NewRelayDaemon(
		pool,
		paymentsStore,
		pubsub,
		paymentsmessaging.RelayConfig{
			Observer:          paymentsObs,
			PoisonTopic:       topicPoison,
			PollInterval:      25 * time.Millisecond,
			RebalanceInterval: 50 * time.Millisecond,
			HeartbeatInterval: 500 * time.Millisecond,
		},
	)
	if err != nil {
		return nil, errors.Join(err, router.Close(), pubsub.Close())
	}

	return &App{
		OrderingCommands: orderingCmds,
		OrderingQueries:  orderingQs,
		PaymentsCommands: paymentsCmds,
		Router:           router,
		OrderingDaemon:   orderingDaemon,
		PaymentsDaemon:   paymentsDaemon,
		OrderingReady:    orderingObs.ready,
		PaymentsReady:    paymentsObs.ready,
		pubsub:           pubsub,
		pool:             pool,
	}, nil
}
