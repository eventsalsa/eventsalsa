// Package main demonstrates Non-Event-Sourced Iteration 4: dispatching Protobuf commands
// asynchronously through a Watermill Router with causal Observability propagation and PoisonQueue DLQ.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/commands"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/queries"
	"eventsalsa.dev/cqrs/query"
)

func waitUntilStatus(
	ctx context.Context,
	qBus *query.Bus,
	orderID string,
	wantStatus string,
) (*queries.OrderSummary, error) {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()

	for {
		summary, err := query.Execute[*queries.OrderSummary](
			ctx,
			qBus,
			&queries.GetOrderSummary{OrderId: orderID},
		)
		if err == nil && summary.GetStatus() == wantStatus {
			return summary, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("timed out waiting for order %s status %s: %w", orderID, wantStatus, ctx.Err())
		case <-ticker.C:
		}
	}
}

func startRouter(ctx context.Context, router *message.Router) (<-chan error, error) {
	routerErrCh := make(chan error, 1)
	go func() {
		routerErrCh <- router.Run(ctx)
	}()

	select {
	case <-router.Running():
		return routerErrCh, nil
	case rErr := <-routerErrCh:
		return nil, fmt.Errorf("router exited before running: %w", rErr)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func run(ctx context.Context) (retErr error) {
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	app, err := newApp(watermill.NopLogger{})
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := app.Close(); closeErr != nil {
			retErr = errors.Join(retErr, closeErr)
		}
	}()

	poisonCh, err := app.pubsub.Subscribe(runCtx, messaging.TopicOrdersPoison)
	if err != nil {
		return err
	}

	routerErrCh, err := startRouter(runCtx, app.router)
	if err != nil {
		return err
	}

	reqCtx := cqrs.WithTraceID(runCtx, "req-iteration4-1")

	// Valid async command: edge bus mints edge CommandID -> worker receives it as CausationID.
	if dispatchErr := app.edgeCommands.Dispatch(reqCtx, &commands.PlaceOrder{
		OrderId:    "ord-100",
		CustomerId: "cust-42",
		TotalCents: 14900,
	}); dispatchErr != nil {
		return dispatchErr
	}

	summary, err := waitUntilStatus(runCtx, app.queries, "ord-100", domain.StatusPending)
	if err != nil {
		return err
	}
	obs, _ := app.db.LastObservability("ord-100")
	fmt.Printf("Async worker projected PlaceOrder: order_id=%s status=%s total=%s trace=%s causation=%s cmd=%s\n",
		summary.GetOrderId(), summary.GetStatus(), summary.GetDisplayTotal(),
		obs.TraceID, obs.CausationID, obs.CommandID)

	// Valid cancel followed by a duplicate cancel that fails domain validation and lands on DLQ.
	if dispatchErr := app.edgeCommands.Dispatch(reqCtx, &commands.CancelOrder{
		OrderId: "ord-100",
		Reason:  "customer request",
	}); dispatchErr != nil {
		return dispatchErr
	}
	summary, err = waitUntilStatus(runCtx, app.queries, "ord-100", domain.StatusCanceled)
	if err != nil {
		return err
	}
	fmt.Printf("Async worker projected CancelOrder: order_id=%s status=%s total=%s\n",
		summary.GetOrderId(), summary.GetStatus(), summary.GetDisplayTotal())

	if dispatchErr := app.edgeCommands.Dispatch(reqCtx, &commands.CancelOrder{
		OrderId: "ord-100",
		Reason:  "duplicate click",
	}); dispatchErr != nil {
		return dispatchErr
	}

	var poisoned *message.Message
	select {
	case poisoned = <-poisonCh:
		poisoned.Ack()
	case <-runCtx.Done():
		return fmt.Errorf("timed out waiting for poisoned duplicate CancelOrder: %w", runCtx.Err())
	}
	fmt.Printf("Poison DLQ received rejected command: type=%s trace=%s reason=%q\n",
		poisoned.Metadata.Get(messaging.HeaderCommandType),
		poisoned.Metadata.Get(messaging.HeaderTraceID),
		poisoned.Metadata.Get(middleware.ReasonForPoisonedKey))

	cancel()
	if rErr := <-routerErrCh; rErr != nil && !errors.Is(rErr, context.Canceled) {
		return rErr
	}
	return nil
}

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
