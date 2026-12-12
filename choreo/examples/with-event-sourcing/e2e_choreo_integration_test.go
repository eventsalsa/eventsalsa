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
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/diff"
	"eventsalsa.dev/choreo/examples/with-event-sourcing/bootstrap"
	apphttp "eventsalsa.dev/choreo/examples/with-event-sourcing/http"
	orderingdomain "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain"
	orderingpersistence "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/persistence"
	orderingprojections "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/projections"
	orderingreactors "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/reactors"
	orderingevents "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/events"
	orderingqueries "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/queries"
	paymentspersistence "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/persistence"
	paymentsreactors "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/reactors"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/choreo/viewer"
	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/query"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
	storepostgres "eventsalsa.dev/store/postgres"
)

type tracedTestApp struct {
	orderingQueries *query.Bus
	httpHandler     http.Handler
	router          *message.Router
	orderingDaemon  *consumer.Daemon
	paymentsDaemon  *consumer.Daemon
	pubsub          *gochannel.GoChannel
	pool            *pgxpool.Pool
}

func (a *tracedTestApp) Close() error {
	if a.orderingDaemon != nil {
		a.orderingDaemon.Stop()
	}
	if a.paymentsDaemon != nil {
		a.paymentsDaemon.Stop()
	}
	var err error
	if a.router != nil {
		err = errors.Join(err, a.router.Close())
	}
	if a.pubsub != nil {
		err = errors.Join(err, a.pubsub.Close())
	}
	if a.pool != nil {
		a.pool.Close()
	}
	return err
}

func openTracedTestApp(ctx context.Context, t *testing.T, dsn string, rec *choreo.Recorder) *tracedTestApp {
	t.Helper()

	pool, err := bootstrap.OpenPool(ctx, dsn)
	if err != nil {
		t.Fatalf("OpenPool: %v", err)
	}

	orderingRawStore := storepostgres.NewStore(orderingpersistence.NewStoreConfig())
	orderingSnaps := snapshotpostgres.NewStore(snapshotpostgres.NewStoreConfig(
		snapshotpostgres.WithSnapshotsTable(orderingpersistence.SnapshotsTable),
	))
	orderAdapter, err := orderingpersistence.NewOrderAdapter(
		pool,
		trace.WrapEventStore(rec, "ordering", orderingRawStore),
		orderingSnaps,
		trace.WrapInlineProjection(
			rec,
			"ordering",
			"ordering.order_summaries",
			&orderingprojections.OrderSummaryProjection{},
		),
	)
	if err != nil {
		pool.Close()
		t.Fatalf("NewOrderAdapter: %v", err)
	}
	orderingCmds, err := bootstrap.NewOrderingCommandBus(orderAdapter, trace.CommandMiddleware(rec, "ordering"))
	if err != nil {
		pool.Close()
		t.Fatalf("NewOrderingCommandBus: %v", err)
	}
	orderingQs, err := bootstrap.NewOrderingQueryBus(pool)
	if err != nil {
		pool.Close()
		t.Fatalf("NewOrderingQueryBus: %v", err)
	}

	paymentsRawStore := storepostgres.NewStore(paymentspersistence.NewStoreConfig())
	paymentAdapter, err := paymentspersistence.NewPaymentAdapter(
		pool,
		trace.WrapEventStore(rec, "payments", paymentsRawStore),
	)
	if err != nil {
		pool.Close()
		t.Fatalf("NewPaymentAdapter: %v", err)
	}
	paymentsCmds, err := bootstrap.NewPaymentsCommandBus(paymentAdapter, trace.CommandMiddleware(rec, "payments"))
	if err != nil {
		pool.Close()
		t.Fatalf("NewPaymentsCommandBus: %v", err)
	}

	logger := watermill.NopLogger{}
	pubsub := bootstrap.NewPubSub(logger)
	router, err := bootstrap.NewRouter(pubsub, logger)
	if err != nil {
		_ = pubsub.Close()
		pool.Close()
		t.Fatalf("NewRouter: %v", err)
	}
	router.AddMiddleware(traceRouterMiddleware(rec))
	if regErr := bootstrap.RegisterMessagingRoutes(router, pubsub, orderingCmds, paymentsCmds); regErr != nil {
		_ = router.Close()
		_ = pubsub.Close()
		pool.Close()
		t.Fatalf("RegisterMessagingRoutes: %v", regErr)
	}

	orderingPub := wrapWatermillPublisher(rec, "ordering", pubsub)
	orderingRelay, err := orderingreactors.NewEventRelay(orderingPub)
	if err != nil {
		_ = router.Close()
		_ = pubsub.Close()
		pool.Close()
		t.Fatalf("ordering NewEventRelay: %v", err)
	}
	orderingDaemon, err := bootstrap.NewOrderingConsumerDaemon(
		pool,
		orderingRawStore,
		trace.WrapReactor(rec, "ordering", orderingRelay, trace.WithReactorAsRelay()),
		orderingreactors.NewPoisonHandler(orderingPub, bootstrap.TopicPoison),
	)
	if err != nil {
		_ = router.Close()
		_ = pubsub.Close()
		pool.Close()
		t.Fatalf("NewOrderingConsumerDaemon: %v", err)
	}

	paymentsPub := wrapWatermillPublisher(rec, "payments", pubsub)
	paymentsRelay, err := paymentsreactors.NewEventRelay(paymentsPub)
	if err != nil {
		_ = router.Close()
		_ = pubsub.Close()
		pool.Close()
		t.Fatalf("payments NewEventRelay: %v", err)
	}
	paymentsDaemon, err := bootstrap.NewPaymentsConsumerDaemon(
		pool,
		paymentsRawStore,
		trace.WrapReactor(rec, "payments", paymentsRelay, trace.WithReactorAsRelay()),
		paymentsreactors.NewPoisonHandler(paymentsPub, bootstrap.TopicPoison),
	)
	if err != nil {
		_ = router.Close()
		_ = pubsub.Close()
		pool.Close()
		t.Fatalf("NewPaymentsConsumerDaemon: %v", err)
	}

	return &tracedTestApp{
		orderingQueries: orderingQs,
		httpHandler:     withTestFlowHeader(apphttp.NewHandler(orderingCmds, orderingQs)),
		router:          router,
		orderingDaemon:  orderingDaemon,
		paymentsDaemon:  paymentsDaemon,
		pubsub:          pubsub,
		pool:            pool,
	}
}

const headerTestFlow = "X-Test-Flow"

func withTestFlowHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fk := strings.TrimSpace(r.Header.Get(headerTestFlow)); fk != "" {
			r = r.WithContext(choreo.WithFlowKey(r.Context(), fk))
		}
		next.ServeHTTP(w, r)
	})
}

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
	app := openTracedTestApp(ctx, t, dsn, rec)
	defer func() {
		if cErr := app.Close(); cErr != nil {
			t.Errorf("app.Close: %v", cErr)
		}
	}()

	fulfilledCh, err := app.pubsub.Subscribe(ctx, orderingevents.FulfillmentRequestedTopic)
	if err != nil {
		t.Fatalf("subscribe fulfillment requested: %v", err)
	}
	canceledCh, err := app.pubsub.Subscribe(ctx, orderingevents.OrderCanceledTopic)
	if err != nil {
		t.Fatalf("subscribe order canceled: %v", err)
	}

	srv := httptest.NewServer(app.httpHandler)
	defer srv.Close()

	daemonCtx, stopDaemons := context.WithCancel(ctx)
	defer stopDaemons()

	errCh := make(chan error, 3)
	go func() { errCh <- app.router.Run(daemonCtx) }()
	go func() { errCh <- app.orderingDaemon.Start(daemonCtx) }()
	go func() { errCh <- app.paymentsDaemon.Start(daemonCtx) }()

	select {
	case <-app.router.Running():
	case <-ctx.Done():
		t.Fatal("timed out waiting for Watermill router")
	}
	if wErr := app.orderingDaemon.WaitReady(ctx); wErr != nil {
		t.Fatalf("orderingDaemon.WaitReady: %v", wErr)
	}
	if wErr := app.paymentsDaemon.WaitReady(ctx); wErr != nil {
		t.Fatalf("paymentsDaemon.WaitReady: %v", wErr)
	}

	// 1. Happy fulfilled order across Ordering -> Payments -> Ordering.
	happyID := "ord-" + uuid.New().String()[:8]
	dispatchHTTPOrder(ctx, t, srv.Client(), srv.URL, "happy-order", happyID, "cust-42", true)
	awaitOrderStatus(ctx, t, app.orderingQueries, happyID, orderingdomain.StatusFulfillmentRequested)

	// 2. Payment declined path across Ordering -> Payments -> Ordering CancelOrder.
	declinedID := "ord-" + uuid.New().String()[:8]
	dispatchHTTPOrder(ctx, t, srv.Client(), srv.URL, "declined-payment", declinedID, "cust-declined", true)
	awaitOrderStatus(ctx, t, app.orderingQueries, declinedID, orderingdomain.StatusCanceled)

	// 3. Domain validation rejection: PlaceOrder on an empty order.
	emptyID := "ord-" + uuid.New().String()[:8]
	dispatchHTTPOrder(ctx, t, srv.Client(), srv.URL, "empty-order-rejected", emptyID, "cust-7", false)

	// Verify outbound broker delivery for async terminal events before stopping daemons.
	awaitOrderIntegrationEvent(ctx, t, fulfilledCh, &orderingevents.FulfillmentRequested{}, happyID)
	awaitOrderIntegrationEvent(ctx, t, canceledCh, &orderingevents.OrderCanceled{}, declinedID)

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

	// Verify both bounded contexts, command-rooted flows (no HTTP entrypoint coupling), domain events,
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
	publicCommands := map[string]bool{}
	for _, n := range snapHead.Nodes {
		if n.Kind == "endpoint" {
			t.Fatalf("unexpected legacy endpoint node: %+v", n)
		}
		if _, hasEP := n.Metadata["entrypoint"]; hasEP {
			t.Fatalf("unexpected HTTP entrypoint metadata on choreography node: %+v", n)
		}
		if _, ok := wantNodes[n.Name]; ok {
			wantNodes[n.Name] = true
		}
		if n.PublicCommand {
			publicCommands[n.Name] = true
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
	for _, wantRoot := range []string{"CreateOrder", "AddOrderItem", "PlaceOrder"} {
		if !publicCommands[wantRoot] {
			t.Fatalf("expected public root command %q (got %+v)", wantRoot, publicCommands)
		}
	}
	if !sawOutboundACL || !sawInboundACL || !sawIntegrationEvent {
		t.Fatalf("expected outbound-acl (%v), inbound-acl (%v), and integration-event (%v) boundary nodes",
			sawOutboundACL, sawInboundACL, sawIntegrationEvent)
	}
	if len(snapHead.Flows) != 8 {
		t.Fatalf("expected 8 command-rooted flows across 3 scenarios, got %d (%+v)", len(snapHead.Flows), snapHead.Flows)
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
	req.Header.Set(headerTestFlow, flowKey)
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

type orderScopedProto interface {
	proto.Message
	GetOrderId() string
}

func awaitOrderIntegrationEvent(
	ctx context.Context,
	t *testing.T,
	ch <-chan *message.Message,
	dst orderScopedProto,
	wantOrderID string,
) {
	t.Helper()

	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %T for order %s: %v", dst, wantOrderID, ctx.Err())
		case msg, ok := <-ch:
			if !ok {
				t.Fatalf("subscription closed while waiting for %T for order %s", dst, wantOrderID)
			}
			msg.Ack()
			if err := proto.Unmarshal(msg.Payload, dst); err != nil {
				t.Fatalf("unmarshal %T: %v", dst, err)
			}
			if dst.GetOrderId() == wantOrderID {
				return
			}
		}
	}
}
