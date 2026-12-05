package bootstrap

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/cqrs/command"
	orderingdomain "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	orderingcqrs "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/cqrs"
	"eventsalsa.dev/cqrs/persistence"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/cqrs/query"
)

func classifyOrderingError(err error) error {
	if orderingdomain.IsRejection(err) || errors.Is(err, orderingcqrs.ErrEmptyCommand) {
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
