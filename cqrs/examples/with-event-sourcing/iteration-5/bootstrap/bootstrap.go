// Package bootstrap composes PostgreSQL event/snapshot persistence, module command/query buses,
// consumer relays, and the shared Watermill Router for Ordering and Payments.
package bootstrap

import (
	"context"
	"errors"
	"sync"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/config"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/messaging"
	orderingmessaging "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/messaging"
	orderingpersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	paymentsmessaging "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/messaging"
	paymentspersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/persistence"
	"eventsalsa.dev/cqrs/query"
	"eventsalsa.dev/snapshot"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
	storepostgres "eventsalsa.dev/store/postgres"
)

type relayReadyObserver struct {
	readyCh  chan struct{}
	required []string
	once     sync.Once
	consumer.NoopObserver
}

func newRelayReadyObserver(relayNames ...string) *relayReadyObserver {
	return &relayReadyObserver{
		required: relayNames,
		readyCh:  make(chan struct{}),
	}
}

func (o *relayReadyObserver) OnRebalance(_ context.Context, assignments map[string]uuid.UUID) {
	for _, name := range o.required {
		if _, ok := assignments[name]; !ok {
			return
		}
	}
	o.once.Do(func() { close(o.readyCh) })
}

// App holds initialized module buses, consumer daemon, shared Watermill Router, and pool.
type App struct {
	OrderingCommands *command.Bus
	PaymentsCommands *command.Bus
	Queries          *query.Bus
	PubSub           *gochannel.GoChannel
	Consumer         *consumer.Daemon
	Router           *message.Router
	RelayReady       <-chan struct{}
	pool             *pgxpool.Pool
}

// Close shuts down the consumer daemon, Watermill router/pubsub, and PostgreSQL pool.
func (a *App) Close() error {
	if a == nil {
		return nil
	}
	var closeErr error
	if a.Consumer != nil {
		a.Consumer.Stop()
	}
	if a.Router != nil {
		closeErr = errors.Join(closeErr, a.Router.Close())
	}
	if a.PubSub != nil {
		closeErr = errors.Join(closeErr, a.PubSub.Close())
	}
	if a.pool != nil {
		a.pool.Close()
	}
	return closeErr
}

// Open validates cfg, installs schemas, and composes Ordering + Payments buses, relays, and router.
//
//nolint:gocritic // hugeParam: value config keeps bootstrap.Open ergonomic at call sites
func Open(ctx context.Context, cfg config.Config) (*App, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	if schemaErr := orderingpersistence.EnsureSchema(ctx, pool); schemaErr != nil {
		pool.Close()
		return nil, schemaErr
	}

	es := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	orderingBus, paymentsBus, qBus, err := wireBuses(pool, es, &cfg)
	if err != nil {
		pool.Close()
		return nil, err
	}

	logger := watermill.NopLogger{}
	pubsub := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 64,
		PreserveContext:     false,
	}, logger)

	app, err := wireMessaging(pool, es, &cfg, orderingBus, paymentsBus, qBus, pubsub, logger)
	if err != nil {
		return nil, errors.Join(err, closeResources(pubsub, pool))
	}
	return app, nil
}

func wireBuses(
	pool *pgxpool.Pool,
	es *storepostgres.Store,
	cfg *config.Config,
) (orderingBus, paymentsBus *command.Bus, qBus *query.Bus, err error) {
	orders, err := orderingpersistence.NewOrderSnapshotAdapter(
		pool,
		es,
		snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig()),
		orderingpersistence.WithStreamType(cfg.Snapshot.StreamType),
		orderingpersistence.WithSchemaVersion(cfg.Snapshot.SchemaVersion),
		orderingpersistence.WithSnapshotPolicy(snapshot.EveryNEvents(cfg.Snapshot.EveryNEvents)),
		orderingpersistence.WithSnapshotCompression(cfg.Snapshot.Compress),
	)
	if err != nil {
		return nil, nil, nil, err
	}
	orderingBus, err = NewOrderingCommandBus(cfg.Retry, orders)
	if err != nil {
		return nil, nil, nil, err
	}

	payments, err := paymentspersistence.NewPaymentAdapter(pool, es, cfg.PaymentsStreamType)
	if err != nil {
		return nil, nil, nil, err
	}
	paymentsBus, err = NewPaymentsCommandBus(cfg.Retry, payments)
	if err != nil {
		return nil, nil, nil, err
	}

	qBus, err = NewQueryBus(pool)
	if err != nil {
		return nil, nil, nil, err
	}
	return orderingBus, paymentsBus, qBus, nil
}

func closeResources(pubsub *gochannel.GoChannel, pool *pgxpool.Pool) error {
	var err error
	if pubsub != nil {
		err = errors.Join(err, pubsub.Close())
	}
	if pool != nil {
		pool.Close()
	}
	return err
}

func wireMessaging(
	pool *pgxpool.Pool,
	es *storepostgres.Store,
	cfg *config.Config,
	orderingBus *command.Bus,
	paymentsBus *command.Bus,
	qBus *query.Bus,
	pubsub *gochannel.GoChannel,
	logger watermill.LoggerAdapter,
) (*App, error) {
	orderRelay, err := messaging.NewDomainRelayReactor(
		"ordering_domain_relay",
		pubsub,
		cfg.Messaging.OrderingDomainTopic,
	)
	if err != nil {
		return nil, err
	}
	paymentRelay, err := messaging.NewDomainRelayReactor(
		"payments_domain_relay",
		pubsub,
		cfg.Messaging.PaymentsDomainTopic,
	)
	if err != nil {
		return nil, err
	}
	poisonHandler, err := messaging.NewWatermillPoisonHandler(pubsub, cfg.Messaging.PoisonTopic)
	if err != nil {
		return nil, err
	}

	registry := consumer.NewRegistry()
	for _, spec := range []struct {
		reactor    consumer.Reactor
		streamType string
	}{
		{reactor: orderRelay, streamType: cfg.Snapshot.StreamType},
		{reactor: paymentRelay, streamType: cfg.PaymentsStreamType},
	} {
		if regErr := registry.AddReactor(
			spec.reactor,
			consumer.OnStreamTypes(spec.streamType),
			consumer.WithStartFromHead(),
			consumer.WithMaxRetries(2),
			consumer.WithPoisonHandler(poisonHandler),
		); regErr != nil {
			return nil, regErr
		}
	}

	observer := newRelayReadyObserver(orderRelay.Name(), paymentRelay.Name())
	daemon := consumer.New(
		pool,
		es,
		registry,
		consumer.WithPollInterval(25*time.Millisecond),
		consumer.WithMaxPollInterval(100*time.Millisecond),
		consumer.WithObserver(observer),
	)

	router, err := messaging.NewRouter(pubsub, messaging.RouterConfig{
		Logger:          logger,
		PoisonTopic:     cfg.Messaging.PoisonTopic,
		MaxRetries:      2,
		InitialInterval: 5 * time.Millisecond,
		MaxInterval:     25 * time.Millisecond,
	})
	if err != nil {
		return nil, err
	}

	if regErr := orderingmessaging.RegisterHandlers(
		router,
		pubsub,
		pubsub,
		orderingBus,
		orderingmessaging.RoutesConfig{
			DomainTopic:      cfg.Messaging.OrderingDomainTopic,
			IntegrationTopic: cfg.Messaging.OrderingEventsTopic,
			PaymentsTopic:    cfg.Messaging.PaymentsEventsTopic,
			DefaultCarrier:   cfg.Messaging.DefaultCarrier,
		},
	); regErr != nil {
		return nil, regErr
	}
	if regErr := paymentsmessaging.RegisterHandlers(
		router,
		pubsub,
		pubsub,
		paymentsmessaging.RoutesConfig{
			DomainTopic:      cfg.Messaging.PaymentsDomainTopic,
			IntegrationTopic: cfg.Messaging.PaymentsEventsTopic,
		},
	); regErr != nil {
		return nil, regErr
	}

	return &App{
		OrderingCommands: orderingBus,
		PaymentsCommands: paymentsBus,
		Queries:          qBus,
		PubSub:           pubsub,
		Consumer:         daemon,
		Router:           router,
		RelayReady:       observer.readyCh,
		pool:             pool,
	}, nil
}
