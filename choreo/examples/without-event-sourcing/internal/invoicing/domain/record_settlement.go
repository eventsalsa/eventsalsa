package domain

import (
	"strings"

	v1 "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain/events/v1"
)

const (
	// SettlementPaid indicates the external payment gateway settled the invoice.
	SettlementPaid = "paid"
)

// RecordSettlement applies an inbound PaymentGateway settlement notification.
type RecordSettlement struct {
	InvoiceID   string
	Status      string
	Reason      string
	AmountCents int64
}

// DecideRecordSettlement validates RecordSettlement against current Invoice state.
//
//nolint:gocritic // hugeParam: matches persistence.Decider value contract
func DecideRecordSettlement(state Invoice, cmd RecordSettlement) ([]any, error) {
	if state.Status == StatusPaid || state.Status == StatusFailed {
		return nil, ErrAlreadySettled
	}
	if state.Status != StatusSent {
		return nil, ErrNotSent
	}
	if strings.EqualFold(strings.TrimSpace(cmd.Status), SettlementPaid) {
		if cmd.AmountCents <= 0 {
			return nil, ErrInvalidAmount
		}
		return []any{v1.InvoicePaid{
			InvoiceID:   cmd.InvoiceID,
			AmountCents: cmd.AmountCents,
		}}, nil
	}
	reason := strings.TrimSpace(cmd.Reason)
	if reason == "" {
		reason = "payment failed"
	}
	return []any{v1.InvoiceFailed{
		InvoiceID: cmd.InvoiceID,
		Reason:    reason,
	}}, nil
}
