package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/command"
	orderingpolicies "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/application/policies"
	orderingdomain "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingcqrs "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/cqrs"
	orderingmessaging "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/messaging"
	orderingpersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/persistence"
	paymentspolicies "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/application/policies"
	paymentsdomain "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	paymentscqrs "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/cqrs"
	paymentsmessaging "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/messaging"
	paymentspersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/persistence"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/query"
)

const (
	topicOrderingDomainOrderPlaced          = "ordering.domain.order_placed"
	topicOrderingDomainOrderConfirmed       = "ordering.domain.order_confirmed"
	topicOrderingDomainOrderCanceled        = "ordering.domain.order_canceled"
	topicOrderingDomainFulfillmentRequested = "ordering.domain.fulfillment_requested"

	topicOrderingOrderPlaced          = "ordering.order_placed.v1"
	topicOrderingOrderConfirmed       = "ordering.order_confirmed.v1"
	topicOrderingOrderCanceled        = "ordering.order_canceled.v1"
	topicOrderingFulfillmentRequested = "ordering.fulfillment_requested.v1"

	topicPaymentsPaymentCaptured = "payments.payment_captured.v1"
	topicPaymentsPaymentDeclined = "payments.payment_declined.v1"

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

type wiredApp struct {
	orderingCommands *command.Bus
	orderingQueries  *query.Bus
	paymentsCommands *command.Bus
	pubsub           *gochannel.GoChannel
	router           *message.Router
	pool             *pgxpool.Pool
}

func (a *wiredApp) Close() error {
	if a == nil {
		return nil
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
	if schemaErr := orderingpersistence.EnsureSchema(ctx, pool, logger); schemaErr != nil {
		pool.Close()
		return nil, schemaErr
	}
	if schemaErr := paymentspersistence.EnsureSchema(ctx, pool, logger); schemaErr != nil {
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
	orderRepo, err := orderingpersistence.NewOrderRepository(pool, &orderingpersistence.EventEncoder{
		Topics: orderingpersistence.Topics{
			OrderPlacedDomain:          topicOrderingDomainOrderPlaced,
			OrderConfirmedDomain:       topicOrderingDomainOrderConfirmed,
			OrderCanceledDomain:        topicOrderingDomainOrderCanceled,
			FulfillmentRequestedDomain: topicOrderingDomainFulfillmentRequested,
			OrderPlacedPublic:          topicOrderingOrderPlaced,
			OrderConfirmedPublic:       topicOrderingOrderConfirmed,
			OrderCanceledPublic:        topicOrderingOrderCanceled,
			FulfillmentRequestedPublic: topicOrderingFulfillmentRequested,
		},
	}, logger)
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

	paymentRepo, err := paymentspersistence.NewPaymentRepository(pool, &paymentspersistence.EventEncoder{
		Topics: paymentspersistence.Topics{
			PaymentCapturedPublic: topicPaymentsPaymentCaptured,
			PaymentDeclinedPublic: topicPaymentsPaymentDeclined,
		},
	}, logger)
	if err != nil {
		return nil, err
	}
	paymentsCmds, err := newPaymentsCommandBus(paymentRepo)
	if err != nil {
		return nil, err
	}

	confirmPolicy, err := orderingpolicies.NewConfirmOnPaymentCaptured(orderRepo, orderingCmds)
	if err != nil {
		return nil, err
	}
	declinePolicy, err := orderingpolicies.NewCancelOnPaymentDeclined(orderingCmds)
	if err != nil {
		return nil, err
	}
	fulfillPolicy, err := orderingpolicies.NewRequestFulfillmentOnConfirmation(orderingCmds, defaultCarrier)
	if err != nil {
		return nil, err
	}
	collectPolicy, err := paymentspolicies.NewCollectOnOrderPlaced(paymentsCmds)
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
		pool,
		pubsub,
		pubsub,
		orderingmessaging.Handlers{
			OnPaymentCaptured: confirmPolicy.Handle,
			OnPaymentDeclined: declinePolicy.Handle,
			OnOrderConfirmed:  fulfillPolicy.Handle,
		},
		orderingmessaging.Config{
			Logger:                    logger,
			PaymentCapturedTopic:      topicPaymentsPaymentCaptured,
			PaymentDeclinedTopic:      topicPaymentsPaymentDeclined,
			OrderConfirmedDomainTopic: topicOrderingDomainOrderConfirmed,
			PollInterval:              25 * time.Millisecond,
		},
	); regErr != nil {
		return nil, errors.Join(regErr, router.Close(), pubsub.Close())
	}

	if regErr := paymentsmessaging.RegisterRoutes(
		router,
		pool,
		pubsub,
		pubsub,
		paymentsmessaging.Handlers{
			OnOrderPlaced: collectPolicy.Handle,
		},
		paymentsmessaging.Config{
			Logger:           logger,
			OrderPlacedTopic: topicOrderingOrderPlaced,
			PollInterval:     25 * time.Millisecond,
		},
	); regErr != nil {
		return nil, errors.Join(regErr, router.Close(), pubsub.Close())
	}

	return &wiredApp{
		orderingCommands: orderingCmds,
		orderingQueries:  orderingQs,
		paymentsCommands: paymentsCmds,
		pubsub:           pubsub,
		router:           router,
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

func isRetryablePersistenceErr(err error) bool {
	return errors.Is(err, persistence.ErrConcurrencyConflict)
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

func newOrderingCommandBus(repo *orderingpersistence.OrderRepository) (*command.Bus, error) {
	bus, err := command.NewBus(
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			command.RetryMiddleware(command.RetryConfig{
				MaxAttempts: 3,
				BaseBackoff: 5 * time.Millisecond,
				MaxBackoff:  25 * time.Millisecond,
				RetryIf:     isRetryablePersistenceErr,
			}),
		),
		command.WithErrorClassifier(classifyOrderingError),
	)
	if err != nil {
		return nil, err
	}

	adapter := repo.Adapter(persistence.Decider[orderingdomain.Order, any]{
		Initial: orderingdomain.InitialOrder,
		Evolve:  orderingdomain.EvolveOrder,
	})
	if regErr := registerOrderingHandlers(bus, adapter); regErr != nil {
		return nil, regErr
	}
	return bus, nil
}

func registerOrderingHandlers(bus *command.Bus, orders persistence.Adapter[orderingdomain.Order, any]) error {
	placeHandler, err := persistence.NewCommandHandler(
		orders,
		func(cmd orderingdomain.PlaceOrder) string { return cmd.OrderID },
		orderingdomain.DecidePlaceOrder,
	)
	if err != nil {
		return err
	}
	if regErr := command.Register(bus, orderingcqrs.NewPlaceOrderHandler(placeHandler)); regErr != nil {
		return regErr
	}

	confirmHandler, err := persistence.NewCommandHandler(
		orders,
		func(cmd orderingdomain.ConfirmOrder) string { return cmd.OrderID },
		orderingdomain.DecideConfirmOrder,
	)
	if err != nil {
		return err
	}
	if regErr := command.Register(bus, orderingcqrs.NewConfirmOrderHandler(confirmHandler)); regErr != nil {
		return regErr
	}
	if regErr := command.Register(bus, confirmHandler); regErr != nil {
		return regErr
	}

	cancelHandler, err := persistence.NewCommandHandler(
		orders,
		func(cmd orderingdomain.CancelOrder) string { return cmd.OrderID },
		orderingdomain.DecideCancelOrder,
	)
	if err != nil {
		return err
	}
	if regErr := command.Register(bus, orderingcqrs.NewCancelOrderHandler(cancelHandler)); regErr != nil {
		return regErr
	}
	if regErr := command.Register(bus, cancelHandler); regErr != nil {
		return regErr
	}

	fulfillHandler, err := persistence.NewCommandHandler(
		orders,
		func(cmd orderingdomain.RequestFulfillment) string { return cmd.OrderID },
		orderingdomain.DecideRequestFulfillment,
	)
	if err != nil {
		return err
	}
	if regErr := command.Register(bus, orderingcqrs.NewRequestFulfillmentHandler(fulfillHandler)); regErr != nil {
		return regErr
	}
	return command.Register(bus, fulfillHandler)
}

func newPaymentsCommandBus(repo *paymentspersistence.PaymentRepository) (*command.Bus, error) {
	bus, err := command.NewBus(
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			command.RetryMiddleware(command.RetryConfig{
				MaxAttempts: 3,
				BaseBackoff: 5 * time.Millisecond,
				MaxBackoff:  25 * time.Millisecond,
				RetryIf:     isRetryablePersistenceErr,
			}),
		),
		command.WithErrorClassifier(classifyPaymentError),
	)
	if err != nil {
		return nil, err
	}

	adapter := repo.Adapter(persistence.Decider[paymentsdomain.Payment, any]{
		Initial: paymentsdomain.InitialPayment,
		Evolve:  paymentsdomain.EvolvePayment,
	})
	collectHandler, err := persistence.NewCommandHandler(
		adapter,
		func(cmd paymentsdomain.CollectPayment) string { return cmd.OrderID },
		paymentsdomain.DecideCollectPayment,
	)
	if err != nil {
		return nil, err
	}
	if regErr := command.Register(bus, paymentscqrs.NewCollectPaymentHandler(collectHandler)); regErr != nil {
		return nil, regErr
	}
	return bus, command.Register(bus, collectHandler)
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
