// Package main runs Event-Sourced Iteration 5: a two-module (Ordering + Payments) modular
// monolith with eventmap-gen + PostgreSQL event stores, snapshot compression, consumer.Reactor
// outbox-free relays, unified PoisonQueue DLQ handling, and one shared Watermill Router.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/bootstrap"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/config"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/messaging"
	orderingcommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/ordering/commands"
	orderingqueries "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/ordering/queries"
	paymentscommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/payments/commands"
	"eventsalsa.dev/cqrs/query"
)

func startBackgroundPipelines(
	ctx context.Context,
	app *bootstrap.App,
) (routerErrCh, daemonErrCh <-chan error, err error) {
	rCh := make(chan error, 1)
	go func() {
		rCh <- app.Router.Run(ctx)
	}()

	select {
	case <-app.Router.Running():
	case rErr := <-rCh:
		return nil, nil, fmt.Errorf("watermill router exited early: %w", rErr)
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}

	dCh := make(chan error, 1)
	go func() {
		dCh <- app.Consumer.Start(ctx)
	}()

	select {
	case <-app.RelayReady:
	case dErr := <-dCh:
		return nil, nil, fmt.Errorf("consumer daemon exited before ready: %w", dErr)
	case <-ctx.Done():
		return nil, nil, fmt.Errorf("timed out waiting for consumer relay assignments: %w", ctx.Err())
	}
	return rCh, dCh, nil
}

func waitUntilFulfilled(
	ctx context.Context,
	qBus *query.Bus,
	orderID string,
) (*orderingqueries.OrderOverview, error) {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		view, err := query.Execute[*orderingqueries.OrderOverview](
			ctx,
			qBus,
			&orderingqueries.GetOrderOverview{OrderId: orderID},
		)
		if err == nil && view.GetStatus() == "FULFILLMENT_REQUESTED" {
			return view, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("timed out waiting for fulfillment overview: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func collectEventNames(ctx context.Context, ch <-chan *message.Message, count int) ([]string, error) {
	names := make([]string, 0, count)
	for len(names) < count {
		select {
		case msg := <-ch:
			msg.Ack()
			names = append(names, msg.Metadata.Get(messaging.HeaderEventType))
		case <-ctx.Done():
			return nil, fmt.Errorf("timed out collecting %d integration events (got %v): %w", count, names, ctx.Err())
		}
	}
	return names, nil
}

func waitErr(ch <-chan error) error {
	err := <-ch
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func run(ctx context.Context) (retErr error) {
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cfg, err := config.LoadEnv()
	if err != nil {
		return err
	}

	app, err := bootstrap.Open(runCtx, cfg)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := app.Close(); closeErr != nil {
			retErr = errors.Join(retErr, closeErr)
		}
	}()

	integrationCh, err := app.PubSub.Subscribe(runCtx, cfg.Messaging.OrderingEventsTopic)
	if err != nil {
		return err
	}

	routerErrCh, daemonErrCh, err := startBackgroundPipelines(runCtx, app)
	if err != nil {
		return err
	}

	orderID := "ord-" + uuid.New().String()[:8]
	traceID := "trace-" + uuid.New().String()[:8]
	reqCtx := cqrs.WithTraceID(runCtx, traceID)

	// 1. Ordering synchronously places the order and adds line items (OrderItemAdded stays internal).
	for _, cmd := range []any{
		&orderingcommands.PlaceOrder{OrderId: orderID, CustomerId: "cust-42", TotalCents: 10000},
		&orderingcommands.AddOrderItem{OrderId: orderID, Sku: "sku-salsa", UnitCents: 2500, Quantity: 2},
		&orderingcommands.AddOrderItem{OrderId: orderID, Sku: "sku-chips", UnitCents: 1900, Quantity: 1},
	} {
		if dErr := app.OrderingCommands.Dispatch(reqCtx, cmd); dErr != nil {
			return dErr
		}
	}

	// 2. Payments synchronously captures funds -> event store + PaymentRelayReactor -> payments.events.v1.
	// 3. Ordering translates PaymentCaptured -> ConfirmOrder -> OrderConfirmed -> RequestOrderFulfillment.
	if dErr := app.PaymentsCommands.Dispatch(reqCtx, &paymentscommands.CapturePayment{
		PaymentId:   "pay-" + uuid.New().String()[:8],
		OrderId:     orderID,
		AmountCents: 16900,
	}); dErr != nil {
		return dErr
	}

	view, err := waitUntilFulfilled(runCtx, app.Queries, orderID)
	if err != nil {
		return err
	}
	publishedNames, err := collectEventNames(runCtx, integrationCh, 3)
	if err != nil {
		return err
	}

	fmt.Printf(
		"Full-circle choreography completed: order_id=%s status=%s total=%d ver=%d integration_events=%v\n",
		view.GetOrderId(),
		view.GetStatus(),
		view.GetTotalCents(),
		view.GetVersion(),
		publishedNames,
	)

	cancel()
	return errors.Join(waitErr(routerErrCh), waitErr(daemonErrCh))
}

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
