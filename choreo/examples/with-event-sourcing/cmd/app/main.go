// Command app runs the Event-Sourced Ordering + Payments example against PostgreSQL
// using pure application wiring without any choreo instrumentation.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"

	"eventsalsa.dev/choreo/examples/with-event-sourcing/bootstrap"
	apphttp "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/delivery/http"
	orderingqueries "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/queries"
	"eventsalsa.dev/cqrs/query"
)

const (
	statusCanceled             = "CANCELED"
	statusFulfillmentRequested = "FULFILLMENT_REQUESTED"
)

func run(ctx context.Context) (retErr error) {
	runCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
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

	secret := make([]byte, 32)
	if _, randErr := rand.Read(secret); randErr != nil {
		return randErr
	}
	auth, err := apphttp.NewTokenAuthority(secret)
	if err != nil {
		return err
	}
	customerToken, err := auth.Issue("demo-customer", apphttp.RoleCustomer)
	if err != nil {
		return err
	}

	baseURL, closeSrv, err := startHTTPServer(runCtx, apphttp.NewHandler(app.OrderingCommands, app.OrderingQueries, auth))
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := closeSrv(); closeErr != nil {
			retErr = errors.Join(retErr, closeErr)
		}
	}()
	httpClient := &http.Client{Timeout: 10 * time.Second}

	routerErrCh := make(chan error, 1)
	go func() { routerErrCh <- app.Router.Run(runCtx) }()
	orderingErrCh := make(chan error, 1)
	go func() { orderingErrCh <- app.OrderingDaemon.Start(runCtx) }()
	paymentsErrCh := make(chan error, 1)
	go func() { paymentsErrCh <- app.PaymentsDaemon.Start(runCtx) }()

	if readyErr := waitReady(runCtx, app, routerErrCh, orderingErrCh, paymentsErrCh); readyErr != nil {
		return readyErr
	}

	// 1. Happy path: POST /orders -> /items -> /place -> CollectionPolicy -> CollectPayment
	// -> PaymentCaptured -> PaymentPolicy -> ConfirmOrder -> FulfillmentPolicy -> RequestFulfillment.
	happyID := "ord-" + uuid.New().String()[:8]
	if flowErr := runOrderHTTPFlow(runCtx, httpClient, baseURL, customerToken, happyID, "cust-42", true); flowErr != nil {
		return flowErr
	}
	fulfilled, err := waitForSummaryStatus(runCtx, app.OrderingQueries, happyID, statusFulfillmentRequested)
	if err != nil {
		return err
	}
	fmt.Printf("Order fulfilled: id=%s status=%s total=%s carrier=%s\n",
		fulfilled.GetOrderId(), fulfilled.GetStatus(), fulfilled.GetDisplayTotal(), fulfilled.GetFulfillmentCarrier())

	// 2. Declined card path: OrderPlaced -> CollectionPolicy -> PaymentDeclined -> CancelOrder.
	declinedID := "ord-" + uuid.New().String()[:8]
	if flowErr := runOrderHTTPFlow(runCtx, httpClient, baseURL, customerToken, declinedID, "cust-declined", true); flowErr != nil {
		return flowErr
	}
	canceled, err := waitForSummaryStatus(runCtx, app.OrderingQueries, declinedID, statusCanceled)
	if err != nil {
		return err
	}
	fmt.Printf("Order canceled:  id=%s status=%s reason=%q\n",
		canceled.GetOrderId(), canceled.GetStatus(), canceled.GetCancelReason())

	// 3. Domain rejection path: attempting to place an empty order returns HTTP 422.
	emptyID := "ord-" + uuid.New().String()[:8]
	if err := runOrderHTTPFlow(runCtx, httpClient, baseURL, customerToken, emptyID, "cust-7", false); err != nil {
		return err
	}

	cancel()
	return awaitShutdown(routerErrCh, orderingErrCh, paymentsErrCh)
}

func startHTTPServer(ctx context.Context, handler http.Handler) (baseURL string, closeFn func() error, err error) {
	lc := net.ListenConfig{}
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	srvErrCh := make(chan error, 1)
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			srvErrCh <- serveErr
			return
		}
		srvErrCh <- nil
	}()
	return "http://" + ln.Addr().String(), func() error {
		return errors.Join(srv.Close(), <-srvErrCh)
	}, nil
}

func runOrderHTTPFlow(
	ctx context.Context,
	client *http.Client,
	baseURL, bearerToken, orderID, customerID string,
	withItems bool,
) error {
	if err := postJSON(ctx, client, bearerToken, baseURL+"/orders", map[string]any{
		"orderId":    orderID,
		"customerId": customerID,
	}, http.StatusCreated); err != nil {
		return err
	}
	if withItems {
		if err := postJSON(ctx, client, bearerToken, baseURL+"/orders/"+orderID+"/items", map[string]any{
			"sku":       "SKU-BOOT",
			"unitCents": 5000,
			"quantity":  2,
		}, http.StatusOK); err != nil {
			return err
		}
		return postJSON(ctx, client, bearerToken, baseURL+"/orders/"+orderID+"/place", nil, http.StatusAccepted)
	}
	return postJSON(ctx, client, bearerToken, baseURL+"/orders/"+orderID+"/place", nil, http.StatusUnprocessableEntity)
}

func postJSON(ctx context.Context, client *http.Client, bearerToken, url string, body any, wantStatus int) error {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		if cErr := resp.Body.Close(); cErr != nil {
			fmt.Fprintf(os.Stderr, "close response body: %v\n", cErr)
		}
	}()
	if resp.StatusCode != wantStatus {
		return fmt.Errorf("POST %s status = %d, want %d", url, resp.StatusCode, wantStatus)
	}
	return nil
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
