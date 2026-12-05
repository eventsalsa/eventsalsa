package bootstrap

import (
	"errors"
	"time"

	"eventsalsa.dev/cqrs/command"
	paymentsdomain "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	paymentscqrs "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/cqrs"
	paymentspersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/persistence"
	"eventsalsa.dev/cqrs/persistence"
)

func classifyPaymentError(err error) error {
	if paymentsdomain.IsRejection(err) || errors.Is(err, paymentscqrs.ErrEmptyCommand) {
		return command.Reject(err)
	}
	return err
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
