package domain

import "errors"

var (
	// ErrAlreadyCollected indicates payment collection was already decided for this order.
	ErrAlreadyCollected = errors.New("payments: payment already recorded for order")
	// ErrInvalidAmount indicates payment amount_cents was non-positive.
	ErrInvalidAmount = errors.New("payments: payment amount must be positive")
)

// IsRejection reports whether err represents a business invariant violation.
func IsRejection(err error) bool {
	return errors.Is(err, ErrAlreadyCollected) ||
		errors.Is(err, ErrInvalidAmount)
}
