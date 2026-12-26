//go:build integration

package integration_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"uuid"

	"eventsalsa.dev/choreo"
	apphttp "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/delivery/http"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain/events/v1"
	"eventsalsa.dev/choreo/trace"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

func TestStandardInvoicePaid(t *testing.T) {
	id := newInvoiceID("inv-std-")
	api := newInvoiceClient(t, "standard-invoice-paid", apphttp.RoleAccountant)

	api.issue(id, "cust-100", "billing@acme.test", "TAX-100", 25000)
	api.send(id, http.StatusAccepted)
	api.postWebhook(id, "paid", 25000, "", "", http.StatusOK)

	s := api.get(id)
	if s.Status != domain.StatusPaid || s.PaidCents != 25000 || s.DisplayTotal != "$250.00" || s.Version != 3 {
		t.Fatalf("unexpected summary: %+v", s)
	}

	// Verify stored outbox payload keeps PII encrypted at rest.
	var rawPayload string
	if err := suiteApp.pool.QueryRow(t.Context(), `
		SELECT payload::text FROM invoicing.outbox_events WHERE invoice_id = $1 AND event_type = 'InvoiceIssued'
	`, id).Scan(&rawPayload); err != nil {
		t.Fatalf("query outbox payload: %v", err)
	}
	if strings.Contains(rawPayload, "billing@acme.test") || strings.Contains(rawPayload, "TAX-100") {
		t.Fatalf("outbox leaked plaintext PII: %s", rawPayload)
	}
}

func TestHighValueInvoiceTriggersEmailAlert(t *testing.T) {
	id := newInvoiceID("inv-hv-")
	before := suiteApp.emailAlerts.Load()
	api := newInvoiceClient(t, "high-value-invoice-paid", apphttp.RoleAccountant)

	api.issue(id, "cust-200", "cfo@enterprise.test", "TAX-200", domain.HighValueThresholdCents)
	api.send(id, http.StatusAccepted)
	api.postWebhook(id, "paid", domain.HighValueThresholdCents, "", "", http.StatusOK)

	if suiteApp.emailAlerts.Load() != before+1 {
		t.Fatalf("expected high-value email alert to fire once (before=%d, after=%d)", before, suiteApp.emailAlerts.Load())
	}
	s := api.get(id)
	if s.Status != domain.StatusPaid || s.Version != 3 {
		t.Fatalf("unexpected summary: %+v", s)
	}
}

func TestPaymentGatewayRejected(t *testing.T) {
	id := newInvoiceID("inv-gw-fail-")
	api := newInvoiceClient(t, "payment-gateway-rejected", apphttp.RoleAccountant)

	api.issue(id, "cust-300", "ap@fail.test", "TAX-300", 40000)
	api.send(id, http.StatusAccepted)

	s := api.get(id)
	if s.Status != domain.StatusSent || s.Version != 2 {
		t.Fatalf("expected invoice to stay SENT after gateway 503, got %+v", s)
	}
}

func TestInvoiceSettlementFailed(t *testing.T) {
	id := newInvoiceID("inv-fail-")
	api := newInvoiceClient(t, "invoice-settlement-failed", apphttp.RoleAccountant)

	api.issue(id, "cust-400", "ap@decline.test", "TAX-400", 12000)
	api.send(id, http.StatusAccepted)
	api.postWebhook(id, "declined", 0, "insufficient funds", "", http.StatusOK)

	s := api.get(id)
	if s.Status != domain.StatusFailed || s.FailureReason != "insufficient funds" || s.Version != 3 {
		t.Fatalf("unexpected summary: %+v", s)
	}
}

func TestVoidInvoiceNoop(t *testing.T) {
	id := newInvoiceID("inv-void-")
	api := newInvoiceClient(t, "void-invoice-noop", apphttp.RoleAccountant)

	api.issue(id, "cust-500", "ops@void.test", "TAX-500", 9000)
	api.void(id, "duplicate entry")
	api.void(id, "duplicate entry")

	s := api.get(id)
	if s.Status != domain.StatusVoided || s.VoidReason != "duplicate entry" || s.Version != 2 {
		t.Fatalf("expected idempotent void to remain at version 2, got %+v", s)
	}
}

func TestSendUnknownInvoiceRejected(t *testing.T) {
	api := newInvoiceClient(t, "send-unknown-invoice-rejected", apphttp.RoleAccountant)
	api.send(newInvoiceID("inv-missing-"), http.StatusNotFound)
}

func TestRollbackDiscardsStateAdapterSpans(t *testing.T) {
	rec, err := choreo.NewRecorder()
	if err != nil {
		t.Fatalf("NewRecorder: %v", err)
	}
	rollbackErr := errors.New("simulated tx rollback")
	inner := cqrspersistence.NewAdapter[domain.Invoice, any](func(ctx context.Context, id string, decide func(domain.Invoice) ([]any, error)) error {
		if _, dErr := decide(domain.InitialInvoice(id)); dErr != nil {
			return dErr
		}
		if _, ok := trace.StateEventContext(ctx, "InvoiceIssued"); !ok {
			return errors.New("expected pre-minted InvoiceIssued context inside tx")
		}
		return rollbackErr
	})
	wrapped, err := trace.WrapStateAdapter(
		rec,
		"invoicing",
		inner,
		trace.WithStateEventNamer(eventName),
		trace.WithStateInlineProjections(func(id, _ string, _ any) []trace.ProjectionStep {
			return []trace.ProjectionStep{{
				Name:      "invoice_summaries",
				ReadModel: "invoicing.invoice_summaries",
				Operation: "upsert",
				Delivery:  choreo.DeliveryInline,
				Metadata:  map[string]any{"invoiceID": id},
			}}
		}),
	)
	if err != nil {
		t.Fatalf("WrapStateAdapter: %v", err)
	}
	execErr := cqrspersistence.MustNewCommandHandler(
		wrapped,
		func(id string) string { return id },
		func(domain.Invoice, string) ([]any, error) { return []any{v1.InvoiceIssued{}}, nil },
	).Handle(t.Context(), newInvoiceID("inv-rb-"))
	if !errors.Is(execErr, rollbackErr) {
		t.Fatalf("Exec err = %v, want %v", execErr, rollbackErr)
	}
	if got := len(rec.RawNodes()); got != 0 {
		t.Fatalf("expected 0 recorded nodes after tx rollback, got %d", got)
	}
}

func newInvoiceID(prefix string) string {
	return prefix + uuid.New().String()[:8]
}
