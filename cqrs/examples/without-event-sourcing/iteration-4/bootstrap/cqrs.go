package bootstrap

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/command"
	orderingdomain "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingcqrs "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/cqrs"
	orderingpersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/persistence"
	paymentsdomain "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	paymentscqrs "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/cqrs"
	paymentspersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/persistence"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/query"
)

func isRetryablePersistenceErr(err error) bool {
	return errors.Is(err, persistence.ErrConcurrencyConflict)
}

func newCommandBus(classify func(error) error) (*command.Bus, error) {
	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		return nil, err
	}
	classifyMW, err := command.ErrorClassifierMiddleware(classify)
	if err != nil {
		return nil, err
	}
	retryMW, err := command.RetryMiddleware(command.RetryConfig{
		MaxAttempts: 3,
		BaseBackoff: 5 * time.Millisecond,
		MaxBackoff:  25 * time.Millisecond,
		RetryIf:     isRetryablePersistenceErr,
	})
	if err != nil {
		return nil, err
	}
	return command.NewBus(
		command.WithMiddleware(
			obsMW,
			command.DisallowNestedCommandMiddleware(),
			classifyMW,
			retryMW,
		),
	)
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
	bus, err := newCommandBus(classifyOrderingError)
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

func newOrderingQueryBus(pool *pgxpool.Pool) (*query.Bus, error) {
	obsMW, err := query.ObservabilityMiddleware()
	if err != nil {
		return nil, err
	}
	bus, err := query.NewBus(
		query.WithMiddleware(obsMW, query.DisallowInCommandMiddleware()),
	)
	if err != nil {
		return nil, err
	}
	if regErr := query.Register(bus, &orderingcqrs.GetOrderSummaryHandler{DB: pool}); regErr != nil {
		return nil, regErr
	}
	return bus, nil
}

func newPaymentsCommandBus(repo *paymentspersistence.PaymentRepository) (*command.Bus, error) {
	bus, err := newCommandBus(classifyPaymentError)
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
