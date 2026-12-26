// Package cqrs wires public contract adapters, query handlers, and error classification
// for the invoicing bounded context.
package cqrs

import (
	"errors"

	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/domain"
	"eventsalsa.dev/choreo/examples/without-event-sourcing/internal/invoicing/public"
	"eventsalsa.dev/cqrs/command"
)

var rejectionMappings = []struct {
	domainErr error
	publicErr error
}{
	{domain.ErrAlreadyIssued, public.ErrConflict},
	{domain.ErrNotFound, public.ErrNotFound},
	{domain.ErrEmptyCustomerID, public.ErrInvalidCommand},
	{domain.ErrEmptyCustomerEmail, public.ErrInvalidCommand},
	{domain.ErrEmptyTaxID, public.ErrInvalidCommand},
	{domain.ErrInvalidAmount, public.ErrInvalidCommand},
	{domain.ErrNotDraft, public.ErrConflict},
	{domain.ErrNotSent, public.ErrConflict},
	{domain.ErrAlreadySettled, public.ErrConflict},
	{domain.ErrAlreadyPaid, public.ErrConflict},
	{public.ErrInvalidCommand, public.ErrInvalidCommand},
}

// ClassifyError wraps domain refusals with command.Reject and translates them to public sentinels.
func ClassifyError(err error) error {
	for _, m := range rejectionMappings {
		if errors.Is(err, m.domainErr) {
			return command.Reject(errors.Join(m.publicErr, err))
		}
	}
	return err
}
