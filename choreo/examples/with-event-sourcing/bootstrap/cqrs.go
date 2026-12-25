package bootstrap

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	orderingdomain "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
	orderingcqrs "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/cqrs"
	paymentsdomain "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/domain"
	paymentscqrs "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/persistence"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
	"eventsalsa.dev/cqrs/query"
)

func rejectionClassifierMiddleware() command.Middleware {
	return func(next command.UntypedFunc) command.UntypedFunc {
		return func(ctx context.Context, cmd any) error {
			err := next(ctx, cmd)
			if err == nil {
				return nil
			}
			return classifyRejection(err)
		}
	}
}

func newCommandBus(innerMiddleware ...command.Middleware) (*command.Bus, error) {
	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		return nil, err
	}
	retryMW, err := command.RetryMiddleware(command.RetryConfig{
		MaxAttempts: 3,
		BaseBackoff: 5 * time.Millisecond,
		MaxBackoff:  25 * time.Millisecond,
		RetryIf:     cqrspostgres.IsConcurrencyConflict,
	})
	if err != nil {
		return nil, err
	}
	middlewares := []command.Middleware{
		rejectionClassifierMiddleware(),
		obsMW,
	}
	for _, mw := range innerMiddleware {
		if mw != nil {
			middlewares = append(middlewares, mw)
		}
	}
	middlewares = append(middlewares, retryMW)
	return command.NewBus(
		command.WithMiddleware(middlewares...),
	)
}

var rejectionSentinels = []error{
	orderingdomain.ErrAlreadyCreated,
	orderingdomain.ErrNotCreated,
	orderingdomain.ErrEmptyCustomerID,
	orderingdomain.ErrAlreadyPlaced,
	orderingdomain.ErrEmptyOrder,
	orderingdomain.ErrEmptySKU,
	orderingdomain.ErrInvalidAmount,
	orderingdomain.ErrNotPlaced,
	orderingdomain.ErrAlreadyConfirmed,
	orderingdomain.ErrAlreadyCanceled,
	orderingdomain.ErrNotConfirmed,
	orderingdomain.ErrAlreadyFulfillmentRequested,
	orderingdomain.ErrInvalidPaymentAmount,
	orderingdomain.ErrInsufficientPayment,
	orderingdomain.ErrCancellationReasonRequired,
	orderingdomain.ErrEmptyCarrier,
	orderingcqrs.ErrEmptyCommand,
	paymentsdomain.ErrEmptyCustomerID,
	paymentsdomain.ErrInvalidAmount,
	paymentsdomain.ErrAlreadyProcessed,
	paymentscqrs.ErrEmptyCommand,
}

func classifyRejection(err error) error {
	for _, target := range rejectionSentinels {
		if errors.Is(err, target) {
			return command.Reject(err)
		}
	}
	return err
}

// NewOrderingCommandBus registers ordering handlers and mounts optional middleware between observability and retries.
func NewOrderingCommandBus(
	orders persistence.Adapter[orderingdomain.Order, any],
	innerMiddleware ...command.Middleware,
) (*command.Bus, error) {
	bus, err := newCommandBus(innerMiddleware...)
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

// NewOrderingQueryBus constructs the ordering query bus backed by pool.
func NewOrderingQueryBus(pool *pgxpool.Pool) (*query.Bus, error) {
	obsMW, err := query.ObservabilityMiddleware()
	if err != nil {
		return nil, err
	}
	bus, err := query.NewBus(query.WithMiddleware(obsMW))
	if err != nil {
		return nil, err
	}
	if regErr := query.Register(bus, &orderingcqrs.GetOrderSummaryHandler{DB: pool}); regErr != nil {
		return nil, regErr
	}
	return bus, nil
}

// NewPaymentsCommandBus registers payments handlers and mounts optional middleware between observability and retries.
func NewPaymentsCommandBus(
	payments persistence.Adapter[paymentsdomain.Payment, any],
	innerMiddleware ...command.Middleware,
) (*command.Bus, error) {
	bus, err := newCommandBus(innerMiddleware...)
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
