//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/examples/with-event-sourcing/bootstrap"
	apphttp "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/delivery/http"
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
	snapshotpostgres "eventsalsa.dev/snapshot/postgres"
	"eventsalsa.dev/store"
	storepostgres "eventsalsa.dev/store/postgres"
)

const (
	headerTestFlow    = "X-Test-Flow"
	metaChoreoTraceID = "x-choreo-trace-id"
	metaChoreoParent  = "x-choreo-parent-id"
	metaChoreoFlow    = "x-choreo-flow"
)

type testApp struct {
	pool        *pgxpool.Pool
	pubsub      *gochannel.GoChannel
	router      *message.Router
	server      *httptest.Server
	auth        *apphttp.TokenAuthority
	stopDaemons context.CancelFunc
	daemonErrCh chan error
}

func startApp(ctx context.Context, dsn string, rec *choreo.Recorder) (*testApp, error) {
	pool, err := bootstrap.OpenPool(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("open pool: %w", err)
	}
	cleanupPool := true
	defer func() {
		if cleanupPool {
			pool.Close()
		}
	}()

	orderingRawStore := storepostgres.NewStore(orderingpersistence.NewStoreConfig())
	orderingStore := wrapEventStore(rec, "ordering", orderingRawStore)
	orderingSnaps, err := snapshotpostgres.NewStore(snapshotpostgres.NewStoreConfig(
		snapshotpostgres.WithSnapshotsTable(orderingpersistence.SnapshotsTable),
	))
	if err != nil {
		return nil, fmt.Errorf("new ordering snapshot store: %w", err)
	}
	inlineProj, err := trace.WrapInlineProjection(
		rec,
		"ordering",
		"ordering.order_summaries",
		&orderingprojections.OrderSummaryProjection{},
		trace.WithProjectionName("order_summaries"),
	)
	if err != nil {
		return nil, fmt.Errorf("wrap inline projection: %w", err)
	}
	orderAdapter, err := orderingpersistence.NewOrderAdapter(
		pool,
		orderingStore,
		orderingSnaps,
		inlineProj,
	)
	if err != nil {
		return nil, fmt.Errorf("new order adapter: %w", err)
	}
	orderingTraceMW, err := trace.CommandMiddleware(rec, "ordering", trace.WithActorExtractor(apphttp.ActorFromContext))
	if err != nil {
		return nil, fmt.Errorf("ordering trace middleware: %w", err)
	}
	orderingCmds, err := bootstrap.NewOrderingCommandBus(
		orderAdapter,
		orderingTraceMW,
	)
	if err != nil {
		return nil, fmt.Errorf("new ordering command bus: %w", err)
	}
	orderingQs, err := bootstrap.NewOrderingQueryBus(pool)
	if err != nil {
		return nil, fmt.Errorf("new ordering query bus: %w", err)
	}

	paymentsRawStore := storepostgres.NewStore(paymentspersistence.NewStoreConfig())
	paymentsStore := wrapEventStore(rec, "payments", paymentsRawStore)
	paymentAdapter, err := paymentspersistence.NewPaymentAdapter(pool, paymentsStore)
	if err != nil {
		return nil, fmt.Errorf("new payment adapter: %w", err)
	}
	paymentsTraceMW, err := trace.CommandMiddleware(rec, "payments")
	if err != nil {
		return nil, fmt.Errorf("payments trace middleware: %w", err)
	}
	paymentsCmds, err := bootstrap.NewPaymentsCommandBus(paymentAdapter, paymentsTraceMW)
	if err != nil {
		return nil, fmt.Errorf("new payments command bus: %w", err)
	}

	logger := watermill.NopLogger{}
	pubsub := bootstrap.NewPubSub(logger)
	router, err := bootstrap.NewRouter(pubsub, logger)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("new router: %w", err), pubsub.Close())
	}
	cleanupBroker := true
	defer func() {
		if cleanupBroker {
			_ = router.Close()
			_ = pubsub.Close()
		}
	}()

	if rec != nil {
		router.AddMiddleware(traceRouterMiddleware(rec))
	}
	if regErr := bootstrap.RegisterMessagingRoutes(router, pubsub, orderingCmds, paymentsCmds); regErr != nil {
		return nil, fmt.Errorf("register messaging routes: %w", regErr)
	}

	orderingDaemon, err := newOrderingRelayDaemon(pool, orderingRawStore, pubsub, rec)
	if err != nil {
		return nil, err
	}
	paymentsDaemon, err := newPaymentsRelayDaemon(pool, paymentsRawStore, pubsub, rec)
	if err != nil {
		return nil, err
	}

	daemonCtx, stopDaemons := context.WithCancel(ctx)
	errCh := make(chan error, 3)
	go func() { errCh <- router.Run(daemonCtx) }()
	go func() { errCh <- orderingDaemon.Start(daemonCtx) }()
	go func() { errCh <- paymentsDaemon.Start(daemonCtx) }()

	if waitErr := waitAppReady(ctx, router, orderingDaemon, paymentsDaemon); waitErr != nil {
		stopDaemons()
		for range 3 {
			<-errCh
		}
		return nil, waitErr
	}

	secret := make([]byte, 32)
	if _, randErr := rand.Read(secret); randErr != nil {
		return nil, fmt.Errorf("generate auth secret: %w", randErr)
	}
	auth, err := apphttp.NewTokenAuthority(secret)
	if err != nil {
		return nil, fmt.Errorf("new token authority: %w", err)
	}

	srv := httptest.NewServer(withTestFlowHeader(apphttp.NewHandler(orderingCmds, orderingQs, auth)))
	cleanupPool = false
	cleanupBroker = false

	return &testApp{
		pool:        pool,
		pubsub:      pubsub,
		router:      router,
		server:      srv,
		auth:        auth,
		stopDaemons: stopDaemons,
		daemonErrCh: errCh,
	}, nil
}

func wrapEventStore(rec *choreo.Recorder, bc string, inner store.EventStore) store.EventStore {
	if rec == nil {
		return inner
	}
	return trace.WrapEventStore(rec, bc, inner)
}

func newOrderingRelayDaemon(
	pool *pgxpool.Pool,
	rawStore *storepostgres.Store,
	pubsub message.Publisher,
	rec *choreo.Recorder,
) (*consumer.Daemon, error) {
	pub := wrapWatermillPublisher(rec, "ordering", pubsub)
	relay, err := orderingreactors.NewEventRelay(pub)
	if err != nil {
		return nil, fmt.Errorf("ordering event relay: %w", err)
	}
	wrappedRelay, err := trace.WrapReactor(rec, "ordering", relay, trace.WithReactorAsRelay())
	if err != nil {
		return nil, fmt.Errorf("wrap ordering relay: %w", err)
	}
	return bootstrap.NewOrderingConsumerDaemon(
		pool,
		rawStore,
		wrappedRelay,
		orderingreactors.NewPoisonHandler(pub, bootstrap.TopicPoison),
	)
}

func newPaymentsRelayDaemon(
	pool *pgxpool.Pool,
	rawStore *storepostgres.Store,
	pubsub message.Publisher,
	rec *choreo.Recorder,
) (*consumer.Daemon, error) {
	pub := wrapWatermillPublisher(rec, "payments", pubsub)
	relay, err := paymentsreactors.NewEventRelay(pub)
	if err != nil {
		return nil, fmt.Errorf("payments event relay: %w", err)
	}
	wrappedRelay, err := trace.WrapReactor(rec, "payments", relay, trace.WithReactorAsRelay())
	if err != nil {
		return nil, fmt.Errorf("wrap payments relay: %w", err)
	}
	return bootstrap.NewPaymentsConsumerDaemon(
		pool,
		rawStore,
		wrappedRelay,
		paymentsreactors.NewPoisonHandler(pub, bootstrap.TopicPoison),
	)
}

func waitAppReady(
	ctx context.Context,
	router *message.Router,
	orderingDaemon, paymentsDaemon *consumer.Daemon,
) error {
	select {
	case <-router.Running():
	case <-ctx.Done():
		return fmt.Errorf("wait watermill router: %w", ctx.Err())
	}
	if err := orderingDaemon.WaitReady(ctx); err != nil {
		return fmt.Errorf("wait ordering daemon: %w", err)
	}
	if err := paymentsDaemon.WaitReady(ctx); err != nil {
		return fmt.Errorf("wait payments daemon: %w", err)
	}
	return nil
}

func (a *testApp) close(ctx context.Context, drain bool) error {
	var err error
	if drain {
		err = errors.Join(err, drainRelays(ctx, a.pool))
	}
	a.stopDaemons()
	for range 3 {
		if rErr := <-a.daemonErrCh; rErr != nil && !errors.Is(rErr, context.Canceled) {
			err = errors.Join(err, fmt.Errorf("daemon/router error: %w", rErr))
		}
	}
	a.server.Close()
	if rErr := a.router.Close(); rErr != nil {
		err = errors.Join(err, fmt.Errorf("router close: %w", rErr))
	}
	if pErr := a.pubsub.Close(); pErr != nil {
		err = errors.Join(err, fmt.Errorf("pubsub close: %w", pErr))
	}
	a.pool.Close()
	return err
}

func drainRelays(ctx context.Context, pool *pgxpool.Pool) error {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	for {
		var caughtUp bool
		err := pool.QueryRow(ctx, `
			SELECT
				NOT EXISTS (
					SELECT 1 FROM ordering.events e
					WHERE (e.transaction_id, e.global_position) > COALESCE(
						(SELECT (last_transaction_id, last_position)
						 FROM ordering.consumer_checkpoints
						 ORDER BY last_transaction_id DESC, last_position DESC
						 LIMIT 1),
						('0'::xid8, 0::bigint)
					)
				)
				AND NOT EXISTS (
					SELECT 1 FROM payments.events e
					WHERE (e.transaction_id, e.global_position) > COALESCE(
						(SELECT (last_transaction_id, last_position)
						 FROM payments.consumer_checkpoints
						 ORDER BY last_transaction_id DESC, last_position DESC
						 LIMIT 1),
						('0'::xid8, 0::bigint)
					)
				)
		`).Scan(&caughtUp)
		if err != nil {
			return fmt.Errorf("check relay drain: %w", err)
		}
		if caughtUp {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("drain event relays: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

type orderClient struct {
	t           *testing.T
	http        *http.Client
	baseURL     string
	flowKey     string
	bearerToken string
}

func newOrderClient(t *testing.T, flowKey, role string) *orderClient {
	t.Helper()
	var token string
	if role != "" {
		var err error
		token, err = suiteApp.auth.Issue("test-"+strings.ToLower(role), role)
		if err != nil {
			t.Fatalf("issue token for role %q: %v", role, err)
		}
	}
	return &orderClient{
		t:           t,
		http:        suiteApp.server.Client(),
		baseURL:     suiteApp.server.URL,
		flowKey:     flowKey,
		bearerToken: token,
	}
}

func (c *orderClient) asRole(role string) *orderClient {
	c.t.Helper()
	return newOrderClient(c.t, c.flowKey, role)
}

func (c *orderClient) withToken(token string) *orderClient {
	cp := *c
	cp.bearerToken = token
	return &cp
}

func (c *orderClient) CreateOrderExpectStatus(orderID, customerID string, wantStatus int) {
	c.t.Helper()
	c.doJSON(http.MethodPost, "/orders", map[string]any{
		"orderId":    orderID,
		"customerId": customerID,
	}, wantStatus)
}

func (c *orderClient) CreateOrder(orderID, customerID string) {
	c.t.Helper()
	c.CreateOrderExpectStatus(orderID, customerID, http.StatusCreated)
}

func (c *orderClient) AddOrderItem(orderID, sku string, unitCents, quantity int64) {
	c.t.Helper()
	c.doJSON(http.MethodPost, "/orders/"+orderID+"/items", map[string]any{
		"sku":       sku,
		"unitCents": unitCents,
		"quantity":  quantity,
	}, http.StatusOK)
}

func (c *orderClient) PlaceOrder(orderID string) {
	c.t.Helper()
	c.PlaceOrderExpectStatus(orderID, http.StatusAccepted)
}

func (c *orderClient) PlaceOrderExpectStatus(orderID string, wantStatus int) {
	c.t.Helper()
	c.doJSON(http.MethodPost, "/orders/"+orderID+"/place", nil, wantStatus)
}

func (c *orderClient) GetOrder(orderID string) *orderingqueries.OrderSummary {
	c.t.Helper()
	raw := c.doJSON(http.MethodGet, "/orders/"+orderID, nil, http.StatusOK)
	var summary orderingqueries.OrderSummary
	if err := json.Unmarshal(raw, &summary); err != nil {
		c.t.Fatalf("unmarshal order summary for %s: %v", orderID, err)
	}
	return &summary
}

func (c *orderClient) GetOrderExpectStatus(orderID string, wantStatus int) {
	c.t.Helper()
	c.doJSON(http.MethodGet, "/orders/"+orderID, nil, wantStatus)
}

func (c *orderClient) AwaitOrderStatus(orderID, wantStatus string) *orderingqueries.OrderSummary {
	c.t.Helper()

	ctx, cancel := context.WithTimeout(c.t.Context(), 15*time.Second)
	defer cancel()

	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		status, body := c.tryRequest(ctx, http.MethodGet, "/orders/"+orderID, nil)
		if status == http.StatusOK {
			var summary orderingqueries.OrderSummary
			if err := json.Unmarshal(body, &summary); err != nil {
				c.t.Fatalf("unmarshal order summary for %s: %v", orderID, err)
			}
			if summary.GetStatus() == wantStatus {
				return &summary
			}
		}
		select {
		case <-ctx.Done():
			c.t.Fatalf("order %s did not reach status %s: %v", orderID, wantStatus, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (c *orderClient) doJSON(method, path string, body any, wantStatus int) []byte {
	c.t.Helper()

	ctx, cancel := context.WithTimeout(c.t.Context(), 10*time.Second)
	defer cancel()

	status, raw := c.tryRequest(ctx, method, path, body)
	if status != wantStatus {
		c.t.Fatalf("%s %s status = %d, want %d (body: %s)", method, path, status, wantStatus, string(raw))
	}
	return raw
}

func (c *orderClient) tryRequest(ctx context.Context, method, path string, body any) (statusCode int, respBody []byte) {
	c.t.Helper()

	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			c.t.Fatalf("marshal %s %s: %v", method, path, err)
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		c.t.Fatalf("NewRequestWithContext %s %s: %v", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearerToken)
	}
	if c.flowKey != "" {
		req.Header.Set(headerTestFlow, c.flowKey)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("Do %s %s: %v", method, path, err)
	}
	defer func() {
		if cErr := resp.Body.Close(); cErr != nil {
			c.t.Logf("close body: %v", cErr)
		}
	}()

	raw, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		c.t.Fatalf("read body %s %s: %v", method, path, readErr)
	}
	return resp.StatusCode, raw
}

func withTestFlowHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fk := strings.TrimSpace(r.Header.Get(headerTestFlow)); fk != "" {
			r = r.WithContext(choreo.WithFlowKey(r.Context(), fk))
		}
		next.ServeHTTP(w, r)
	})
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
			var stepID string
			ctx, stepID = p.rec.BoundedContext(p.module).RecordStepCtx(ctx, &choreo.Step{
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryOutboundACL,
				Name:         spec.outboundACLName,
				Contract:     topic,
				Mapping:      spec.aclMapping,
			})
			if stepID == "" {
				return fmt.Errorf("record outbound ACL step %s: empty step id", spec.outboundACLName)
			}
			ctx, stepID = p.rec.BoundedContext(p.module).RecordStepCtx(ctx, &choreo.Step{
				Kind:         choreo.KindBoundary,
				BoundaryRole: choreo.BoundaryIntegrationEvent,
				Name:         spec.eventName,
				Contract:     topic,
				Mapping:      spec.eventMapping,
			})
			if stepID == "" {
				return fmt.Errorf("record integration event step %s: empty step id", spec.eventName)
			}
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
				var stepID string
				ctx, stepID = rec.BoundedContext(spec.module).RecordStepCtx(ctx, &choreo.Step{
					Kind:         choreo.KindBoundary,
					BoundaryRole: choreo.BoundaryInboundACL,
					Name:         spec.inboundName,
					Contract:     spec.inboundTopic,
					Mapping:      spec.inboundMapping,
				})
				if stepID == "" {
					return nil, fmt.Errorf("record inbound ACL step %s: empty step id", spec.inboundName)
				}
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
