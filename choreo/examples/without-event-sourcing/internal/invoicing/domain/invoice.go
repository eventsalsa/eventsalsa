package domain

import (
	v1 "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain/events/v1"
)

const (
	// StatusDraft indicates an invoice has been issued and not yet sent.
	StatusDraft = "DRAFT"
	// StatusSent indicates an invoice has been sent to the payment gateway.
	StatusSent = "SENT"
	// StatusPaid indicates an invoice settlement succeeded.
	StatusPaid = "PAID"
	// StatusFailed indicates an invoice settlement failed.
	StatusFailed = "FAILED"
	// StatusVoided indicates an invoice has been voided.
	StatusVoided = "VOIDED"

	// HighValueThresholdCents triggers the high-value email notification policy guard.
	HighValueThresholdCents int64 = 100000
)

// Invoice holds the state-based aggregate record persisted in invoicing.invoices.
type Invoice struct {
	ID            string
	CustomerID    string
	CustomerEmail string
	TaxID         string
	Status        string
	FailureReason string
	VoidReason    string
	TotalCents    int64
	PaidCents     int64
	Version       int64
}

// InitialInvoice returns the zero aggregate state for invoiceID.
func InitialInvoice(invoiceID string) Invoice {
	return Invoice{ID: invoiceID}
}

// EvolveInvoice folds an emitted domain event onto state.
//
//nolint:gocritic // hugeParam: matches persistence.Decider value contract
func EvolveInvoice(state Invoice, event any) Invoice {
	switch ev := event.(type) {
	case v1.InvoiceIssued:
		state.ID = ev.InvoiceID
		state.CustomerID = ev.CustomerID
		state.CustomerEmail = ev.CustomerEmail
		state.TaxID = ev.TaxID
		state.TotalCents = ev.TotalCents
		state.Status = StatusDraft
		state.Version++
	case v1.InvoiceSent:
		state.Status = StatusSent
		state.Version++
	case v1.InvoicePaid:
		state.Status = StatusPaid
		state.PaidCents = ev.AmountCents
		state.FailureReason = ""
		state.Version++
	case v1.InvoiceFailed:
		state.Status = StatusFailed
		state.FailureReason = ev.Reason
		state.Version++
	case v1.InvoiceVoided:
		state.Status = StatusVoided
		state.VoidReason = ev.Reason
		state.Version++
	}
	return state
}
