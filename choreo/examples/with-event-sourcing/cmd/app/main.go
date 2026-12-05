// Command app runs the traced Event-Sourced Ordering + Payments example against PostgreSQL,
// exercises HTTP commands, async Watermill relays/policies, and projection updates, and writes
// choreography-trace.json, choreography-map.html, and PR diff artifacts into CHOREO_OUT_DIR.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/examples/with-event-sourcing/bootstrap"
	orderingdomain "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
	orderingqueries "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/queries"
	"eventsalsa.dev/choreo/viewer"
	"eventsalsa.dev/cqrs/query"
)

func run(ctx context.Context) (retErr error) {
	runCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	rec := choreo.NewRecorder()
	app, err := bootstrap.Open(
		runCtx,
		bootstrap.DatabaseURL(),
		watermill.NopLogger{},
		bootstrap.WithRecorder(rec),
	)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := app.Close(); closeErr != nil {
			retErr = errors.Join(retErr, closeErr)
		}
	}()

	srv := httptest.NewServer(app.HTTPHandler)
	defer srv.Close()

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
	// -> PaymentCaptured v1 -> PaymentPolicy -> ConfirmOrder -> FulfillmentPolicy -> RequestFulfillment.
	happyID := "ord-" + uuid.New().String()[:8]
	if flowErr := runOrderHTTPFlow(runCtx, srv.Client(), srv.URL, "happy-order", happyID, "cust-42", true); flowErr != nil {
		return flowErr
	}
	fulfilled, err := waitForSummaryStatus(runCtx, app.OrderingQueries, happyID, orderingdomain.StatusFulfillmentRequested)
	if err != nil {
		return err
	}
	fmt.Printf("Order fulfilled: id=%s status=%s total=%s carrier=%s\n",
		fulfilled.GetOrderId(), fulfilled.GetStatus(), fulfilled.GetDisplayTotal(), fulfilled.GetFulfillmentCarrier())

	// 2. Declined card path: OrderPlaced v1 -> CollectionPolicy -> PaymentDeclined v1 -> CancelOrder.
	declinedID := "ord-" + uuid.New().String()[:8]
	if flowErr := runOrderHTTPFlow(runCtx, srv.Client(), srv.URL, "declined-payment", declinedID, "cust-declined", true); flowErr != nil {
		return flowErr
	}
	canceled, err := waitForSummaryStatus(runCtx, app.OrderingQueries, declinedID, orderingdomain.StatusCanceled)
	if err != nil {
		return err
	}
	fmt.Printf("Order canceled:  id=%s status=%s reason=%q\n",
		canceled.GetOrderId(), canceled.GetStatus(), canceled.GetCancelReason())

	// 3. Domain rejection path: attempting to place an empty order returns 422 and records a rejected branch.
	emptyID := "ord-" + uuid.New().String()[:8]
	if err := runOrderHTTPFlow(runCtx, srv.Client(), srv.URL, "empty-order-rejected", emptyID, "cust-7", false); err != nil {
		return err
	}

	if err := awaitRawSteps(runCtx, rec, "FulfillmentRequested v1", "OrderCanceled v1"); err != nil {
		return err
	}

	cancel()
	if err := awaitShutdown(routerErrCh, orderingErrCh, paymentsErrCh); err != nil {
		return err
	}

	outDir := strings.TrimSpace(os.Getenv("CHOREO_OUT_DIR"))
	if outDir == "" {
		outDir = "artifacts"
	}
	return writeChoreoArtifacts(rec, outDir)
}

func runOrderHTTPFlow(
	ctx context.Context,
	client *http.Client,
	baseURL, flowKey, orderID, customerID string,
	withItems bool,
) error {
	if err := postFlowJSON(ctx, client, baseURL+"/orders", flowKey, map[string]any{
		"orderId":    orderID,
		"customerId": customerID,
	}, http.StatusCreated); err != nil {
		return err
	}
	if withItems {
		if err := postFlowJSON(ctx, client, baseURL+"/orders/"+orderID+"/items", flowKey, map[string]any{
			"sku":       "SKU-BOOT",
			"unitCents": 5000,
			"quantity":  2,
		}, http.StatusOK); err != nil {
			return err
		}
		return postFlowJSON(ctx, client, baseURL+"/orders/"+orderID+"/place", flowKey, nil, http.StatusAccepted)
	}
	return postFlowJSON(ctx, client, baseURL+"/orders/"+orderID+"/place", flowKey, nil, http.StatusUnprocessableEntity)
}

func postFlowJSON(
	ctx context.Context,
	client *http.Client,
	url, flowKey string,
	body any,
	wantStatus int,
) error {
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
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(choreo.HeaderFlow, flowKey)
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

func writeChoreoArtifacts(rec *choreo.Recorder, outDir string) error {
	snapHead, err := rec.Compile()
	if err != nil {
		return err
	}
	if writeErr := choreo.WriteSnapshotFile(filepath.Join(outDir, "choreography-trace.json"), snapHead); writeErr != nil {
		return writeErr
	}
	if renderErr := viewer.RenderSnapshotFile(
		filepath.Join(outDir, "choreography-map.html"),
		snapHead,
		viewer.Options{BundleAssets: true},
	); renderErr != nil {
		return renderErr
	}

	snapBase, err := choreo.Canonicalize(filterBaselineRawNodes(rec.RawNodes()))
	if err != nil {
		return err
	}
	d, err := diff.Compare(snapBase, snapHead, diff.WithRefs("main", "feat/fulfillment"))
	if err != nil {
		return err
	}
	if err := writeDiffArtifacts(outDir, d); err != nil {
		return err
	}
	fmt.Printf("Wrote choreography artifacts to %s (nodes=%d flows=%d touchedFlows=%d)\n",
		outDir, len(snapHead.Nodes), len(snapHead.Flows), d.Summary.TouchedFlows)
	return nil
}

func writeDiffArtifacts(outDir string, d *diff.ChoreographyDiff) error {
	if err := diff.WriteDiffFile(filepath.Join(outDir, "choreography-diff.json"), d); err != nil {
		return err
	}
	// #nosec G304 -- example output directory configured by caller
	//nolint:gosec // G304: example output directory configured by caller
	if err := os.WriteFile(filepath.Join(outDir, "choreography-diff.md"), []byte(diff.RenderMarkdown(d)), 0o600); err != nil {
		return err
	}
	return viewer.RenderDiffFile(
		filepath.Join(outDir, "choreography-diff.html"),
		d,
		viewer.Options{BundleAssets: true},
	)
}

func filterBaselineRawNodes(raw []choreo.RawNode) []choreo.RawNode {
	dropped := map[string]bool{}
	changed := true
	for changed {
		changed = false
		for i := range raw {
			n := &raw[i]
			if !dropped[n.ID] && (isPostBaselineStep(n) || dropped[n.ParentID]) {
				dropped[n.ID] = true
				changed = true
			}
		}
	}
	out := make([]choreo.RawNode, 0, len(raw))
	for i := range raw {
		if !dropped[raw[i].ID] {
			out = append(out, raw[i])
		}
	}
	return out
}

func isPostBaselineStep(n *choreo.RawNode) bool {
	if n.FlowKey == "empty-order-rejected" && n.Name == "PlaceOrder" {
		return true
	}
	switch n.Name {
	case "FulfillmentPolicy", "RequestFulfillment", "FulfillmentRequested", "FulfillmentRequested Outbound ACL", "FulfillmentRequested v1":
		return true
	default:
		return false
	}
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

func awaitRawSteps(ctx context.Context, rec *choreo.Recorder, names ...string) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		raw := rec.RawNodes()
		seen := make(map[string]bool, len(names))
		for i := range raw {
			seen[raw[i].Name] = true
		}
		allSeen := true
		for _, name := range names {
			if !seen[name] {
				allSeen = false
				break
			}
		}
		if allSeen {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for choreography steps %v: %w", names, ctx.Err())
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
