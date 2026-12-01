package domain

import "errors"

var (
	// ErrAlreadyPlaced indicates an order ID was already initialized.
	ErrAlreadyPlaced = errors.New("ordering: order already placed")
	// ErrNotPlaced indicates a command targeted an unplaced order.
	ErrNotPlaced = errors.New("ordering: order has not been placed")
	// ErrAlreadyConfirmed indicates an order was already confirmed.
	ErrAlreadyConfirmed = errors.New("ordering: order already confirmed")
	// ErrAlreadyCanceled indicates an order was already canceled.
	ErrAlreadyCanceled = errors.New("ordering: order already canceled")
	// ErrInvalidOrderTotal indicates order total_cents was non-positive.
	ErrInvalidOrderTotal = errors.New("ordering: order total must be positive")
	// ErrCancellationReasonRequired indicates cancel reason was empty or blank.
	ErrCancellationReasonRequired = errors.New("ordering: cancellation reason is required")
)
