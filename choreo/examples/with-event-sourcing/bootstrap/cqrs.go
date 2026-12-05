package bootstrap

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/choreo"
	orderingdomain "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
	orderingcqrs "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/cqrs"
	paymentsdomain "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/domain"
	paymentscqrs "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/cqrs"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/persistence"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/cqrs/query"
)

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

func newCommandBus(rec *choreo.Recorder, bc string, classify func(error) error) (*command.Bus, error) {
	middlewares := []command.Middleware{
		rejectionClassifierMiddleware(classify),
		command.ObservabilityMiddleware(),
	}
	if rec != nil {
		middlewares = append(middlewares, trace.CommandMiddleware(rec, bc))
	}
	middlewares = append(middlewares, command.RetryMiddleware(command.RetryConfig{
		MaxAttempts: 3,
		BaseBackoff: 5 * time.Millisecond,
		MaxBackoff:  25 * time.Millisecond,
		RetryIf:     cqrspostgres.IsConcurrencyConflict,
	}))
	return command.NewBus(
		command.WithPassthroughErrors(),
		command.WithMiddleware(middlewares...),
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

func newOrderingCommandBus(orders persistence.Adapter[orderingdomain.Order, any], rec *choreo.Recorder) (*command.Bus, error) {
	bus, err := newCommandBus(rec, "ordering", classifyOrderingError)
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

func newPaymentsCommandBus(payments persistence.Adapter[paymentsdomain.Payment, any], rec *choreo.Recorder) (*command.Bus, error) {
	bus, err := newCommandBus(rec, "payments", classifyPaymentError)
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
