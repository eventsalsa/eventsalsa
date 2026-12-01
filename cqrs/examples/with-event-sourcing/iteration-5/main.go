// Package main runs Event-Sourced Iteration 5: write-side snapshots, an outbox-free
// eventsalsa/consumer.Reactor relay into Watermill, and an async policy worker dispatching
// RequestOrderFulfillment with end-to-end causal propagation.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
	"uuid"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/bootstrap"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/commands"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/config"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/queries"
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
		return nil, nil, fmt.Errorf("timed out waiting for consumer relay assignment: %w", ctx.Err())
	}
	return rCh, dCh, nil
}

func waitUntilFulfilled(
	ctx context.Context,
	qBus *query.Bus,
	orderID string,
) (*queries.OrderOverview, error) {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		view, err := query.Execute[*queries.OrderOverview](
			ctx,
			qBus,
			&queries.GetOrderOverview{OrderId: orderID},
		)
		if err == nil && view.GetStatus() == "FULFILLMENT_REQUESTED" {
			return view, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("timed out waiting for async fulfillment projection: %w", ctx.Err())
		case <-ticker.C:
		}
	}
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

	routerErrCh, daemonErrCh, err := startBackgroundPipelines(runCtx, app)
	if err != nil {
		return err
	}

	orderID := "ord-" + uuid.New().String()[:8]
	reqCtx := cqrs.WithTraceID(runCtx, "trace-"+uuid.New().String()[:8])

	if dispatchErr := app.Commands.Dispatch(reqCtx, &commands.PlaceOrder{
		OrderId:    orderID,
		CustomerId: "cust-42",
		TotalCents: 10000,
	}); dispatchErr != nil {
		return dispatchErr
	}
	if dispatchErr := app.Commands.Dispatch(reqCtx, &commands.AddOrderItem{
		OrderId:   orderID,
		Sku:       "sku-salsa",
		UnitCents: 2500,
		Quantity:  2,
	}); dispatchErr != nil {
		return dispatchErr
	}
	if dispatchErr := app.Commands.Dispatch(reqCtx, &commands.AddOrderItem{
		OrderId:   orderID,
		Sku:       "sku-chips",
		UnitCents: 1900,
		Quantity:  1,
	}); dispatchErr != nil {
		return dispatchErr
	}
	if dispatchErr := app.Commands.Dispatch(reqCtx, &commands.ConfirmOrder{OrderId: orderID}); dispatchErr != nil {
		return dispatchErr
	}

	// Consumer Reactor relays OrderConfirmed -> Watermill -> fulfillment policy -> RequestOrderFulfillment.
	view, err := waitUntilFulfilled(runCtx, app.Queries, orderID)
	if err != nil {
		return err
	}
	fmt.Printf(
		"Async choreography completed: order_id=%s status=%s item_count=%d total_cents=%d version=%d\n",
		view.GetOrderId(),
		view.GetStatus(),
		view.GetItemCount(),
		view.GetTotalCents(),
		view.GetVersion(),
	)

	cancel()
	if rErr := <-routerErrCh; rErr != nil && !errors.Is(rErr, context.Canceled) {
		return rErr
	}
	if dErr := <-daemonErrCh; dErr != nil && !errors.Is(dErr, context.Canceled) {
		return dErr
	}
	return nil
}

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
