package domain

import "errors"

var (
	// ErrAlreadyProcessed indicates a payment was already settled for the order.
	ErrAlreadyProcessed = errors.New("payments: payment already processed for order")
	// ErrInvalidAmount indicates amount_cents was non-positive.
	ErrInvalidAmount = errors.New("payments: payment amount must be positive")
)
