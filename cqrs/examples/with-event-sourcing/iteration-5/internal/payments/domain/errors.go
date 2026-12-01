package domain

import "errors"

var (
	// ErrInvalidAmount indicates amount_cents was non-positive.
	ErrInvalidAmount = errors.New("payments: amount must be positive")
	// ErrAlreadyCaptured indicates payment was already captured for the order.
	ErrAlreadyCaptured = errors.New("payments: payment already captured")
	// ErrMissingPaymentID indicates payment_id was empty or blank.
	ErrMissingPaymentID = errors.New("payments: payment_id is required")
)

// IsRejection reports whether err is a domain invariant violation rather than an infrastructure error.
func IsRejection(err error) bool {
	return errors.Is(err, ErrInvalidAmount) ||
		errors.Is(err, ErrAlreadyCaptured) ||
		errors.Is(err, ErrMissingPaymentID)
}
