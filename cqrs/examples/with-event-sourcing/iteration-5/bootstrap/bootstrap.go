// Package bootstrap composes runtime persistence, consumer relay, and Watermill policy routing
// for Event-Sourced Iteration 5.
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
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/messaging"
	infrapersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/persistence"
	"eventsalsa.dev/cqrs/query"
	"eventsalsa.dev/snapshot"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
	storepostgres "eventsalsa.dev/store/postgres"
)

type relayReadyObserver struct {
	readyCh   chan struct{}
	relayName string
	once      sync.Once
	consumer.NoopObserver
}

func newRelayReadyObserver(relayName string) *relayReadyObserver {
	return &relayReadyObserver{
		relayName: relayName,
		readyCh:   make(chan struct{}),
	}
}

func (o *relayReadyObserver) OnRebalance(_ context.Context, assignments map[string]uuid.UUID) {
	if _, assigned := assignments[o.relayName]; assigned {
		o.once.Do(func() { close(o.readyCh) })
	}
}

// App holds initialized buses, Postgres pool, consumer relay daemon, and Watermill router.
type App struct {
	Commands       *command.Bus
	PolicyCommands *command.Bus
	Queries        *query.Bus
	PubSub         *gochannel.GoChannel
	Consumer       *consumer.Daemon
	Router         *message.Router
	RelayReady     <-chan struct{}
	pool           *pgxpool.Pool
}

// Close shuts down the Watermill router, pubsub, and PostgreSQL connection pool.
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

// Open validates cfg, initializes schemas/stores/buses, and wires consumer.Reactor -> Watermill.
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
	if schemaErr := infrapersistence.EnsureSchema(ctx, pool); schemaErr != nil {
		pool.Close()
		return nil, schemaErr
	}

	es := storepostgres.NewStore(storepostgres.DefaultStoreConfig())
	orders, err := infrapersistence.NewOrderSnapshotAdapter(
		pool,
		es,
		snapshotpostgres.NewStore(snapshotpostgres.DefaultStoreConfig()),
		infrapersistence.WithStreamType(cfg.Snapshot.StreamType),
		infrapersistence.WithSchemaVersion(cfg.Snapshot.SchemaVersion),
		infrapersistence.WithSnapshotPolicy(snapshot.EveryNEvents(cfg.Snapshot.EveryNEvents)),
		infrapersistence.WithSnapshotCompression(cfg.Snapshot.Compress),
	)
	if err != nil {
		pool.Close()
		return nil, err
	}

	cmdBus, err := NewCommandBus(cfg.Retry, orders)
	if err != nil {
		pool.Close()
		return nil, err
	}
	policyBus, err := NewPolicyCommandBus(cfg.Retry, orders)
	if err != nil {
		pool.Close()
		return nil, err
	}
	qBus, err := NewQueryBus(pool)
	if err != nil {
		pool.Close()
		return nil, err
	}

	logger := watermill.NopLogger{}
	pubsub := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 64,
		PreserveContext:     false,
	}, logger)

	app, err := wireMessaging(pool, es, &cfg, cmdBus, policyBus, qBus, pubsub, logger)
	if err != nil {
		return nil, errors.Join(err, closeResources(pubsub, pool))
	}
	return app, nil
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
	cmdBus *command.Bus,
	policyBus *command.Bus,
	qBus *query.Bus,
	pubsub *gochannel.GoChannel,
	logger watermill.LoggerAdapter,
) (*App, error) {
	relay, err := messaging.NewOrderEventRelayReactor(pubsub, cfg.Messaging.EventsTopic)
	if err != nil {
		return nil, err
	}
	poisonHandler, err := messaging.NewWatermillPoisonHandler(pubsub, cfg.Messaging.PoisonTopic)
	if err != nil {
		return nil, err
	}

	registry := consumer.NewRegistry()
	if regErr := registry.AddReactor(
		relay,
		consumer.OnStreamTypes(cfg.Snapshot.StreamType),
		consumer.WithStartFromHead(),
		consumer.WithMaxRetries(2),
		consumer.WithPoisonHandler(poisonHandler),
	); regErr != nil {
		return nil, regErr
	}

	observer := newRelayReadyObserver(relay.Name())
	daemon := consumer.New(
		pool,
		es,
		registry,
		consumer.WithPollInterval(25*time.Millisecond),
		consumer.WithMaxPollInterval(100*time.Millisecond),
		consumer.WithObserver(observer),
	)

	router, err := messaging.NewFulfillmentPolicyRouter(
		pubsub,
		pubsub,
		policyBus,
		messaging.FulfillmentPolicyConfig{
			Logger:          logger,
			EventsTopic:     cfg.Messaging.EventsTopic,
			PoisonTopic:     cfg.Messaging.PoisonTopic,
			DefaultCarrier:  cfg.Messaging.DefaultCarrier,
			MaxRetries:      2,
			InitialInterval: 5 * time.Millisecond,
			MaxInterval:     25 * time.Millisecond,
		},
	)
	if err != nil {
		return nil, err
	}

	return &App{
		Commands:       cmdBus,
		PolicyCommands: policyBus,
		Queries:        qBus,
		PubSub:         pubsub,
		Consumer:       daemon,
		Router:         router,
		RelayReady:     observer.readyCh,
		pool:           pool,
	}, nil
}
