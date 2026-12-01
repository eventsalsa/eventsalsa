package main

import (
	"context"
	"errors"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/commands"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/acl"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/messaging"
	infrapersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/persistence"
	infraqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/queries"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/query"
)

type wiredApp struct {
	edgeCommands *command.Bus
	workerBus    *command.Bus
	queries      *query.Bus
	pubsub       *gochannel.GoChannel
	router       *message.Router
	db           *infrapersistence.MemoryDB
}

func (a *wiredApp) Close() error {
	if a.router != nil {
		if err := a.router.Close(); err != nil {
			return err
		}
	}
	if a.pubsub != nil {
		return a.pubsub.Close()
	}
	return nil
}

func newApp(logger watermill.LoggerAdapter) (*wiredApp, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
	}

	db := infrapersistence.NewMemoryDB()
	workerBus, err := newWorkerCommandBus(db)
	if err != nil {
		return nil, err
	}

	// PreserveContext: false mirrors real network transports so cqrs.Observability must travel
	// explicitly through Watermill message.Metadata instead of leaking via Go channel contexts.
	pubsub := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 64,
		PreserveContext:     false,
	}, logger)

	publisher, err := messaging.NewCommandPublisher(pubsub)
	if err != nil {
		return nil, err
	}
	edgeBus, err := newEdgeCommandBus(publisher)
	if err != nil {
		return nil, err
	}

	router, err := messaging.NewCommandWorkerRouter(
		pubsub,
		pubsub,
		workerBus,
		messaging.WorkerConfig{
			Logger:          logger,
			MaxRetries:      2,
			InitialInterval: 5 * time.Millisecond,
			MaxInterval:     25 * time.Millisecond,
		},
	)
	if err != nil {
		return nil, err
	}

	qBus, err := newQueryBus(db)
	if err != nil {
		return nil, err
	}
	return &wiredApp{
		edgeCommands: edgeBus,
		workerBus:    workerBus,
		queries:      qBus,
		pubsub:       pubsub,
		router:       router,
		db:           db,
	}, nil
}

func isRetryableError(err error) bool {
	return errors.Is(err, infrapersistence.ErrTransientWrite) ||
		errors.Is(err, persistence.ErrConcurrencyConflict)
}

func classifyDomainError(err error) error {
	if errors.Is(err, domain.ErrAlreadyPlaced) ||
		errors.Is(err, domain.ErrNotPlaced) ||
		errors.Is(err, domain.ErrAlreadyCanceled) ||
		errors.Is(err, domain.ErrInvalidOrderTotal) ||
		errors.Is(err, domain.ErrCancellationReasonRequired) ||
		errors.Is(err, acl.ErrEmptyCommand) {
		return command.Reject(err)
	}
	return err
}

func newEdgeCommandBus(publisher *messaging.CommandPublisher) (*command.Bus, error) {
	bus, err := command.NewBus(
		command.WithMiddleware(command.ObservabilityMiddleware()),
	)
	if err != nil {
		return nil, err
	}
	if regErr := command.Register(bus, command.Func[*commands.PlaceOrder](publisher.PlaceOrder)); regErr != nil {
		return nil, regErr
	}
	if regErr := command.Register(bus, command.Func[*commands.CancelOrder](publisher.CancelOrder)); regErr != nil {
		return nil, regErr
	}
	return bus, nil
}

func errorClassifierMiddleware(fn func(error) error) command.Middleware {
	return func(next command.UntypedFunc) command.UntypedFunc {
		return func(ctx context.Context, cmd any) error {
			err := next(ctx, cmd)
			if err == nil {
				return nil
			}
			return fn(err)
		}
	}
}

func newWorkerCommandBus(db *infrapersistence.MemoryDB, extraOpts ...command.BusOption) (*command.Bus, error) {
	opts := make([]command.BusOption, 0, 2+len(extraOpts))
	opts = append(opts,
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			// Wrap rejections inline because WithErrorClassifier only runs under default masking mode,
			// whereas this worker sets WithPassthroughErrors so Watermill sees command.IsRejected(err).
			errorClassifierMiddleware(classifyDomainError),
			command.RetryMiddleware(command.RetryConfig{
				MaxAttempts: 3,
				BaseBackoff: 5 * time.Millisecond,
				MaxBackoff:  25 * time.Millisecond,
				RetryIf:     isRetryableError,
			}),
		),
		command.WithPassthroughErrors(),
	)
	opts = append(opts, extraOpts...)

	bus, err := command.NewBus(opts...)
	if err != nil {
		return nil, err
	}

	decider := persistence.Decider[domain.Order, any]{
		Initial: domain.InitialOrder,
		Evolve:  domain.EvolveOrder,
	}
	orders := persistence.FromStateRepository(db, decider)

	placeHandler, err := persistence.NewCommandHandler(
		orders,
		func(cmd domain.PlaceOrder) string { return cmd.OrderID },
		domain.DecidePlaceOrder,
	)
	if err != nil {
		return nil, err
	}
	if regErr := command.Register(bus, acl.NewPlaceOrderACL(placeHandler)); regErr != nil {
		return nil, regErr
	}

	cancelHandler, err := persistence.NewCommandHandler(
		orders,
		func(cmd domain.CancelOrder) string { return cmd.OrderID },
		domain.DecideCancelOrder,
	)
	if err != nil {
		return nil, err
	}
	if regErr := command.Register(bus, acl.NewCancelOrderACL(cancelHandler)); regErr != nil {
		return nil, regErr
	}
	return bus, nil
}

func newQueryBus(db *infrapersistence.MemoryDB) (*query.Bus, error) {
	qBus, err := query.NewBus(query.WithMiddleware(query.ObservabilityMiddleware()))
	if err != nil {
		return nil, err
	}
	if regErr := query.Register(qBus, &infraqueries.GetOrderSummaryHandler{DB: db}); regErr != nil {
		return nil, regErr
	}
	return qBus, nil
}
