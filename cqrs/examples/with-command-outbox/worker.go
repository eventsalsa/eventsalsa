package commandoutbox

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/components/forwarder"
	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/consumer"
	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/cqrs/command"
)

// ShouldRetrySubscriberError reports whether a subscriber handler error is worth
// retrying. It exempts context cancellations, deadline expirations, command
// rejections, and consumer/failure permanent errors.
func ShouldRetrySubscriberError(err error) bool {
	return !errors.Is(err, context.Canceled) &&
		!errors.Is(err, context.DeadlineExceeded) &&
		!command.IsRejected(err) &&
		!failure.IsPermanent(err)
}

// WorkerConfig wires a subscriber Watermill Router, an isolated SQL outbox
// forwarder, and an optional consumer.Daemon into a single runnable lifecycle.
type WorkerConfig struct {
	ForwarderSub   message.Subscriber
	ForwarderPub   message.Publisher
	Logger         watermill.LoggerAdapter
	Router         *message.Router
	Daemon         *consumer.Daemon
	ForwarderTopic string
	HandlerName    string
}

// Worker owns the coordinated startup and graceful shutdown of the subscriber
// Router, an isolated forwarder Router (free of subscriber poison/retry
// middlewares), and an optional consumer.Daemon.
type Worker struct {
	router          *message.Router
	forwarderRouter *message.Router
	daemon          *consumer.Daemon
}

// NewWorker creates an isolated Router for forwarder.NewForwarder (when
// ForwarderSub and ForwarderPub are configured) so global subscriber middlewares
// never wrap outbox forwarding, and returns a runnable Worker ready for Run(ctx).
func NewWorker(cfg *WorkerConfig) (*Worker, error) {
	if cfg == nil || cfg.Router == nil {
		return nil, errors.New("commandoutbox worker: router is required")
	}
	logger := cfg.Logger
	if logger == nil {
		logger = watermill.NopLogger{}
	}

	var fwdRouter *message.Router
	if cfg.ForwarderSub != nil && cfg.ForwarderPub != nil {
		topic := cfg.ForwarderTopic
		if topic == "" {
			topic = OutboxTopic
		}
		handlerName := cfg.HandlerName
		if handlerName == "" {
			handlerName = "outbox_forwarder"
		}
		var err error
		fwdRouter, err = message.NewRouter(message.RouterConfig{}, logger)
		if err != nil {
			return nil, fmt.Errorf("commandoutbox worker: create forwarder router: %w", err)
		}
		if _, err := forwarder.NewForwarder(
			cfg.ForwarderSub,
			cfg.ForwarderPub,
			logger,
			forwarder.Config{
				ForwarderTopic: topic,
				HandlerName:    handlerName,
				Router:         fwdRouter,
			},
		); err != nil {
			return nil, fmt.Errorf("commandoutbox worker: create forwarder: %w", err)
		}
	}
	return &Worker{
		router:          cfg.Router,
		forwarderRouter: fwdRouter,
		daemon:          cfg.Daemon,
	}, nil
}

// Run starts the subscriber Router, isolated forwarder Router, and optional
// consumer.Daemon, stopping all cleanly when ctx is canceled (for example via
// signal.NotifyContext).
func (w *Worker) Run(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	errCh := make(chan error, 3)

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := w.router.Run(runCtx); err != nil && !errors.Is(err, context.Canceled) {
			errCh <- fmt.Errorf("router: %w", err)
			cancel()
		}
	}()

	if w.forwarderRouter != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := w.forwarderRouter.Run(runCtx); err != nil && !errors.Is(err, context.Canceled) {
				errCh <- fmt.Errorf("forwarder router: %w", err)
				cancel()
			}
		}()
	}

	if w.daemon != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := w.daemon.Start(runCtx); err != nil && !errors.Is(err, context.Canceled) {
				errCh <- fmt.Errorf("consumer daemon: %w", err)
				cancel()
			}
		}()
	}

	wg.Wait()
	close(errCh)

	var combined error
	for err := range errCh {
		combined = errors.Join(combined, err)
	}
	return combined
}

// WaitReady blocks until the subscriber router, forwarder router (when
// configured), and consumer.Daemon (when configured) are ready.
func (w *Worker) WaitReady(ctx context.Context) error {
	select {
	case <-w.router.Running():
	case <-ctx.Done():
		return ctx.Err()
	}
	if w.forwarderRouter != nil {
		select {
		case <-w.forwarderRouter.Running():
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if w.daemon != nil {
		return w.daemon.WaitReady(ctx)
	}
	return nil
}
