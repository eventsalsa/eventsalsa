package domain

import (
	"strings"

	v1 "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain/events/v1"
)

// VoidInvoice cancels an unpaid invoice. Voiding an already-voided invoice is an idempotent no-op.
type VoidInvoice struct {
	InvoiceID string
	Reason    string
}

// DecideVoidInvoice validates VoidInvoice against current Invoice state.
//
//nolint:gocritic // hugeParam: matches persistence.Decider value contract
func DecideVoidInvoice(state Invoice, cmd VoidInvoice) ([]any, error) {
	if state.Status == "" {
		return nil, ErrNotFound
	}
	if state.Status == StatusVoided {
		return nil, nil
	}
	if state.Status == StatusPaid {
		return nil, ErrAlreadyPaid
	}
	reason := strings.TrimSpace(cmd.Reason)
	if reason == "" {
		reason = "voided by accountant"
	}
	return []any{v1.InvoiceVoided{
		InvoiceID: cmd.InvoiceID,
		Reason:    reason,
	}}, nil
}
