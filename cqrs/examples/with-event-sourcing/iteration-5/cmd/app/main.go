// Command app runs Iteration 5 (With Event Sourcing): Ordering and Payments persisted into
// isolated PostgreSQL schemas with snapshots, outbox-free consumer.Reactor relays, domain policies,
// and one shared Watermill Router.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/bootstrap"
	orderingdomain "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/public/commands"
	orderingqueries "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/public/queries"
	"eventsalsa.dev/cqrs/query"
)

func run(ctx context.Context) (retErr error) {
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	app, err := bootstrap.Open(runCtx, bootstrap.DatabaseURL(), watermill.NopLogger{})
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := app.Close(); closeErr != nil {
			retErr = errors.Join(retErr, closeErr)
		}
	}()

	routerErrCh := make(chan error, 1)
	go func() {
		routerErrCh <- app.Router.Run(runCtx)
	}()

	orderingErrCh := make(chan error, 1)
	go func() {
		orderingErrCh <- app.OrderingDaemon.Start(runCtx)
	}()

	paymentsErrCh := make(chan error, 1)
	go func() {
		paymentsErrCh <- app.PaymentsDaemon.Start(runCtx)
	}()

	if readyErr := waitReady(runCtx, app, routerErrCh, orderingErrCh, paymentsErrCh); readyErr != nil {
		return readyErr
	}

	// 1. Happy path: CreateOrder -> AddOrderItem x2 (v3 snapshot) -> PlaceOrder -> PaymentCaptured
	// -> ConfirmOrder -> RequestFulfillment (v6 snapshot).
	happyID := "ord-" + uuid.New().String()[:8]
	reqCtx := cqrs.WithTraceID(runCtx, "trace-"+happyID)
	for _, cmd := range []any{
		&orderingcommands.CreateOrder{OrderId: happyID, CustomerId: "cust-42"},
		&orderingcommands.AddOrderItem{OrderId: happyID, Sku: "SKU-BOOT", UnitCents: 5000, Quantity: 2},
		&orderingcommands.AddOrderItem{OrderId: happyID, Sku: "SKU-SOCK", UnitCents: 2450, Quantity: 2},
		&orderingcommands.PlaceOrder{OrderId: happyID},
	} {
		if dispErr := app.OrderingCommands.Dispatch(reqCtx, cmd); dispErr != nil {
			return fmt.Errorf("dispatch %T (%s): %w", cmd, happyID, dispErr)
		}
	}

	fulfilled, err := waitForSummaryStatus(runCtx, app.OrderingQueries, happyID, orderingdomain.StatusFulfillmentRequested)
	if err != nil {
		return err
	}
	fmt.Printf("Order fulfilled: id=%s customer=%q status=%s carrier=%s items=%d total=%s version=%d\n",
		fulfilled.GetOrderId(),
		fulfilled.GetCustomerName(),
		fulfilled.GetStatus(),
		fulfilled.GetFulfillmentCarrier(),
		fulfilled.GetItemCount(),
		fulfilled.GetDisplayTotal(),
		fulfilled.GetVersion(),
	)

	// 2. Declined card path: CreateOrder -> AddOrderItem -> PlaceOrder -> PaymentDeclined -> CancelOrder.
	declinedID := "ord-" + uuid.New().String()[:8]
	declineCtx := cqrs.WithTraceID(runCtx, "trace-"+declinedID)
	for _, cmd := range []any{
		&orderingcommands.CreateOrder{OrderId: declinedID, CustomerId: "cust-declined"},
		&orderingcommands.AddOrderItem{OrderId: declinedID, Sku: "SKU-COAT", UnitCents: 9900, Quantity: 1},
		&orderingcommands.PlaceOrder{OrderId: declinedID},
	} {
		if dispErr := app.OrderingCommands.Dispatch(declineCtx, cmd); dispErr != nil {
			return fmt.Errorf("dispatch %T (%s): %w", cmd, declinedID, dispErr)
		}
	}

	canceled, err := waitForSummaryStatus(runCtx, app.OrderingQueries, declinedID, orderingdomain.StatusCanceled)
	if err != nil {
		return err
	}
	fmt.Printf("Order canceled:  id=%s customer=%q status=%s reason=%q total=%s version=%d\n",
		canceled.GetOrderId(),
		canceled.GetCustomerName(),
		canceled.GetStatus(),
		canceled.GetCancelReason(),
		canceled.GetDisplayTotal(),
		canceled.GetVersion(),
	)

	cancel()
	return awaitShutdown(routerErrCh, orderingErrCh, paymentsErrCh)
}

func waitReady(
	ctx context.Context,
	app *bootstrap.App,
	routerErrCh, orderingErrCh, paymentsErrCh <-chan error,
) error {
	select {
	case <-app.Router.Running():
	case err := <-routerErrCh:
		return fmt.Errorf("watermill router exited early: %w", err)
	case <-ctx.Done():
		return fmt.Errorf("waiting for watermill router ready: %w", ctx.Err())
	}

	if err := waitDaemonReady(ctx, "ordering consumer daemon", app.OrderingDaemon.WaitReady, orderingErrCh); err != nil {
		return err
	}
	return waitDaemonReady(ctx, "payments consumer daemon", app.PaymentsDaemon.WaitReady, paymentsErrCh)
}

func waitDaemonReady(
	ctx context.Context,
	name string,
	waitFn func(context.Context) error,
	errCh <-chan error,
) error {
	if err := waitFn(ctx); err != nil {
		select {
		case runErr := <-errCh:
			if runErr != nil {
				return fmt.Errorf("%s exited early: %w", name, runErr)
			}
		default:
		}
		return fmt.Errorf("waiting for %s ready: %w", name, err)
	}
	return nil
}

func awaitShutdown(routerErrCh, orderingErrCh, paymentsErrCh <-chan error) error {
	var err error
	for _, ch := range []<-chan error{routerErrCh, orderingErrCh, paymentsErrCh} {
		if rErr := <-ch; rErr != nil && !errors.Is(rErr, context.Canceled) {
			err = errors.Join(err, rErr)
		}
	}
	return err
}

func waitForSummaryStatus(
	ctx context.Context,
	qBus *query.Bus,
	orderID, wantStatus string,
) (*orderingqueries.OrderSummary, error) {
	ticker := time.NewTicker(25 * time.Millisecond)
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

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
