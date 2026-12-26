package domain

import (
	"strings"

	v1 "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain/events/v1"
)

// IssueInvoice creates a new draft invoice with customer PII encrypted at the persistence boundary.
type IssueInvoice struct {
	InvoiceID     string
	CustomerID    string
	CustomerEmail string
	TaxID         string
	TotalCents    int64
}

// DecideIssueInvoice validates IssueInvoice against current Invoice state.
//
//nolint:gocritic // hugeParam: matches persistence.Decider value contract
func DecideIssueInvoice(state Invoice, cmd IssueInvoice) ([]any, error) {
	if state.Status != "" {
		return nil, ErrAlreadyIssued
	}
	customerID := strings.TrimSpace(cmd.CustomerID)
	if customerID == "" {
		return nil, ErrEmptyCustomerID
	}
	customerEmail := strings.TrimSpace(cmd.CustomerEmail)
	if customerEmail == "" {
		return nil, ErrEmptyCustomerEmail
	}
	taxID := strings.TrimSpace(cmd.TaxID)
	if taxID == "" {
		return nil, ErrEmptyTaxID
	}
	if cmd.TotalCents <= 0 {
		return nil, ErrInvalidAmount
	}
	return []any{v1.InvoiceIssued{
		InvoiceID:     cmd.InvoiceID,
		CustomerID:    customerID,
		CustomerEmail: customerEmail,
		TaxID:         taxID,
		TotalCents:    cmd.TotalCents,
	}}, nil
}
