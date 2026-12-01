package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/acl"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/messaging"
	infrapersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/persistence"
	infraqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/queries"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/query"
)

type wiredApp struct {
	commands   *command.Bus
	queries    *query.Bus
	pubsub     *gochannel.GoChannel
	router     *message.Router
	forwarder  *messaging.OutboxForwarder
	auditStore *messaging.DomainAuditStore
	db         *infrapersistence.MemoryDB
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

func newApp(logger watermill.LoggerAdapter, extraCmdOpts ...command.BusOption) (*wiredApp, error) {
	if logger == nil {
		logger = watermill.NopLogger{}
	}

	db := infrapersistence.NewMemoryDB()
	cmdBus, err := newCommandBus(db, extraCmdOpts...)
	if err != nil {
		return nil, err
	}
	qBus, err := newQueryBus(db)
	if err != nil {
		return nil, err
	}

	// PreserveContext: false simulates real network pub/sub where cqrs.Observability must flow via Metadata.
	pubsub := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 64,
		PreserveContext:     false,
	}, logger)

	forwarder, err := messaging.NewOutboxForwarder(db, pubsub, 10*time.Millisecond)
	if err != nil {
		return nil, errors.Join(err, pubsub.Close())
	}

	auditStore := messaging.NewDomainAuditStore()
	router, err := messaging.NewRouter(
		pubsub,
		pubsub,
		cmdBus,
		auditStore,
		messaging.RouterConfig{
			Logger:          logger,
			MaxRetries:      2,
			InitialInterval: 5 * time.Millisecond,
			MaxInterval:     25 * time.Millisecond,
		},
	)
	if err != nil {
		return nil, errors.Join(err, pubsub.Close())
	}

	return &wiredApp{
		commands:   cmdBus,
		queries:    qBus,
		pubsub:     pubsub,
		router:     router,
		forwarder:  forwarder,
		auditStore: auditStore,
		db:         db,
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

func mapOutboundIntegration(orderID string, ev any) (eventName string, msg proto.Message, err error) {
	mapped, err := acl.MapDomainEventToIntegration(orderID, ev)
	if err != nil {
		return "", nil, err
	}
	return mapped.EventName, mapped.Message, nil
}

func newCommandBus(db *infrapersistence.MemoryDB, extraOpts ...command.BusOption) (*command.Bus, error) {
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
		command.WithErrorClassifier(classifyDomainError),
		command.WithOnRejected(func(ctx context.Context, rejected any, err error) {
			fmt.Printf("Command rejected: trace_id=%s command_type=%T err=%v\n",
				cqrs.TraceIDFromContext(ctx), rejected, err)
		}),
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
	orders, err := infrapersistence.NewOutboxOrderAdapter(
		db,
		decider,
		infrapersistence.OutboxTopics{
			DomainEvents:      messaging.TopicDomainEvents,
			IntegrationEvents: messaging.TopicIntegrationEvents,
		},
		mapOutboundIntegration,
	)
	if err != nil {
		return nil, err
	}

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
