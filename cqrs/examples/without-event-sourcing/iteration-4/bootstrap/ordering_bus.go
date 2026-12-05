package bootstrap

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/command"
	orderingdomain "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingcqrs "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/cqrs"
	orderingpersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/persistence"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/query"
)

func isRetryablePersistenceErr(err error) bool {
	return errors.Is(err, persistence.ErrConcurrencyConflict)
}

func classifyOrderingError(err error) error {
	if orderingdomain.IsRejection(err) || errors.Is(err, orderingcqrs.ErrEmptyCommand) {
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
