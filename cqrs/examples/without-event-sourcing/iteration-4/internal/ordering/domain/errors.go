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
	// ErrNotConfirmed indicates fulfillment requires a confirmed order.
	ErrNotConfirmed = errors.New("ordering: order has not been confirmed")
	// ErrAlreadyFulfillmentRequested indicates fulfillment was already initiated.
	ErrAlreadyFulfillmentRequested = errors.New("ordering: fulfillment already requested")
	// ErrInvalidOrderTotal indicates order total_cents was non-positive.
	ErrInvalidOrderTotal = errors.New("ordering: order total must be positive")
	// ErrCancellationReasonRequired indicates cancel reason was empty or blank.
	ErrCancellationReasonRequired = errors.New("ordering: cancellation reason is required")
	// ErrEmptyCarrier indicates fulfillment carrier was empty or blank.
	ErrEmptyCarrier = errors.New("ordering: fulfillment carrier is required")
	// ErrInvalidPaymentAmount indicates confirmed payment amount was non-positive.
	ErrInvalidPaymentAmount = errors.New("ordering: paid amount must be positive")
	// ErrInsufficientPayment indicates captured funds fell short of order total.
	ErrInsufficientPayment = errors.New("ordering: captured payment is less than order total")
)

// IsRejection reports whether err represents a deterministic business rule violation.
func IsRejection(err error) bool {
	return errors.Is(err, ErrAlreadyPlaced) ||
		errors.Is(err, ErrNotPlaced) ||
		errors.Is(err, ErrAlreadyConfirmed) ||
		errors.Is(err, ErrAlreadyCanceled) ||
		errors.Is(err, ErrNotConfirmed) ||
		errors.Is(err, ErrAlreadyFulfillmentRequested) ||
		errors.Is(err, ErrInvalidOrderTotal) ||
		errors.Is(err, ErrCancellationReasonRequired) ||
		errors.Is(err, ErrEmptyCarrier) ||
		errors.Is(err, ErrInvalidPaymentAmount) ||
		errors.Is(err, ErrInsufficientPayment)
}
