//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/choreo"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/bootstrap"
	apphttp "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/delivery/http"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain/events/v1"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/infra/gateways"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/infra/persistence"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/infra/policies"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/public/queries"
	"eventsalsa.dev/choreo/trace"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

const headerTestFlow = "X-Test-Flow"

type testApp struct {
	dsn           string
	pool          *pgxpool.Pool
	server        *httptest.Server
	paymentStub   *httptest.Server
	emailStub     *httptest.Server
	emailAlerts   atomic.Int32
	paymentCalls  atomic.Int32
	auth          *apphttp.TokenAuthority
	webhookVerify *apphttp.WebhookVerifier
	crypto        *persistence.KeyStore
	policy        *policies.BillingPolicy
	rec           *choreo.Recorder
	txBufs        *txBufferRegistry
}

type txBufferRegistry struct {
	rec      *choreo.Recorder
	bc       string
	mu       sync.Mutex
	mapByTx  map[pgx.Tx]*trace.TxBuffer
	eventCtx map[pgx.Tx]context.Context
}

func newTxBufferRegistry(rec *choreo.Recorder, bc string) *txBufferRegistry {
	return &txBufferRegistry{
		rec:      rec,
		bc:       bc,
		mapByTx:  make(map[pgx.Tx]*trace.TxBuffer),
		eventCtx: make(map[pgx.Tx]context.Context),
	}
}

func (r *txBufferRegistry) BeginTx(ctx context.Context, pool *pgxpool.Pool, txOptions pgx.TxOptions) (pgx.Tx, error) {
	tx, err := pool.BeginTx(ctx, txOptions)
	if err != nil {
		return nil, err
	}
	if r.rec == nil {
		return tx, nil
	}
	buf := trace.NewTxBuffer(r.rec, r.bc)
	wrapped := &txBufferingTx{Tx: tx, registry: r, buf: buf}
	r.mu.Lock()
	r.mapByTx[wrapped] = buf
	r.mu.Unlock()
	return wrapped, nil
}

func (r *txBufferRegistry) get(tx pgx.Tx) *trace.TxBuffer {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mapByTx[tx]
}

func (r *txBufferRegistry) remove(tx pgx.Tx) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.mapByTx, tx)
	delete(r.eventCtx, tx)
}

func (r *txBufferRegistry) setLastEventCtx(tx pgx.Tx, evCtx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.eventCtx[tx] = evCtx
}

func (r *txBufferRegistry) lastEventCtx(tx pgx.Tx) (context.Context, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ctx, ok := r.eventCtx[tx]
	return ctx, ok
}

type txBufferingBeginner struct {
	pool     *pgxpool.Pool
	registry *txBufferRegistry
}

func (b *txBufferingBeginner) BeginTx(ctx context.Context, txOptions pgx.TxOptions) (pgx.Tx, error) {
	return b.registry.BeginTx(ctx, b.pool, txOptions)
}

type txBufferingTx struct {
	pgx.Tx
	registry *txBufferRegistry
	buf      *trace.TxBuffer
}

func (t *txBufferingTx) Commit(ctx context.Context) error {
	err := t.Tx.Commit(ctx)
	t.registry.remove(t)
	if err == nil {
		t.buf.Commit()
	} else {
		t.buf.Discard()
	}
	return err
}

func (t *txBufferingTx) Rollback(ctx context.Context) error {
	err := t.Tx.Rollback(ctx)
	t.registry.remove(t)
	t.buf.Discard()
	return err
}

type tracedOutboxWriter struct {
	inner    persistence.OutboxWriter
	registry *txBufferRegistry
	policy   *policies.BillingPolicy
	rec      *choreo.Recorder
	mu       sync.Mutex
	sentEvts map[string]sentEventCtx
}

type sentEventCtx struct {
	event v1.InvoiceSent
	ctx   context.Context
}

func (w *tracedOutboxWriter) Write(ctx context.Context, tx pgx.Tx, invoiceID string, emitted []any) error {
	if err := w.inner.Write(ctx, tx, invoiceID, emitted); err != nil {
		return err
	}
	buf := w.registry.get(tx)
	for _, ev := range emitted {
		name := eventName(ev)
		meta := map[string]any{
			"eventVersion": 1,
			"streamType":   persistence.StreamType,
			"streamID":     invoiceID,
		}
		evCtx, err := buf.RecordEventEmission(ctx, name, meta)
		if err != nil {
			return err
		}
		w.registry.setLastEventCtx(tx, evCtx)
		if sent, ok := ev.(v1.InvoiceSent); ok {
			w.mu.Lock()
			w.sentEvts[invoiceID] = sentEventCtx{event: sent, ctx: evCtx}
			w.mu.Unlock()
		}
	}
	return nil
}

func (w *tracedOutboxWriter) popSentEvent(invoiceID string) (sentEventCtx, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	item, ok := w.sentEvts[invoiceID]
	if ok {
		delete(w.sentEvts, invoiceID)
	}
	return item, ok
}

type tracedSummaryProjector struct {
	inner    persistence.SummaryProjector
	registry *txBufferRegistry
}

func (p *tracedSummaryProjector) Project(ctx context.Context, tx pgx.Tx, state domain.Invoice, emitted []any) error {
	if err := p.inner.Project(ctx, tx, state, emitted); err != nil {
		return err
	}
	buf := p.registry.get(tx)
	if buf != nil {
		projCtx := ctx
		if evCtx, ok := p.registry.lastEventCtx(tx); ok {
			projCtx = evCtx
		}
		buf.RecordProjectionUpdate(projCtx, trace.ProjectionStep{
			Name:      "invoice_summaries",
			ReadModel: "invoicing.invoice_summaries",
			Operation: "upsert",
			Delivery:  choreo.DeliveryInline,
			Metadata: map[string]any{
				"invoiceID": state.ID,
				"version":   state.Version,
			},
		})
	}
	return nil
}

type tracedPaymentGateway struct {
	rec  *choreo.Recorder
	next gateways.PaymentGateway
}

func (g *tracedPaymentGateway) RequestPayment(ctx context.Context, req gateways.PaymentRequest) error {
	return trace.RunExternalCall(ctx, g.rec, "invoicing", "PaymentGateway", func(extCtx context.Context) error {
		return g.next.RequestPayment(extCtx, req)
	}, trace.WithOutboundACL("PaymentGateway Outbound ACL"))
}

type tracedEmailNotifier struct {
	rec  *choreo.Recorder
	next gateways.EmailNotifier
}

func (n *tracedEmailNotifier) SendHighValueAlert(ctx context.Context, alert gateways.HighValueAlert) error {
	return trace.RunExternalCall(ctx, n.rec, "invoicing", "EmailNotifier", func(extCtx context.Context) error {
		return n.next.SendHighValueAlert(extCtx, alert)
	}, trace.WithOutboundACL("EmailNotifier Outbound ACL"))
}

func eventName(ev any) string {
	switch ev.(type) {
	case v1.InvoiceIssued:
		return "InvoiceIssued"
	case v1.InvoiceSent:
		return "InvoiceSent"
	case v1.InvoicePaid:
		return "InvoicePaid"
	case v1.InvoiceFailed:
		return "InvoiceFailed"
	case v1.InvoiceVoided:
		return "InvoiceVoided"
	default:
		return fmt.Sprintf("%T", ev)
	}
}

func startApp(ctx context.Context, dsn string, rec *choreo.Recorder) (*testApp, error) {
	pool, err := bootstrap.OpenPool(ctx, dsn)
	if err != nil {
		return nil, err
	}
	crypto, err := persistence.NewLocalCryptoStore(nil)
	if err != nil {
		pool.Close()
		return nil, err
	}
	codec, err := persistence.NewEventCodec(crypto)
	if err != nil {
		crypto.Close()
		pool.Close()
		return nil, err
	}
	rawOutbox, err := persistence.NewSQLOutboxWriter(codec, crypto)
	if err != nil {
		crypto.Close()
		pool.Close()
		return nil, err
	}

	app := &testApp{
		dsn:    dsn,
		pool:   pool,
		crypto: crypto,
		rec:    rec,
	}

	app.paymentStub = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app.paymentCalls.Add(1)
		var body struct {
			InvoiceRef string `json:"invoice_reference"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if strings.HasPrefix(body.InvoiceRef, "inv-gw-fail-") {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))

	app.emailStub = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		app.emailAlerts.Add(1)
		w.WriteHeader(http.StatusOK)
	}))

	pgClient, err := gateways.NewHTTPPaymentGateway(app.paymentStub.URL, app.paymentStub.Client())
	if err != nil {
		app.close()
		return nil, err
	}
	enClient, err := gateways.NewHTTPEmailNotifier(app.emailStub.URL, app.emailStub.Client())
	if err != nil {
		app.close()
		return nil, err
	}
	tracedPG := &tracedPaymentGateway{rec: rec, next: pgClient}
	tracedEN := &tracedEmailNotifier{rec: rec, next: enClient}
	pol, err := policies.NewBillingPolicy(tracedPG, tracedEN)
	if err != nil {
		app.close()
		return nil, err
	}
	app.policy = pol

	txBufs := newTxBufferRegistry(rec, "invoicing")
	app.txBufs = txBufs
	outbox := &tracedOutboxWriter{
		inner:    rawOutbox,
		registry: txBufs,
		policy:   pol,
		rec:      rec,
		sentEvts: make(map[string]sentEventCtx),
	}
	projector := &tracedSummaryProjector{
		inner:    persistence.SQLSummaryProjector{},
		registry: txBufs,
	}
	repo, err := persistence.NewInvoiceRepository(&txBufferingBeginner{pool: pool, registry: txBufs}, outbox, projector)
	if err != nil {
		app.close()
		return nil, err
	}
	traceMW, err := trace.CommandMiddleware(rec, "invoicing", trace.WithActorExtractor(apphttp.ActorFromContext))
	if err != nil {
		app.close()
		return nil, err
	}
	cmds, err := bootstrap.NewInvoicingCommandBus(repo.Adapter(cqrspersistence.Decider[domain.Invoice, any]{
		Initial: domain.InitialInvoice,
		Evolve:  domain.EvolveInvoice,
	}), traceMW)
	if err != nil {
		app.close()
		return nil, err
	}
	qs, err := bootstrap.NewInvoicingQueryBus(pool)
	if err != nil {
		app.close()
		return nil, err
	}

	authSecret := mustRandomBytes(32)
	webhookSecret := mustRandomBytes(32)
	app.auth, err = apphttp.NewTokenAuthority(authSecret)
	if err != nil {
		app.close()
		return nil, err
	}
	app.webhookVerify, err = apphttp.NewWebhookVerifier(webhookSecret)
	if err != nil {
		app.close()
		return nil, err
	}

	innerHandler := apphttp.NewHandler(cmds, qs, app.auth, app.webhookVerify)
	app.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if fk := strings.TrimSpace(r.Header.Get(headerTestFlow)); fk != "" {
			ctx = choreo.WithFlowKey(ctx, fk)
		}
		if r.URL.Path == "/webhooks/payment-gateway" {
			_ = trace.RunInboundExternal(ctx, rec, "invoicing", "PaymentGateway", func(aclCtx context.Context) error {
				innerHandler.ServeHTTP(w, r.WithContext(aclCtx))
				return nil
			}, trace.WithInboundACL("PaymentGateway Inbound ACL"))
			return
		}
		innerHandler.ServeHTTP(w, r.WithContext(ctx))
		// Trigger BillingPolicy synchronously in tests after the write transaction commits.
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/send") {
			invoiceID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/invoices/"), "/send")
			if item, ok := outbox.popSentEvent(invoiceID); ok {
				err := rec.BoundedContext("invoicing").RunInStep(item.ctx, &choreo.Step{
					Kind: choreo.KindPolicy,
					Name: "BillingPolicy",
				}, func(polCtx context.Context) error {
					return pol.DispatchPaymentGateway(polCtx, item.event)
				})
				if err == nil && item.event.TotalCents >= domain.HighValueThresholdCents {
					_ = rec.BoundedContext("invoicing").RunInStep(item.ctx, &choreo.Step{
						Kind: choreo.KindPolicy,
						Name: "BillingPolicy",
					}, func(polCtx context.Context) error {
						return pol.NotifyHighValue(polCtx, item.event)
					})
				}
			}
		}
	}))
	return app, nil
}

func (a *testApp) close() {
	if a.server != nil {
		a.server.Close()
	}
	if a.paymentStub != nil {
		a.paymentStub.Close()
	}
	if a.emailStub != nil {
		a.emailStub.Close()
	}
	if a.crypto != nil {
		a.crypto.Close()
	}
	if a.pool != nil {
		a.pool.Close()
	}
}

func mustRandomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

type invoiceClient struct {
	t      *testing.T
	flow   string
	bearer string
}

func newInvoiceClient(t *testing.T, flow, role string) *invoiceClient {
	t.Helper()
	var tok string
	if role != "" {
		var err error
		tok, err = suiteApp.auth.Issue("test-"+strings.ToLower(role), role)
		if err != nil {
			t.Fatalf("issue token: %v", err)
		}
	}
	return &invoiceClient{t: t, flow: flow, bearer: tok}
}

func (c *invoiceClient) issue(id, customerID, email, taxID string, totalCents int64) {
	c.t.Helper()
	c.doJSON(http.MethodPost, "/invoices", map[string]any{
		"invoiceId":     id,
		"customerId":    customerID,
		"customerEmail": email,
		"taxId":         taxID,
		"totalCents":    totalCents,
	}, http.StatusCreated)
}

func (c *invoiceClient) send(id string, wantStatus int) {
	c.t.Helper()
	c.doJSON(http.MethodPost, "/invoices/"+id+"/send", nil, wantStatus)
}

func (c *invoiceClient) void(id, reason string) {
	c.t.Helper()
	c.doJSON(http.MethodPost, "/invoices/"+id+"/void", map[string]any{"reason": reason}, http.StatusOK)
}

func (c *invoiceClient) get(id string) *queries.InvoiceSummary {
	c.t.Helper()
	raw := c.doJSON(http.MethodGet, "/invoices/"+id, nil, http.StatusOK)
	var s queries.InvoiceSummary
	if err := json.Unmarshal(raw, &s); err != nil {
		c.t.Fatalf("unmarshal summary: %v", err)
	}
	return &s
}

func (c *invoiceClient) postWebhook(invoiceID, result string, amountCents int64, reason string, sig string, wantStatus int) {
	c.t.Helper()
	body, err := json.Marshal(map[string]any{
		"invoice_reference": invoiceID,
		"result":            result,
		"amount_cents":      amountCents,
		"reason":            reason,
	})
	if err != nil {
		c.t.Fatalf("marshal webhook: %v", err)
	}
	if sig == "" {
		sig = suiteApp.webhookVerify.Sign(body)
	}
	ctx, cancel := context.WithTimeout(c.t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, suiteApp.server.URL+"/webhooks/payment-gateway", bytes.NewReader(body))
	if err != nil {
		c.t.Fatalf("new webhook req: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(apphttp.SignatureHeader, sig)
	if c.flow != "" {
		req.Header.Set(headerTestFlow, c.flow)
	}
	resp, err := suiteApp.server.Client().Do(req)
	if err != nil {
		c.t.Fatalf("do webhook: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		c.t.Fatalf("webhook status = %d, want %d (body: %s)", resp.StatusCode, wantStatus, string(respBody))
	}
}

func (c *invoiceClient) doJSON(method, path string, body any, wantStatus int) []byte {
	c.t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			c.t.Fatalf("marshal: %v", err)
		}
	}
	ctx, cancel := context.WithTimeout(c.t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, suiteApp.server.URL+path, bytes.NewReader(payload))
	if err != nil {
		c.t.Fatalf("new req: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	if c.flow != "" {
		req.Header.Set(headerTestFlow, c.flow)
	}
	resp, err := suiteApp.server.Client().Do(req)
	if err != nil {
		c.t.Fatalf("do req: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		c.t.Fatalf("%s %s status = %d, want %d (body: %s)", method, path, resp.StatusCode, wantStatus, string(raw))
	}
	return raw
}
