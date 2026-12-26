package http_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	apphttp "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/delivery/http"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/public"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/public/commands"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/public/queries"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/query"
)

func TestHTTPDeliveryAuthAndWebhookVerification(t *testing.T) {
	t.Parallel()

	auth, err := apphttp.NewTokenAuthority([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("NewTokenAuthority: %v", err)
	}
	verifier, err := apphttp.NewWebhookVerifier([]byte("fedcba9876543210fedcba9876543210"))
	if err != nil {
		t.Fatalf("NewWebhookVerifier: %v", err)
	}

	cmds, err := command.NewBus()
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	var settled int
	command.MustRegister(cmds, command.Func[commands.RecordSettlement](func(context.Context, commands.RecordSettlement) error {
		settled++
		return nil
	}))
	command.MustRegister(cmds, command.Func[commands.IssueInvoice](func(context.Context, commands.IssueInvoice) error {
		return nil
	}))

	qs, err := query.NewBus()
	if err != nil {
		t.Fatalf("query.NewBus: %v", err)
	}
	query.MustRegister(qs, query.Func[queries.GetInvoiceSummaryV1, *queries.InvoiceSummary](func(context.Context, queries.GetInvoiceSummaryV1) (*queries.InvoiceSummary, error) {
		return nil, public.ErrNotFound
	}))

	h := apphttp.NewHandler(cmds, qs, auth, verifier)

	// Missing bearer token -> 401.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/invoices", bytes.NewBufferString(`{}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing auth status = %d, want 401", rec.Code)
	}

	// Auditor role cannot issue invoices -> 403.
	auditorTok, err := auth.Issue("aud-1", apphttp.RoleAuditor)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/invoices", bytes.NewBufferString(`{"invoiceId":"inv-1"}`))
	req.Header.Set("Authorization", "Bearer "+auditorTok)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("auditor write status = %d, want 403", rec.Code)
	}

	// Invalid webhook signature -> 401 and zero commands dispatched.
	body := []byte(`{"invoice_reference":"inv-1","result":"paid","amount_cents":5000}`)
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/webhooks/payment-gateway", bytes.NewReader(body))
	req.Header.Set(apphttp.SignatureHeader, "deadbeef")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad webhook sig status = %d, want 401", rec.Code)
	}
	if settled != 0 {
		t.Fatalf("settled = %d, want 0", settled)
	}

	// Valid webhook signature -> 200 and dispatches RecordSettlementV1.
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/webhooks/payment-gateway", bytes.NewReader(body))
	req.Header.Set(apphttp.SignatureHeader, verifier.Sign(body))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid webhook status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if settled != 1 {
		t.Fatalf("settled = %d, want 1", settled)
	}
}
