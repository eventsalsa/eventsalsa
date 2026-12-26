package domain

import (
	v1 "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain/events/v1"
)

// SendInvoice marks a draft invoice as sent so BillingPolicy dispatches outbound integrations.
type SendInvoice struct {
	InvoiceID string
}

// DecideSendInvoice validates SendInvoice against current Invoice state.
//
//nolint:gocritic // hugeParam: matches persistence.Decider value contract
func DecideSendInvoice(state Invoice, cmd SendInvoice) ([]any, error) {
	if state.Status == "" {
		return nil, ErrNotFound
	}
	if state.Status != StatusDraft {
		return nil, ErrNotDraft
	}
	return []any{v1.InvoiceSent{
		InvoiceID:  cmd.InvoiceID,
		TotalCents: state.TotalCents,
	}}, nil
}
