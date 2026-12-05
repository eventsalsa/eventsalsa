package main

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
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/command"
	orderingdomain "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	orderingcqrs "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/cqrs"
	orderingmessaging "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/messaging"
	orderingpersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	paymentsdomain "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain"
	paymentscqrs "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/cqrs"
	paymentsmessaging "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/messaging"
	paymentspersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/persistence"
	"eventsalsa.dev/cqrs/persistence"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/cqrs/query"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
	storepostgres "eventsalsa.dev/store/postgres"
)

const (
	topicPoison    = "eventsalsa.poison"
	defaultCarrier = "fast-freight"

	// #nosec G101 -- local development example default DSN
	defaultDatabaseURL = "postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" //nolint:gosec // local DSN
)

func databaseURL() string {
	if v := strings.TrimSpace(os.Getenv("DATABASE_URL")); v != "" {
		return v
	}
	return defaultDatabaseURL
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

type wiredApp struct {
	orderingCommands *command.Bus
	orderingQueries  *query.Bus
	paymentsCommands *command.Bus
	pubsub           *gochannel.GoChannel
	router           *message.Router
	orderingDaemon   *consumer.Daemon
	paymentsDaemon   *consumer.Daemon
	orderingReady    <-chan struct{}
	paymentsReady    <-chan struct{}
	pool             *pgxpool.Pool
}

func (a *wiredApp) Close() error {
	if a == nil {
		return nil
	}
	if a.orderingDaemon != nil {
		a.orderingDaemon.Stop()
	}
	if a.paymentsDaemon != nil {
		a.paymentsDaemon.Stop()
	}
	var err error
	if a.router != nil {
		err = errors.Join(err, a.router.Close())
	}
	if a.pubsub != nil {
		err = errors.Join(err, a.pubsub.Close())
	}
	if a.pool != nil {
		a.pool.Close()
	}
	return err
}

func openApp(ctx context.Context, dsn string, logger watermill.LoggerAdapter) (*wiredApp, error) {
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

	app, err := composeModules(pool, logger)
	if err != nil {
		pool.Close()
		return nil, err
	}
	return app, nil
}

func composeModules(pool *pgxpool.Pool, logger watermill.LoggerAdapter) (*wiredApp, error) {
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

	router, err := newRouter(pubsub, logger)
	if err != nil {
		return nil, errors.Join(err, pubsub.Close())
	}

	if regErr := orderingmessaging.RegisterRoutes(
		router,
		pubsub,
		orderingCmds,
		orderingmessaging.RoutesConfig{DefaultCarrier: defaultCarrier},
	); regErr != nil {
		return nil, errors.Join(regErr, router.Close(), pubsub.Close())
	}

	if regErr := paymentsmessaging.RegisterRoutes(
		router,
		pubsub,
		paymentsCmds,
	); regErr != nil {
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

	return &wiredApp{
		orderingCommands: orderingCmds,
		orderingQueries:  orderingQs,
		paymentsCommands: paymentsCmds,
		pubsub:           pubsub,
		router:           router,
		orderingDaemon:   orderingDaemon,
		paymentsDaemon:   paymentsDaemon,
		orderingReady:    orderingObs.ready,
		paymentsReady:    paymentsObs.ready,
		pool:             pool,
	}, nil
}

func newRouter(poisonPub message.Publisher, logger watermill.LoggerAdapter) (*message.Router, error) {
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

func classifyOrderingError(err error) error {
	if orderingdomain.IsRejection(err) || errors.Is(err, orderingcqrs.ErrEmptyCommand) {
		return command.Reject(err)
	}
	return err
}

func classifyPaymentError(err error) error {
	if paymentsdomain.IsRejection(err) || errors.Is(err, paymentscqrs.ErrEmptyCommand) {
		return command.Reject(err)
	}
	return err
}

func newOrderingCommandBus(orders persistence.Adapter[orderingdomain.Order, any]) (*command.Bus, error) {
	bus, err := command.NewBus(
		command.WithPassthroughErrors(),
		command.WithMiddleware(
			rejectionClassifierMiddleware(classifyOrderingError),
			command.ObservabilityMiddleware(),
			command.RetryMiddleware(command.RetryConfig{
				MaxAttempts: 3,
				BaseBackoff: 5 * time.Millisecond,
				MaxBackoff:  25 * time.Millisecond,
				RetryIf:     cqrspostgres.IsConcurrencyConflict,
			}),
		),
	)
	if err != nil {
		return nil, err
	}
	if regErr := registerOrderingHandlers(bus, orders); regErr != nil {
		return nil, regErr
	}
	return bus, nil
}

func registerOrderingHandlers(bus *command.Bus, orders persistence.Adapter[orderingdomain.Order, any]) error {
	createH, err := persistence.NewCommandHandler(
		orders,
		func(cmd orderingdomain.CreateOrder) string { return cmd.OrderID },
		orderingdomain.DecideCreateOrder,
	)
	if err != nil {
		return err
	}
	if regErr := command.Register(bus, orderingcqrs.NewCreateOrderHandler(createH)); regErr != nil {
		return regErr
	}

	addItemH, err := persistence.NewCommandHandler(
		orders,
		func(cmd orderingdomain.AddOrderItem) string { return cmd.OrderID },
		orderingdomain.DecideAddOrderItem,
	)
	if err != nil {
		return err
	}
	if regErr := command.Register(bus, orderingcqrs.NewAddOrderItemHandler(addItemH)); regErr != nil {
		return regErr
	}

	placeH, err := persistence.NewCommandHandler(
		orders,
		func(cmd orderingdomain.PlaceOrder) string { return cmd.OrderID },
		orderingdomain.DecidePlaceOrder,
	)
	if err != nil {
		return err
	}
	if regErr := command.Register(bus, orderingcqrs.NewPlaceOrderHandler(placeH)); regErr != nil {
		return regErr
	}

	confirmH, err := persistence.NewCommandHandler(
		orders,
		func(cmd orderingdomain.ConfirmOrder) string { return cmd.OrderID },
		orderingdomain.DecideConfirmOrder,
	)
	if err != nil {
		return err
	}
	if regErr := command.Register(bus, orderingcqrs.NewConfirmOrderHandler(confirmH)); regErr != nil {
		return regErr
	}
	if regErr := command.Register(bus, confirmH); regErr != nil {
		return regErr
	}

	cancelH, err := persistence.NewCommandHandler(
		orders,
		func(cmd orderingdomain.CancelOrder) string { return cmd.OrderID },
		orderingdomain.DecideCancelOrder,
	)
	if err != nil {
		return err
	}
	if regErr := command.Register(bus, orderingcqrs.NewCancelOrderHandler(cancelH)); regErr != nil {
		return regErr
	}
	if regErr := command.Register(bus, cancelH); regErr != nil {
		return regErr
	}

	fulfillH, err := persistence.NewCommandHandler(
		orders,
		func(cmd orderingdomain.RequestFulfillment) string { return cmd.OrderID },
		orderingdomain.DecideRequestFulfillment,
	)
	if err != nil {
		return err
	}
	if regErr := command.Register(bus, orderingcqrs.NewRequestFulfillmentHandler(fulfillH)); regErr != nil {
		return regErr
	}
	return command.Register(bus, fulfillH)
}

func newPaymentsCommandBus(payments persistence.Adapter[paymentsdomain.Payment, any]) (*command.Bus, error) {
	bus, err := command.NewBus(
		command.WithPassthroughErrors(),
		command.WithMiddleware(
			rejectionClassifierMiddleware(classifyPaymentError),
			command.ObservabilityMiddleware(),
			command.RetryMiddleware(command.RetryConfig{
				MaxAttempts: 3,
				BaseBackoff: 5 * time.Millisecond,
				MaxBackoff:  25 * time.Millisecond,
				RetryIf:     cqrspostgres.IsConcurrencyConflict,
			}),
		),
	)
	if err != nil {
		return nil, err
	}

	collectH, err := persistence.NewCommandHandler(
		payments,
		func(cmd paymentsdomain.CollectPayment) string { return cmd.OrderID },
		paymentsdomain.DecideCollectPayment,
	)
	if err != nil {
		return nil, err
	}
	if regErr := command.Register(bus, paymentscqrs.NewCollectPaymentHandler(collectH)); regErr != nil {
		return nil, regErr
	}
	return bus, command.Register(bus, collectH)
}

func newOrderingQueryBus(pool *pgxpool.Pool) (*query.Bus, error) {
	bus, err := query.NewBus(query.WithMiddleware(query.ObservabilityMiddleware()))
	if err != nil {
		return nil, err
	}
	if regErr := query.Register(bus, &orderingcqrs.GetOrderSummaryHandler{DB: pool}); regErr != nil {
		return nil, regErr
	}
	return bus, nil
}
