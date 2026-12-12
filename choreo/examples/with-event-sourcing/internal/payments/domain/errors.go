package domain

import "errors"

var (
	// ErrEmptyCustomerID indicates customer_id was empty or blank.
	ErrEmptyCustomerID = errors.New("payments: customer_id is required")
	// ErrInvalidAmount indicates amount_cents was non-positive.
	ErrInvalidAmount = errors.New("payments: amount_cents must be positive")
	// ErrAlreadyProcessed indicates a payment stream has already settled.
	ErrAlreadyProcessed = errors.New("payments: payment already processed")
)
