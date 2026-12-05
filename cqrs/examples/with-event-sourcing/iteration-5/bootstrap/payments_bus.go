package bootstrap

import (
	"errors"
	"time"

	"eventsalsa.dev/cqrs/command"
	paymentsdomain "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain"
	paymentscqrs "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/cqrs"
	"eventsalsa.dev/cqrs/persistence"
	cqrspostgres "eventsalsa.dev/cqrs/persistence/postgres"
)

func classifyPaymentError(err error) error {
	if paymentsdomain.IsRejection(err) || errors.Is(err, paymentscqrs.ErrEmptyCommand) {
		return command.Reject(err)
	}
	return err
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
