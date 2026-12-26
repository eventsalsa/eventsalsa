package domain_test

import (
	"testing"

	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain"
	v1 "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain/events/v1"
	"eventsalsa.dev/spectest"
)

func TestInvoiceDecider(t *testing.T) {
	t.Parallel()

	spec := spectest.For(t, domain.InitialInvoice, domain.EvolveInvoice)

	issued := v1.InvoiceIssued{
		InvoiceID:     "inv-1",
		CustomerID:    "cust-1",
		CustomerEmail: "ada@example.com",
		TaxID:         "TAX-99",
		TotalCents:    25000,
	}
	sent := v1.InvoiceSent{
		InvoiceID:  "inv-1",
		TotalCents: 25000,
	}

	spec.When("inv-1", domain.IssueInvoice{
		InvoiceID:     "inv-1",
		CustomerID:    "cust-1",
		CustomerEmail: "ada@example.com",
		TaxID:         "TAX-99",
		TotalCents:    25000,
	}, domain.DecideIssueInvoice).
		Then(issued).
		ThenState(func(inv domain.Invoice) {
			if inv.Status != domain.StatusDraft || inv.Version != 1 {
				t.Fatalf("unexpected draft state: %+v", inv)
			}
		})

	spec.Given(issued).
		When("inv-1", domain.IssueInvoice{
			InvoiceID:     "inv-1",
			CustomerID:    "cust-1",
			CustomerEmail: "ada@example.com",
			TaxID:         "TAX-99",
			TotalCents:    25000,
		}, domain.DecideIssueInvoice).
		ThenErrorIs(domain.ErrAlreadyIssued)

	spec.When("inv-1", domain.IssueInvoice{
		InvoiceID:     "inv-1",
		CustomerID:    "",
		CustomerEmail: "ada@example.com",
		TaxID:         "TAX-99",
		TotalCents:    25000,
	}, domain.DecideIssueInvoice).
		ThenErrorIs(domain.ErrEmptyCustomerID)

	spec.When("inv-1", domain.IssueInvoice{
		InvoiceID:     "inv-1",
		CustomerID:    "cust-1",
		CustomerEmail: "ada@example.com",
		TaxID:         "TAX-99",
		TotalCents:    0,
	}, domain.DecideIssueInvoice).
		ThenErrorIs(domain.ErrInvalidAmount)

	spec.When("inv-missing", domain.SendInvoice{InvoiceID: "inv-missing"}, domain.DecideSendInvoice).
		ThenErrorIs(domain.ErrNotFound)

	spec.Given(issued).
		When("inv-1", domain.SendInvoice{InvoiceID: "inv-1"}, domain.DecideSendInvoice).
		Then(sent)

	spec.Given(issued, sent).
		When("inv-1", domain.SendInvoice{InvoiceID: "inv-1"}, domain.DecideSendInvoice).
		ThenErrorIs(domain.ErrNotDraft)

	spec.Given(issued, sent).
		When("inv-1", domain.RecordSettlement{
			InvoiceID:   "inv-1",
			Status:      "paid",
			AmountCents: 25000,
		}, domain.DecideRecordSettlement).
		Then(v1.InvoicePaid{InvoiceID: "inv-1", AmountCents: 25000}).
		ThenState(func(inv domain.Invoice) {
			if inv.Status != domain.StatusPaid || inv.PaidCents != 25000 {
				t.Fatalf("unexpected paid state: %+v", inv)
			}
		})

	spec.Given(issued, sent).
		When("inv-1", domain.RecordSettlement{
			InvoiceID: "inv-1",
			Status:    "declined",
			Reason:    "insufficient funds",
		}, domain.DecideRecordSettlement).
		Then(v1.InvoiceFailed{InvoiceID: "inv-1", Reason: "insufficient funds"})

	spec.Given(issued, sent, v1.InvoicePaid{InvoiceID: "inv-1", AmountCents: 25000}).
		When("inv-1", domain.RecordSettlement{
			InvoiceID:   "inv-1",
			Status:      "paid",
			AmountCents: 25000,
		}, domain.DecideRecordSettlement).
		ThenErrorIs(domain.ErrAlreadySettled)

	spec.Given(issued).
		When("inv-1", domain.VoidInvoice{InvoiceID: "inv-1", Reason: "duplicate"}, domain.DecideVoidInvoice).
		Then(v1.InvoiceVoided{InvoiceID: "inv-1", Reason: "duplicate"})

	// Idempotent no-op when voiding an already-voided invoice.
	spec.Given(issued, v1.InvoiceVoided{InvoiceID: "inv-1", Reason: "duplicate"}).
		When("inv-1", domain.VoidInvoice{InvoiceID: "inv-1", Reason: "duplicate"}, domain.DecideVoidInvoice).
		ThenNoEvents()

	spec.Given(issued, sent, v1.InvoicePaid{InvoiceID: "inv-1", AmountCents: 25000}).
		When("inv-1", domain.VoidInvoice{InvoiceID: "inv-1", Reason: "mistake"}, domain.DecideVoidInvoice).
		ThenErrorIs(domain.ErrAlreadyPaid)
}
