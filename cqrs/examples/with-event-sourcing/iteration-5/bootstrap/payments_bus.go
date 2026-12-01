package bootstrap

import (
	"errors"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/config"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/acl"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/persistence/postgres"
)

func classifyPaymentsError(err error) error {
	if domain.IsRejection(err) || errors.Is(err, acl.ErrEmptyCommand) {
		return command.Reject(err)
	}
	return err
}

// NewPaymentsCommandBus builds the write-side Payments command bus with observability,
// OCC retry middleware, and registered handlers.
func NewPaymentsCommandBus(
	retryCfg config.RetryConfig,
	payments persistence.Adapter[domain.Payment, any],
	extraOpts ...command.BusOption,
) (*command.Bus, error) {
	opts := make([]command.BusOption, 0, 2+len(extraOpts))
	opts = append(opts,
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			command.RetryMiddleware(command.RetryConfig{
				MaxAttempts: retryCfg.MaxAttempts,
				RetryIf:     postgres.IsConcurrencyConflict,
			}),
		),
		command.WithErrorClassifier(classifyPaymentsError),
	)
	opts = append(opts, extraOpts...)

	bus, err := command.NewBus(opts...)
	if err != nil {
		return nil, err
	}
	if regErr := RegisterPaymentsCommands(bus, payments); regErr != nil {
		return nil, regErr
	}
	return bus, nil
}

// RegisterPaymentsCommands binds Payments Decider handlers to ACL boundary translators on bus.
func RegisterPaymentsCommands(
	bus *command.Bus,
	payments persistence.Adapter[domain.Payment, any],
) error {
	captureHandler, err := persistence.NewCommandHandler(
		payments,
		func(cmd domain.CapturePayment) string { return cmd.OrderID },
		domain.DecideCapturePayment,
	)
	if err != nil {
		return err
	}
	return command.Register(bus, acl.NewCapturePaymentACL(captureHandler))
}
