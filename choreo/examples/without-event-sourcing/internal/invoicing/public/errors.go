// Package public exports versioned contracts and sentinel errors for the invoicing bounded context.
package public

import "errors"

var (
	// ErrInvalidCommand indicates a malformed or incomplete public command payload.
	ErrInvalidCommand = errors.New("invoicing: invalid command")
	// ErrNotFound indicates the requested invoice does not exist.
	ErrNotFound = errors.New("invoicing: invoice not found")
	// ErrConflict indicates a state-transition conflict for an invoice.
	ErrConflict = errors.New("invoicing: invoice conflict")
)
