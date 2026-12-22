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
)

// WorkerConfig wires a Watermill Router, SQL outbox forwarder, and
// consumer.Daemon into a single runnable lifecycle matching cmd/worker rules.
type WorkerConfig struct {
	ForwarderSub   message.Subscriber
	ForwarderPub   message.Publisher
	Logger         watermill.LoggerAdapter
	Router         *message.Router
	Daemon         *consumer.Daemon
	ForwarderTopic string
	HandlerName    string
}

// Worker owns the coordinated startup and graceful shutdown of a Watermill
// Router (including its outbox forwarder) and an optional consumer.Daemon.
type Worker struct {
	router *message.Router
	daemon *consumer.Daemon
}

// NewWorker attaches forwarder.NewForwarder onto cfg.Router and returns a
// runnable Worker ready for Run(ctx).
func NewWorker(cfg *WorkerConfig) (*Worker, error) {
	if cfg == nil || cfg.Router == nil {
		return nil, errors.New("commandoutbox worker: router is required")
	}
	logger := cfg.Logger
	if logger == nil {
		logger = watermill.NopLogger{}
	}
	if cfg.ForwarderSub != nil && cfg.ForwarderPub != nil {
		topic := cfg.ForwarderTopic
		if topic == "" {
			topic = OutboxTopic
		}
		handlerName := cfg.HandlerName
		if handlerName == "" {
			handlerName = "outbox_forwarder"
		}
		if _, err := forwarder.NewForwarder(
			cfg.ForwarderSub,
			cfg.ForwarderPub,
			logger,
			forwarder.Config{
				ForwarderTopic: topic,
				HandlerName:    handlerName,
				Router:         cfg.Router,
			},
		); err != nil {
			return nil, fmt.Errorf("commandoutbox worker: create forwarder: %w", err)
		}
	}
	return &Worker{
		router: cfg.Router,
		daemon: cfg.Daemon,
	}, nil
}

// Run starts the Watermill Router and optional consumer.Daemon, stopping both
// cleanly when ctx is canceled (for example via signal.NotifyContext).
func (w *Worker) Run(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	errCh := make(chan error, 2)

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := w.router.Run(runCtx); err != nil && !errors.Is(err, context.Canceled) {
			errCh <- fmt.Errorf("router: %w", err)
			cancel()
		}
	}()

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

// WaitReady blocks until the router is running and (when configured) the
// consumer.Daemon completes startup initialization.
func (w *Worker) WaitReady(ctx context.Context) error {
	select {
	case <-w.router.Running():
	case <-ctx.Done():
		return ctx.Err()
	}
	if w.daemon != nil {
		return w.daemon.WaitReady(ctx)
	}
	return nil
}
