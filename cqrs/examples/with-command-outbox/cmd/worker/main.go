// Command worker runs the standalone SQL outbox forwarder and Watermill subscriber
// router demonstrating isolated forwarding, per-handler poison/retry middleware,
// DisallowNestedCommandMiddleware, and WithStrictOpaqueDispatch.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/cqrs/command"
	commandoutbox "eventsalsa.dev/cqrs/examples/with-command-outbox"
)

const (
	// #nosec G101 -- local development example default DSN
	defaultDatabaseURL = "postgres://postgres:postgres@localhost:5432/eventsalsa?sslmode=disable" //nolint:gosec // local DSN
	defaultTopic       = "ordering.commands.place_order.v1"
	consumerGroup      = "ordering.outbox_forwarder"
)

type placeOrderCommand struct {
	OrderID string `json:"order_id"`
}

func databaseURL() string {
	if v := strings.TrimSpace(os.Getenv("DATABASE_URL")); v != "" {
		return v
	}
	return defaultDatabaseURL
}

func run(ctx context.Context) error {
	logger := watermill.NopLogger{}
	pool, err := pgxpool.New(ctx, databaseURL())
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	if schemaErr := commandoutbox.EnsureOutboxSchema(ctx, pool); schemaErr != nil {
		return fmt.Errorf("ensure outbox schema: %w", schemaErr)
	}

	bus, err := newCommandBus()
	if err != nil {
		return fmt.Errorf("init command bus: %w", err)
	}

	broker := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 64,
		Persistent:          true,
	}, logger)
	defer func() { _ = broker.Close() }()

	router, err := newSubscriberRouter(broker, bus, logger)
	if err != nil {
		return fmt.Errorf("init subscriber router: %w", err)
	}

	outboxSub, err := commandoutbox.NewOutboxSubscriber(
		pool,
		commandoutbox.OutboxTable,
		commandoutbox.OutboxOffsetsTable,
		consumerGroup,
		50*time.Millisecond,
		logger,
	)
	if err != nil {
		return fmt.Errorf("init outbox subscriber: %w", err)
	}

	worker, err := commandoutbox.NewWorker(&commandoutbox.WorkerConfig{
		Router:         router,
		ForwarderSub:   outboxSub,
		ForwarderPub:   broker,
		ForwarderTopic: commandoutbox.OutboxTopic,
		HandlerName:    consumerGroup,
		Logger:         logger,
	})
	if err != nil {
		return fmt.Errorf("init worker: %w", err)
	}
	return worker.Run(ctx)
}

func newCommandBus() (*command.Bus, error) {
	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		return nil, err
	}
	bus, err := command.NewBus(
		command.WithMiddleware(obsMW, command.DisallowNestedCommandMiddleware()),
		command.WithStrictOpaqueDispatch(func(_ context.Context, cmd any, dispErr error) {
			slog.Warn("command dispatch failed", "cmd_type", fmt.Sprintf("%T", cmd), "err", dispErr)
		}),
	)
	if err != nil {
		return nil, err
	}
	if regErr := command.Register(bus, command.Func[placeOrderCommand](func(_ context.Context, cmd placeOrderCommand) error {
		if strings.TrimSpace(cmd.OrderID) == "" {
			return command.Reject(errors.New("order_id is required"))
		}
		slog.Info("processed outbox command", "order_id", cmd.OrderID)
		return nil
	})); regErr != nil {
		return nil, regErr
	}
	return bus, nil
}

func newSubscriberRouter(
	broker *gochannel.GoChannel,
	bus *command.Bus,
	logger watermill.LoggerAdapter,
) (*message.Router, error) {
	router, err := message.NewRouter(message.RouterConfig{}, logger)
	if err != nil {
		return nil, err
	}
	poisonMW, err := middleware.PoisonQueueWithFilter(
		broker,
		commandoutbox.PoisonTopic,
		func(err error) bool { return err != nil },
	)
	if err != nil {
		return nil, err
	}
	retryMW := middleware.Retry{
		MaxRetries:      3,
		InitialInterval: 10 * time.Millisecond,
		MaxInterval:     100 * time.Millisecond,
		Multiplier:      2.0,
		Logger:          logger,
		ShouldRetry: func(p middleware.RetryParams) bool {
			return commandoutbox.ShouldRetrySubscriberError(p.Err)
		},
	}

	// Scope poison/retry/recoverer middlewares per subscriber handler so outbox
	// forwarding stays isolated on its own router.
	router.AddConsumerHandler("place_order_subscriber", defaultTopic, broker, func(msg *message.Message) error {
		var cmd placeOrderCommand
		if decErr := json.Unmarshal(msg.Payload, &cmd); decErr != nil {
			return failure.Permanent(decErr)
		}
		return bus.Dispatch(msg.Context(), cmd)
	}).AddMiddleware(poisonMW, retryMW.Middleware, middleware.Recoverer)
	return router, nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop()
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
