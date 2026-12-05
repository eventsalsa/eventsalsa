// Command app runs Iteration 4 (Without Event Sourcing): PostgreSQL state persistence with
// Watermill SQL transactional outboxes integrating Ordering and Payments via domain policies.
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
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/bootstrap"
	orderingdomain "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingcommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/public/commands"
	orderingqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/public/queries"
	"eventsalsa.dev/cqrs/query"
)

func run(ctx context.Context) (retErr error) {
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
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
	select {
	case <-app.Router.Running():
	case rErr := <-routerErrCh:
		return fmt.Errorf("watermill router exited early: %w", rErr)
	case <-runCtx.Done():
		return runCtx.Err()
	}

	// 1. Happy path: PlaceOrder -> Payments CollectPayment -> PaymentCaptured -> ConfirmOrder -> RequestFulfillment.
	happyID := "ord-" + uuid.New().String()[:8]
	reqCtx := cqrs.WithTraceID(runCtx, "trace-"+happyID)
	if dispErr := app.OrderingCommands.Dispatch(reqCtx, &orderingcommands.PlaceOrder{
		OrderId:    happyID,
		CustomerId: "cust-42",
		TotalCents: 14900,
	}); dispErr != nil {
		return fmt.Errorf("place %s: %w", happyID, dispErr)
	}

	fulfilled, err := waitForSummaryStatus(runCtx, app.OrderingQueries, happyID, orderingdomain.StatusFulfillmentRequested)
	if err != nil {
		return err
	}
	fmt.Printf("Order fulfilled: id=%s customer=%q status=%s carrier=%s total=%s\n",
		fulfilled.GetOrderId(),
		fulfilled.GetCustomerName(),
		fulfilled.GetStatus(),
		fulfilled.GetFulfillmentCarrier(),
		fulfilled.GetDisplayTotal(),
	)

	// 2. Declined card path: PlaceOrder -> Payments PaymentDeclined -> Ordering PaymentPolicy -> CancelOrder.
	declinedID := "ord-" + uuid.New().String()[:8]
	declineCtx := cqrs.WithTraceID(runCtx, "trace-"+declinedID)
	if dispErr := app.OrderingCommands.Dispatch(declineCtx, &orderingcommands.PlaceOrder{
		OrderId:    declinedID,
		CustomerId: "cust-declined",
		TotalCents: 9900,
	}); dispErr != nil {
		return fmt.Errorf("place %s: %w", declinedID, dispErr)
	}

	canceled, err := waitForSummaryStatus(runCtx, app.OrderingQueries, declinedID, orderingdomain.StatusCanceled)
	if err != nil {
		return err
	}
	fmt.Printf("Order canceled:  id=%s customer=%q status=%s reason=%q total=%s\n",
		canceled.GetOrderId(),
		canceled.GetCustomerName(),
		canceled.GetStatus(),
		canceled.GetCancelReason(),
		canceled.GetDisplayTotal(),
	)

	cancel()
	if rErr := <-routerErrCh; rErr != nil && !errors.Is(rErr, context.Canceled) {
		return rErr
	}
	return nil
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
