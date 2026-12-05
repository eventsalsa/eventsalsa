//go:build integration

package witheventsourcing_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/examples/with-event-sourcing/bootstrap"
	orderingdomain "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
	orderingqueries "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/queries"
	"eventsalsa.dev/choreo/viewer"
	"eventsalsa.dev/cqrs/query"
)

func TestWithEventSourcing_ChoreoCaptureDiffAndHTML(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	pgContainer, err := postgres.Run(ctx,
		"postgres:17-alpine",
		postgres.WithDatabase("choreo_example_test"),
		postgres.WithUsername("postgres"),
		postgres.WithPassword("postgres"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	defer func() {
		if termErr := pgContainer.Terminate(context.Background()); termErr != nil {
			t.Logf("terminate postgres: %v", termErr)
		}
	}()

	dsn, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("connection string: %v", err)
	}

	rec := choreo.NewRecorder()
	app, err := bootstrap.Open(ctx, dsn, watermill.NopLogger{}, bootstrap.WithRecorder(rec))
	if err != nil {
		t.Fatalf("bootstrap.Open: %v", err)
	}
	defer func() {
		if cErr := app.Close(); cErr != nil {
			t.Errorf("app.Close: %v", cErr)
		}
	}()

	srv := httptest.NewServer(app.HTTPHandler)
	defer srv.Close()

	daemonCtx, stopDaemons := context.WithCancel(ctx)
	defer stopDaemons()

	errCh := make(chan error, 3)
	go func() { errCh <- app.Router.Run(daemonCtx) }()
	go func() { errCh <- app.OrderingDaemon.Start(daemonCtx) }()
	go func() { errCh <- app.PaymentsDaemon.Start(daemonCtx) }()

	select {
	case <-app.Router.Running():
	case <-ctx.Done():
		t.Fatal("timed out waiting for Watermill router")
	}
	if wErr := app.OrderingDaemon.WaitReady(ctx); wErr != nil {
		t.Fatalf("OrderingDaemon.WaitReady: %v", wErr)
	}
	if wErr := app.PaymentsDaemon.WaitReady(ctx); wErr != nil {
		t.Fatalf("PaymentsDaemon.WaitReady: %v", wErr)
	}

	// 1. Happy fulfilled order across Ordering -> Payments -> Ordering.
	happyID := "ord-" + uuid.New().String()[:8]
	dispatchHTTPOrder(ctx, t, srv.Client(), srv.URL, "happy-order", happyID, "cust-42", true)
	awaitOrderStatus(ctx, t, app.OrderingQueries, happyID, orderingdomain.StatusFulfillmentRequested)

	// 2. Payment declined path across Ordering -> Payments -> Ordering CancelOrder.
	declinedID := "ord-" + uuid.New().String()[:8]
	dispatchHTTPOrder(ctx, t, srv.Client(), srv.URL, "declined-payment", declinedID, "cust-declined", true)
	awaitOrderStatus(ctx, t, app.OrderingQueries, declinedID, orderingdomain.StatusCanceled)

	// 3. Domain validation rejection: PlaceOrder on an empty order.
	emptyID := "ord-" + uuid.New().String()[:8]
	dispatchHTTPOrder(ctx, t, srv.Client(), srv.URL, "empty-order-rejected", emptyID, "cust-7", false)

	// Wait for the async Ordering relay daemon to publish terminal integration contracts before stopping daemons.
	awaitRawSteps(ctx, t, rec, "FulfillmentRequested v1", "OrderCanceled v1")

	stopDaemons()
	for range 3 {
		if rErr := <-errCh; rErr != nil && !errors.Is(rErr, context.Canceled) {
			t.Fatalf("daemon/router error: %v", rErr)
		}
	}

	snapHead, err := rec.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	// Verify both bounded contexts, public root commands with HTTP entrypoint metadata, domain events,
	// projections, outbound/inbound ACLs, integration events, async policies, and rejected branch are captured.
	wantNodes := map[string]bool{
		"CreateOrder":                       false,
		"AddOrderItem":                      false,
		"PlaceOrder":                        false,
		"OrderPlaced":                       false,
		"OrderPlaced Outbound ACL":          false,
		"OrderPlaced v1":                    false,
		"OrderPlaced Inbound ACL":           false,
		"OrderConfirmed Outbound ACL":       false,
		"OrderConfirmed v1":                 false,
		"OrderCanceled Outbound ACL":        false,
		"OrderCanceled v1":                  false,
		"FulfillmentRequested Outbound ACL": false,
		"FulfillmentRequested v1":           false,
		"CollectionPolicy":                  false,
		"CollectPayment":                    false,
		"PaymentCaptured":                   false,
		"PaymentCaptured Outbound ACL":      false,
		"PaymentCaptured v1":                false,
		"PaymentCaptured Inbound ACL":       false,
		"PaymentDeclined":                   false,
		"PaymentDeclined Outbound ACL":      false,
		"PaymentDeclined v1":                false,
		"PaymentDeclined Inbound ACL":       false,
		"PaymentPolicy":                     false,
		"ConfirmOrder":                      false,
		"CancelOrder":                       false,
		"FulfillmentPolicy":                 false,
		"RequestFulfillment":                false,
		"FulfillmentRequested":              false,
		"ordering_order_summaries":          false,
	}
	var sawOutboundACL, sawInboundACL, sawIntegrationEvent bool
	entrypointsSeen := map[string]bool{}
	for _, n := range snapHead.Nodes {
		if n.Kind == "endpoint" {
			t.Fatalf("unexpected legacy endpoint node: %+v", n)
		}
		if _, ok := wantNodes[n.Name]; ok {
			wantNodes[n.Name] = true
		}
		if n.PublicCommand {
			if ep, ok := n.Metadata["entrypoint"].(string); ok && ep != "" {
				entrypointsSeen[ep] = true
			}
		}
		switch n.BoundaryRole {
		case choreo.BoundaryOutboundACL:
			sawOutboundACL = true
		case choreo.BoundaryInboundACL:
			sawInboundACL = true
		case choreo.BoundaryIntegrationEvent:
			sawIntegrationEvent = true
		default:
		}
	}
	for name, seen := range wantNodes {
		if !seen {
			t.Fatalf("missing expected choreography node %q", name)
		}
	}
	for _, wantEP := range []string{"POST /orders", "POST /orders/{id}/items", "POST /orders/{id}/place"} {
		if !entrypointsSeen[wantEP] {
			t.Fatalf("missing HTTP entrypoint metadata %q on public commands (got %+v)", wantEP, entrypointsSeen)
		}
	}
	if !sawOutboundACL || !sawInboundACL || !sawIntegrationEvent {
		t.Fatalf("expected outbound-acl (%v), inbound-acl (%v), and integration-event (%v) boundary nodes",
			sawOutboundACL, sawInboundACL, sawIntegrationEvent)
	}
	if len(snapHead.Flows) != 8 {
		t.Fatalf("expected 8 entrypoint flows across 3 scenarios, got %d (%+v)", len(snapHead.Flows), snapHead.Flows)
	}
	seenFlowKeys := map[string]bool{}
	var sawRejected bool
	for _, f := range snapHead.Flows {
		seenFlowKeys[f.FlowKey] = true
		if f.FlowKey == "empty-order-rejected" && f.Outcome == choreo.OutcomeRejected {
			sawRejected = true
		}
	}
	for _, key := range []string{"happy-order", "declined-payment", "empty-order-rejected"} {
		if !seenFlowKeys[key] {
			t.Fatalf("missing flow key %q in %+v", key, snapHead.Flows)
		}
	}
	if !sawRejected {
		t.Fatalf("expected rejected flow in empty-order-rejected scenario: %+v", snapHead.Flows)
	}

	// Compare a baseline before FulfillmentPolicy/empty-order rejection against head.
	raw := rec.RawNodes()
	dropped := map[string]bool{}
	changed := true
	for changed {
		changed = false
		for i := range raw {
			n := &raw[i]
			if dropped[n.ID] {
				continue
			}
			if (n.FlowKey == "empty-order-rejected" && n.Name == "PlaceOrder") ||
				n.Name == "FulfillmentPolicy" ||
				n.Name == "RequestFulfillment" ||
				n.Name == "FulfillmentRequested" ||
				n.Name == "FulfillmentRequested Outbound ACL" ||
				n.Name == "FulfillmentRequested v1" ||
				dropped[n.ParentID] {
				dropped[n.ID] = true
				changed = true
			}
		}
	}
	rawBase := make([]choreo.RawNode, 0, len(raw))
	for i := range raw {
		if !dropped[raw[i].ID] {
			rawBase = append(rawBase, raw[i])
		}
	}
	snapBase, err := choreo.Canonicalize(rawBase)
	if err != nil {
		t.Fatalf("Canonicalize baseline: %v", err)
	}

	d, err := diff.Compare(snapBase, snapHead, diff.WithRefs("main", "feat/fulfillment"))
	if err != nil {
		t.Fatalf("diff.Compare: %v", err)
	}
	if d.Summary.AddedNodes == 0 || d.Summary.RemovedNodes != 0 || d.Summary.TouchedFlows == 0 {
		t.Fatalf("expected pure-additive PR diff summary, got %+v", d.Summary)
	}
	if err := diff.Check(d, diff.CheckConfig{FailOnRemovedContracts: true}); err != nil {
		t.Fatalf("diff.Check: %v", err)
	}

	outDir := strings.TrimSpace(os.Getenv("CHOREO_ARTIFACT_DIR"))
	if outDir == "" {
		outDir = t.TempDir()
	}
	if err := choreo.WriteSnapshotFile(filepath.Join(outDir, "choreography-trace.json"), snapHead); err != nil {
		t.Fatalf("WriteSnapshotFile: %v", err)
	}
	if err := viewer.RenderSnapshotFile(
		filepath.Join(outDir, "choreography-map.html"),
		snapHead,
		viewer.Options{BundleAssets: true},
	); err != nil {
		t.Fatalf("RenderSnapshotFile: %v", err)
	}
	if err := diff.WriteDiffFile(filepath.Join(outDir, "choreography-diff.json"), d); err != nil {
		t.Fatalf("WriteDiffFile: %v", err)
	}
	// #nosec G304 -- test artifact dir
	//nolint:gosec // G304: test artifact dir
	if err := os.WriteFile(filepath.Join(outDir, "choreography-diff.md"), []byte(diff.RenderMarkdown(d)), 0o600); err != nil {
		t.Fatalf("WriteFile diff.md: %v", err)
	}
	if err := viewer.RenderDiffFile(
		filepath.Join(outDir, "choreography-diff.html"),
		d,
		viewer.Options{BundleAssets: true},
	); err != nil {
		t.Fatalf("RenderDiffFile: %v", err)
	}
}

func dispatchHTTPOrder(
	ctx context.Context,
	t *testing.T,
	client *http.Client,
	baseURL, flowKey, orderID, customerID string,
	withItems bool,
) {
	t.Helper()
	postJSON(ctx, t, client, baseURL+"/orders", flowKey, map[string]any{
		"orderId":    orderID,
		"customerId": customerID,
	}, http.StatusCreated)
	if withItems {
		postJSON(ctx, t, client, baseURL+"/orders/"+orderID+"/items", flowKey, map[string]any{
			"sku":       "SKU-BOOT",
			"unitCents": 5000,
			"quantity":  2,
		}, http.StatusOK)
		postJSON(ctx, t, client, baseURL+"/orders/"+orderID+"/place", flowKey, nil, http.StatusAccepted)
		return
	}
	postJSON(ctx, t, client, baseURL+"/orders/"+orderID+"/place", flowKey, nil, http.StatusUnprocessableEntity)
}

func postJSON(
	ctx context.Context,
	t *testing.T,
	client *http.Client,
	url, flowKey string,
	body any,
	wantStatus int,
) {
	t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal %s: %v", url, err)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(choreo.HeaderFlow, flowKey)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do POST %s: %v", url, err)
	}
	defer func() {
		if cErr := resp.Body.Close(); cErr != nil {
			t.Logf("close body: %v", cErr)
		}
	}()
	if resp.StatusCode != wantStatus {
		t.Fatalf("POST %s status = %d, want %d", url, resp.StatusCode, wantStatus)
	}
}

func awaitOrderStatus(
	ctx context.Context,
	t *testing.T,
	qBus *query.Bus,
	orderID, wantStatus string,
) {
	t.Helper()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		view, err := query.Execute[*orderingqueries.OrderSummary](
			ctx,
			qBus,
			&orderingqueries.GetOrderSummary{OrderId: orderID},
		)
		if err == nil && view.GetStatus() == wantStatus {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("order %s did not reach status %s: %v", orderID, wantStatus, ctx.Err())
		case <-ticker.C:
		}
	}
}

func awaitRawSteps(ctx context.Context, t *testing.T, rec *choreo.Recorder, names ...string) {
	t.Helper()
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
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for choreography steps %v: %v", names, ctx.Err())
		case <-ticker.C:
		}
	}
}
