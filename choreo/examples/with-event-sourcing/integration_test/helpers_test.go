//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/examples/with-event-sourcing/bootstrap"
	apphttp "eventsalsa.dev/choreo/examples/with-event-sourcing/http"
	orderingpersistence "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/persistence"
	orderingprojections "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/projections"
	orderingreactors "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/infra/reactors"
	orderingevents "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/events"
	orderingqueries "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/queries"
	paymentspersistence "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/persistence"
	paymentsreactors "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/infra/reactors"
	paymentsevents "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/public/events"
	"eventsalsa.dev/choreo/trace"
	"eventsalsa.dev/consumer"
	"eventsalsa.dev/cqrs/query"
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
	storepostgres "eventsalsa.dev/store/postgres"
)

const (
	headerTestFlow    = "X-Test-Flow"
	metaChoreoTraceID = "x-choreo-trace-id"
	metaChoreoParent  = "x-choreo-parent-id"
	metaChoreoFlow    = "x-choreo-flow"
)

type tracedApp struct {
	orderingQueries *query.Bus
	router          *message.Router
	orderingDaemon  *consumer.Daemon
	paymentsDaemon  *consumer.Daemon
	pubsub          *gochannel.GoChannel
	pool            *pgxpool.Pool
	server          *httptest.Server
	fulfilledCh     <-chan *message.Message
	canceledCh      <-chan *message.Message
	stopDaemons     context.CancelFunc
	daemonErrCh     <-chan error
}

func startTracedApp(ctx context.Context, t *testing.T, rec *choreo.Recorder) *tracedApp {
	t.Helper()

	pool, err := bootstrap.OpenPool(ctx, testDBConnStr)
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

	fulfilledCh, err := pubsub.Subscribe(ctx, orderingevents.FulfillmentRequestedTopic)
	if err != nil {
		_ = router.Close()
		_ = pubsub.Close()
		pool.Close()
		t.Fatalf("subscribe fulfillment requested: %v", err)
	}
	canceledCh, err := pubsub.Subscribe(ctx, orderingevents.OrderCanceledTopic)
	if err != nil {
		_ = router.Close()
		_ = pubsub.Close()
		pool.Close()
		t.Fatalf("subscribe order canceled: %v", err)
	}

	daemonCtx, stopDaemons := context.WithCancel(ctx)
	errCh := make(chan error, 3)
	go func() { errCh <- router.Run(daemonCtx) }()
	go func() { errCh <- orderingDaemon.Start(daemonCtx) }()
	go func() { errCh <- paymentsDaemon.Start(daemonCtx) }()

	select {
	case <-router.Running():
	case <-ctx.Done():
		stopDaemons()
		t.Fatal("timed out waiting for Watermill router")
	}
	if wErr := orderingDaemon.WaitReady(ctx); wErr != nil {
		stopDaemons()
		t.Fatalf("orderingDaemon.WaitReady: %v", wErr)
	}
	if wErr := paymentsDaemon.WaitReady(ctx); wErr != nil {
		stopDaemons()
		t.Fatalf("paymentsDaemon.WaitReady: %v", wErr)
	}

	srv := httptest.NewServer(withTestFlowHeader(apphttp.NewHandler(orderingCmds, orderingQs)))
	return &tracedApp{
		orderingQueries: orderingQs,
		router:          router,
		orderingDaemon:  orderingDaemon,
		paymentsDaemon:  paymentsDaemon,
		pubsub:          pubsub,
		pool:            pool,
		server:          srv,
		fulfilledCh:     fulfilledCh,
		canceledCh:      canceledCh,
		stopDaemons:     stopDaemons,
		daemonErrCh:     errCh,
	}
}

func (a *tracedApp) Stop(t *testing.T) {
	t.Helper()

	a.stopDaemons()
	for range 3 {
		if rErr := <-a.daemonErrCh; rErr != nil && !errors.Is(rErr, context.Canceled) {
			t.Errorf("daemon/router error: %v", rErr)
		}
	}
	a.server.Close()
	a.orderingDaemon.Stop()
	a.paymentsDaemon.Stop()
	if rErr := a.router.Close(); rErr != nil {
		t.Errorf("router.Close: %v", rErr)
	}
	if pErr := a.pubsub.Close(); pErr != nil {
		t.Errorf("pubsub.Close: %v", pErr)
	}
	a.pool.Close()
}

func withTestFlowHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fk := strings.TrimSpace(r.Header.Get(headerTestFlow)); fk != "" {
			r = r.WithContext(choreo.WithFlowKey(r.Context(), fk))
		}
		next.ServeHTTP(w, r)
	})
}

func dispatchOrderHTTP(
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

type tracePublisher struct {
	rec    *choreo.Recorder
	inner  message.Publisher
	module string
}

func wrapWatermillPublisher(rec *choreo.Recorder, module string, pub message.Publisher) message.Publisher {
	if rec == nil || pub == nil {
		return pub
	}
	return &tracePublisher{rec: rec, inner: pub, module: module}
}

type boundarySpec struct {
	outboundACLName string
	aclMapping      string
	eventName       string
	eventMapping    string
}

func (p *tracePublisher) Publish(topic string, messages ...*message.Message) error {
	for _, msg := range messages {
		if msg == nil {
			continue
		}
		ctx := msg.Context()
		if _, ok := choreo.TraceStateFromContext(ctx); !ok {
			continue
		}
		if spec, isContract := outboundBoundarySpec(topic); isContract {
			ctx, _ = p.rec.BoundedContext(p.module).RecordStepCtx(ctx, &choreo.Step{
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryOutboundACL,
				Name:         spec.outboundACLName,
				Contract:     topic,
				Mapping:      spec.aclMapping,
			})
			ctx, _ = p.rec.BoundedContext(p.module).RecordStepCtx(ctx, &choreo.Step{
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryIntegrationEvent,
				Name:         spec.eventName,
				Contract:     topic,
				Mapping:      spec.eventMapping,
			})
		}
		injectTraceMetadata(ctx, msg)
	}
	return p.inner.Publish(topic, messages...)
}

func (p *tracePublisher) Close() error {
	return p.inner.Close()
}

func outboundBoundarySpec(topic string) (boundarySpec, bool) {
	switch topic {
	case orderingevents.OrderPlacedTopic:
		return boundarySpec{
			outboundACLName: "OrderPlaced Outbound ACL",
			aclMapping:      "domain.OrderPlaced -> ordering.integration.order_placed.v1 (Protobuf)",
			eventName:       "OrderPlaced v1",
			eventMapping:    "Published integration contract v1",
		}, true
	case orderingevents.OrderConfirmedTopic:
		return boundarySpec{
			outboundACLName: "OrderConfirmed Outbound ACL",
			aclMapping:      "domain.OrderConfirmed -> ordering.integration.order_confirmed.v1 (Protobuf)",
			eventName:       "OrderConfirmed v1",
			eventMapping:    "Published integration contract v1",
		}, true
	case orderingevents.OrderCanceledTopic:
		return boundarySpec{
			outboundACLName: "OrderCanceled Outbound ACL",
			aclMapping:      "domain.OrderCanceled -> ordering.integration.order_canceled.v1 (Protobuf)",
			eventName:       "OrderCanceled v1",
			eventMapping:    "Published integration contract v1",
		}, true
	case orderingevents.FulfillmentRequestedTopic:
		return boundarySpec{
			outboundACLName: "FulfillmentRequested Outbound ACL",
			aclMapping:      "domain.FulfillmentRequested -> ordering.integration.fulfillment_requested.v1 (Protobuf)",
			eventName:       "FulfillmentRequested v1",
			eventMapping:    "Published integration contract v1",
		}, true
	case paymentsevents.PaymentCapturedTopic:
		return boundarySpec{
			outboundACLName: "PaymentCaptured Outbound ACL",
			aclMapping:      "domain.PaymentCaptured -> payments.integration.payment_captured.v1 (Protobuf)",
			eventName:       "PaymentCaptured v1",
			eventMapping:    "Published integration contract v1",
		}, true
	case paymentsevents.PaymentDeclinedTopic:
		return boundarySpec{
			outboundACLName: "PaymentDeclined Outbound ACL",
			aclMapping:      "domain.PaymentDeclined -> payments.integration.payment_declined.v1 (Protobuf)",
			eventName:       "PaymentDeclined v1",
			eventMapping:    "Published integration contract v1",
		}, true
	default:
		return boundarySpec{}, false
	}
}

func injectTraceMetadata(ctx context.Context, msg *message.Message) {
	state, ok := choreo.TraceStateFromContext(ctx)
	if !ok {
		return
	}
	if state.TraceID != "" {
		msg.Metadata.Set(metaChoreoTraceID, state.TraceID)
	}
	if state.CurrentStepID != "" {
		msg.Metadata.Set(metaChoreoParent, state.CurrentStepID)
	}
	if state.FlowKey != "" {
		msg.Metadata.Set(metaChoreoFlow, state.FlowKey)
	}
}

type routerPolicySpec struct {
	module         string
	policy         string
	inboundName    string
	inboundTopic   string
	inboundMapping string
}

var watermillPolicySpecs = map[string]routerPolicySpec{
	"payments_order_placed": {
		module:         "payments",
		policy:         "CollectionPolicy",
		inboundName:    "OrderPlaced Inbound ACL",
		inboundTopic:   orderingevents.OrderPlacedTopic,
		inboundMapping: "ordering.integration.order_placed.v1 -> payments.CollectPayment",
	},
	"ordering_payment_captured": {
		module:         "ordering",
		policy:         "PaymentPolicy",
		inboundName:    "PaymentCaptured Inbound ACL",
		inboundTopic:   paymentsevents.PaymentCapturedTopic,
		inboundMapping: "payments.integration.payment_captured.v1 -> ordering.ConfirmOrder",
	},
	"ordering_payment_declined": {
		module:         "ordering",
		policy:         "PaymentPolicy",
		inboundName:    "PaymentDeclined Inbound ACL",
		inboundTopic:   paymentsevents.PaymentDeclinedTopic,
		inboundMapping: "payments.integration.payment_declined.v1 -> ordering.CancelOrder",
	},
	"ordering_order_confirmed": {
		module: "ordering",
		policy: "FulfillmentPolicy",
	},
}

func traceRouterMiddleware(rec *choreo.Recorder) message.HandlerMiddleware {
	if rec == nil {
		return func(next message.HandlerFunc) message.HandlerFunc { return next }
	}
	return func(next message.HandlerFunc) message.HandlerFunc {
		return func(msg *message.Message) ([]*message.Message, error) {
			handlerName := message.HandlerNameFromCtx(msg.Context())
			spec, ok := watermillPolicySpecs[handlerName]
			if !ok {
				return next(msg)
			}
			ctx := restoreTraceState(msg)
			if spec.inboundTopic != "" {
				ctx, _ = rec.BoundedContext(spec.module).RecordStepCtx(ctx, &choreo.Step{
					Kind:         choreo.KindBoundary,
					BoundaryRole: choreo.BoundaryInboundACL,
					Name:         spec.inboundName,
					Contract:     spec.inboundTopic,
					Mapping:      spec.inboundMapping,
				})
			}
			var produced []*message.Message
			err := rec.BoundedContext(spec.module).RunInStep(ctx, &choreo.Step{
				Kind: choreo.KindPolicy,
				Name: spec.policy,
			}, func(stepCtx context.Context) error {
				msg.SetContext(stepCtx)
				var callErr error
				produced, callErr = next(msg)
				return callErr
			})
			return produced, err
		}
	}
}

func restoreTraceState(msg *message.Message) context.Context {
	ctx := msg.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	traceID := strings.TrimSpace(msg.Metadata.Get(metaChoreoTraceID))
	parentID := strings.TrimSpace(msg.Metadata.Get(metaChoreoParent))
	flowKey := strings.TrimSpace(msg.Metadata.Get(metaChoreoFlow))
	if traceID == "" && parentID == "" && flowKey == "" {
		return ctx
	}
	existing, hasExisting := choreo.TraceStateFromContext(ctx)
	if hasExisting {
		if traceID == "" {
			traceID = existing.TraceID
		}
		if parentID == "" {
			parentID = existing.CurrentStepID
		}
		if flowKey == "" {
			flowKey = existing.FlowKey
		}
	}
	return choreo.WithTraceState(ctx, choreo.TraceState{
		TraceID:       traceID,
		CurrentStepID: parentID,
		FlowKey:       flowKey,
	})
}
