// Package main runs a modular-monolith CQRS example without Event Sourcing where Ordering and
// Payments communicate via dual-append transactional outboxes, ACLs, and one shared Watermill Router.
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/ThreeDotsLabs/watermill"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/commands"
	orderingqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/queries"
	"eventsalsa.dev/cqrs/query"
)

func run(ctx context.Context) error {
	app, err := newApp(watermill.NopLogger{}, true)
	if err != nil {
		return fmt.Errorf("init app: %w", err)
	}
	defer func() {
		if closeErr := app.Close(); closeErr != nil {
			log.Printf("close app: %v", closeErr)
		}
	}()

	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	startRuntime(runCtx, app)

	// 1. Happy path: synchronous Ordering PlaceOrder -> dual outbox -> Payments captures -> Ordering confirms.
	reqCtx := cqrs.WithTraceID(runCtx, "req-iteration4-1")
	if dispErr := app.orderingCommands.Dispatch(reqCtx, &orderingcommands.PlaceOrder{
		OrderId:    "ord-100",
		CustomerId: "cust-42",
		TotalCents: 14900,
	}); dispErr != nil {
		return fmt.Errorf("place ord-100: %w", dispErr)
	}

	confirmed, err := waitForSummaryStatus(runCtx, app.orderingQueries, "ord-100", domain.StatusConfirmed)
	if err != nil {
		return fmt.Errorf("await ord-100 confirmation: %w", err)
	}
	fmt.Printf("Order confirmed: id=%s customer=%q status=%s total=%s\n",
		confirmed.GetOrderId(), confirmed.GetCustomerName(), confirmed.GetStatus(), confirmed.GetDisplayTotal())

	// 2. Declined path: Ordering PlaceOrder -> Payments emits PaymentFailed -> Ordering cancels -> async projection.
	declineCtx := cqrs.WithTraceID(runCtx, "req-iteration4-2")
	if dispErr := app.orderingCommands.Dispatch(declineCtx, &orderingcommands.PlaceOrder{
		OrderId:    "ord-101",
		CustomerId: "cust-declined",
		TotalCents: 9900,
	}); dispErr != nil {
		return fmt.Errorf("place ord-101: %w", dispErr)
	}

	canceled, err := waitForSummaryStatus(runCtx, app.orderingQueries, "ord-101", domain.StatusCanceled)
	if err != nil {
		return fmt.Errorf("await ord-101 cancellation: %w", err)
	}
	fmt.Printf("Order canceled: id=%s customer=%q status=%s reason=%q\n",
		canceled.GetOrderId(), canceled.GetCustomerName(), canceled.GetStatus(), canceled.GetCancelReason())
	return nil
}

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func startRuntime(ctx context.Context, app *wiredApp) {
	go func() {
		if err := app.router.Run(ctx); err != nil && ctx.Err() == nil {
			log.Printf("router stopped: %v", err)
		}
	}()
	select {
	case <-app.router.Running():
	case <-ctx.Done():
		log.Fatal("timed out waiting for Watermill router")
	}

	go func() {
		if err := app.orderForwarder.Run(ctx); err != nil && ctx.Err() == nil {
			log.Printf("ordering forwarder stopped: %v", err)
		}
	}()
	go func() {
		if err := app.paymentForwarder.Run(ctx); err != nil && ctx.Err() == nil {
			log.Printf("payments forwarder stopped: %v", err)
		}
	}()
}

func waitForSummaryStatus(
	ctx context.Context,
	qBus *query.Bus,
	orderID, wantStatus string,
) (*orderingqueries.OrderSummary, error) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		view, err := query.Execute[*orderingqueries.OrderSummary](
			ctx,
			qBus,
			&orderingqueries.GetOrderSummary{OrderId: orderID},
		)
		if err == nil && view.GetStatus() == wantStatus {
			return view, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("order %s did not reach status %s: %w", orderID, wantStatus, ctx.Err())
		case <-ticker.C:
		}
	}
}
