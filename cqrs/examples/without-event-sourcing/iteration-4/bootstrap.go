package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	orderingdomain "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingacl "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/acl"
	orderingmessaging "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/messaging"
	orderingpersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/persistence"
	orderingqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/queries"
	paymentsdomain "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	paymentsacl "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/acl"
	paymentsmessaging "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/messaging"
	paymentspersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/persistence"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/query"
)

type wiredApp struct {
	orderingCommands *command.Bus
	orderingQueries  *query.Bus
	paymentsCommands *command.Bus
	orderStore       *orderingpersistence.OrderStore
	paymentStore     *paymentspersistence.PaymentStore
	summaryStore     *orderingqueries.SummaryStore
	orderForwarder   *messaging.OutboxForwarder
	paymentForwarder *messaging.OutboxForwarder
	pubsub           *gochannel.GoChannel
	router           *message.Router
}

func (a *wiredApp) Close() error {
	var err error
	if a.router != nil {
		err = errors.Join(err, a.router.Close())
	}
	if a.pubsub != nil {
		err = errors.Join(err, a.pubsub.Close())
	}
	return err
}

func newApp(logger watermill.LoggerAdapter, simulateOrderTransientFault bool) (*wiredApp, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
	}

	orderStore := orderingpersistence.NewOrderStore(simulateOrderTransientFault)
	paymentStore := paymentspersistence.NewPaymentStore()
	summaryStore := orderingqueries.NewSummaryStore()

	orderingCmds, err := newOrderingCommandBus(orderStore)
	if err != nil {
		return nil, err
	}
	orderingQs, err := newOrderingQueryBus(summaryStore)
	if err != nil {
		return nil, err
	}
	paymentsCmds, err := newPaymentsCommandBus(paymentStore)
	if err != nil {
		return nil, err
	}

	// PreserveContext: false simulates real wire transport where Observability flows via Metadata.
	pubsub := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 64,
		PreserveContext:     false,
	}, logger)

	app, err := wireMessaging(pubsub, logger, orderStore, paymentStore, summaryStore, orderingCmds, orderingQs, paymentsCmds)
	if err != nil {
		return nil, errors.Join(err, pubsub.Close())
	}
	return app, nil
}

func wireMessaging(
	pubsub *gochannel.GoChannel,
	logger watermill.LoggerAdapter,
	orderStore *orderingpersistence.OrderStore,
	paymentStore *paymentspersistence.PaymentStore,
	summaryStore *orderingqueries.SummaryStore,
	orderingCmds *command.Bus,
	orderingQs *query.Bus,
	paymentsCmds *command.Bus,
) (*wiredApp, error) {
	orderFwd, err := messaging.NewOutboxForwarder(orderStore, pubsub, 10*time.Millisecond)
	if err != nil {
		return nil, err
	}
	paymentFwd, err := messaging.NewOutboxForwarder(paymentStore, pubsub, 10*time.Millisecond)
	if err != nil {
		return nil, err
	}
	projector, err := orderingqueries.NewSummaryProjector(summaryStore)
	if err != nil {
		return nil, err
	}

	router, err := messaging.NewRouter(pubsub, messaging.RouterConfig{
		Logger:          logger,
		MaxRetries:      2,
		InitialInterval: 5 * time.Millisecond,
		MaxInterval:     25 * time.Millisecond,
	})
	if err != nil {
		return nil, err
	}
	if regErr := orderingmessaging.RegisterHandlers(router, pubsub, orderingCmds, projector); regErr != nil {
		return nil, regErr
	}
	if regErr := paymentsmessaging.RegisterHandlers(router, pubsub, paymentsCmds); regErr != nil {
		return nil, regErr
	}

	return &wiredApp{
		orderingCommands: orderingCmds,
		orderingQueries:  orderingQs,
		paymentsCommands: paymentsCmds,
		orderStore:       orderStore,
		paymentStore:     paymentStore,
		summaryStore:     summaryStore,
		orderForwarder:   orderFwd,
		paymentForwarder: paymentFwd,
		pubsub:           pubsub,
		router:           router,
	}, nil
}

func isRetryableError(err error) bool {
	return errors.Is(err, orderingpersistence.ErrTransientWrite) ||
		errors.Is(err, persistence.ErrConcurrencyConflict)
}

func classifyOrderingError(err error) error {
	if errors.Is(err, orderingdomain.ErrAlreadyPlaced) ||
		errors.Is(err, orderingdomain.ErrNotPlaced) ||
		errors.Is(err, orderingdomain.ErrAlreadyConfirmed) ||
		errors.Is(err, orderingdomain.ErrAlreadyCanceled) ||
		errors.Is(err, orderingdomain.ErrInvalidOrderTotal) ||
		errors.Is(err, orderingdomain.ErrCancellationReasonRequired) ||
		errors.Is(err, orderingacl.ErrEmptyCommand) {
		return command.Reject(err)
	}
	return err
}

func classifyPaymentError(err error) error {
	if errors.Is(err, paymentsdomain.ErrAlreadyProcessed) ||
		errors.Is(err, paymentsdomain.ErrInvalidAmount) ||
		errors.Is(err, paymentsacl.ErrEmptyCommand) {
		return command.Reject(err)
	}
	return err
}

func newOrderingCommandBus(store *orderingpersistence.OrderStore, extraOpts ...command.BusOption) (*command.Bus, error) {
	opts := make([]command.BusOption, 0, 3+len(extraOpts))
	opts = append(opts,
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			command.RetryMiddleware(command.RetryConfig{
				MaxAttempts: 3,
				BaseBackoff: 5 * time.Millisecond,
				MaxBackoff:  25 * time.Millisecond,
				RetryIf:     isRetryableError,
			}),
		),
		command.WithErrorClassifier(classifyOrderingError),
		command.WithOnRejected(func(ctx context.Context, rejected any, err error) {
			fmt.Printf("Ordering command rejected: trace_id=%s command_type=%T err=%v\n",
				cqrs.TraceIDFromContext(ctx), rejected, err)
		}),
	)
	opts = append(opts, extraOpts...)

	bus, err := command.NewBus(opts...)
	if err != nil {
		return nil, err
	}

	orders, err := orderingpersistence.NewOrderAdapter(
		store,
		persistence.Decider[orderingdomain.Order, any]{
			Initial: orderingdomain.InitialOrder,
			Evolve:  orderingdomain.EvolveOrder,
		},
		orderingacl.MarshalOrderIntegrationEvent,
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
	placeHandler, err := persistence.NewCommandHandler(
		orders,
		func(cmd orderingdomain.PlaceOrder) string { return cmd.OrderID },
		orderingdomain.DecidePlaceOrder,
	)
	if err != nil {
		return err
	}
	if regErr := command.Register(bus, orderingacl.NewPlaceOrderACL(placeHandler)); regErr != nil {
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
	if regErr := command.Register(bus, orderingacl.NewConfirmOrderACL(confirmHandler)); regErr != nil {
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
	return command.Register(bus, orderingacl.NewCancelOrderACL(cancelHandler))
}

func newPaymentsCommandBus(store *paymentspersistence.PaymentStore) (*command.Bus, error) {
	bus, err := command.NewBus(
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			command.RetryMiddleware(command.RetryConfig{
				MaxAttempts: 3,
				BaseBackoff: 5 * time.Millisecond,
				MaxBackoff:  25 * time.Millisecond,
				RetryIf:     isRetryableError,
			}),
		),
		command.WithErrorClassifier(classifyPaymentError),
	)
	if err != nil {
		return nil, err
	}

	payments, err := paymentspersistence.NewPaymentAdapter(
		store,
		persistence.Decider[paymentsdomain.Payment, any]{
			Initial: paymentsdomain.InitialPayment,
			Evolve:  paymentsdomain.EvolvePayment,
		},
		paymentsacl.MarshalPaymentIntegrationEvent,
	)
	if err != nil {
		return nil, err
	}

	processHandler, err := persistence.NewCommandHandler(
		payments,
		func(cmd paymentsdomain.ProcessPayment) string { return cmd.OrderID },
		paymentsdomain.DecideProcessPayment,
	)
	if err != nil {
		return nil, err
	}
	if regErr := command.Register(bus, paymentsacl.NewProcessPaymentACL(processHandler)); regErr != nil {
		return nil, regErr
	}
	return bus, nil
}

func newOrderingQueryBus(summaryStore *orderingqueries.SummaryStore) (*query.Bus, error) {
	bus, err := query.NewBus(query.WithMiddleware(query.ObservabilityMiddleware()))
	if err != nil {
		return nil, err
	}
	summaryHandler := &orderingqueries.GetOrderSummaryHandler{Store: summaryStore}
	if regErr := query.Register(bus, summaryHandler); regErr != nil {
		return nil, regErr
	}
	return bus, nil
}
