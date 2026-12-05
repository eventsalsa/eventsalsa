package domain

import "errors"

var (
	// ErrAlreadyCreated indicates an order stream already exists.
	ErrAlreadyCreated = errors.New("ordering: order already created")
	// ErrNotCreated indicates a command targeted an uninitialized order stream.
	ErrNotCreated = errors.New("ordering: order has not been created")
	// ErrEmptyCustomerID indicates customer_id was empty or blank.
	ErrEmptyCustomerID = errors.New("ordering: customer_id is required")
	// ErrAlreadyPlaced indicates an order has already been submitted.
	ErrAlreadyPlaced = errors.New("ordering: order already placed")
	// ErrEmptyOrder indicates an order cannot be placed with zero items or non-positive total.
	ErrEmptyOrder = errors.New("ordering: order must contain at least one item")
	// ErrEmptySKU indicates SKU was empty or blank.
	ErrEmptySKU = errors.New("ordering: sku is required")
	// ErrInvalidAmount indicates item unit_cents or quantity was non-positive.
	ErrInvalidAmount = errors.New("ordering: unit_cents and quantity must be positive")
	// ErrNotPlaced indicates confirmation or decline targeted an order not yet placed.
	ErrNotPlaced = errors.New("ordering: order has not been placed")
	// ErrAlreadyConfirmed indicates an order was already confirmed.
	ErrAlreadyConfirmed = errors.New("ordering: order already confirmed")
	// ErrAlreadyCanceled indicates an order was already canceled.
	ErrAlreadyCanceled = errors.New("ordering: order already canceled")
	// ErrNotConfirmed indicates fulfillment requires a confirmed order.
	ErrNotConfirmed = errors.New("ordering: order has not been confirmed")
	// ErrAlreadyFulfillmentRequested indicates fulfillment was already initiated.
	ErrAlreadyFulfillmentRequested = errors.New("ordering: fulfillment already requested")
	// ErrInvalidPaymentAmount indicates confirmed payment amount was non-positive.
	ErrInvalidPaymentAmount = errors.New("ordering: paid amount must be positive")
	// ErrInsufficientPayment indicates captured funds fell short of order total.
	ErrInsufficientPayment = errors.New("ordering: captured payment is less than order total")
	// ErrCancellationReasonRequired indicates cancel reason was empty or blank.
	ErrCancellationReasonRequired = errors.New("ordering: cancellation reason is required")
	// ErrEmptyCarrier indicates fulfillment carrier was empty or blank.
	ErrEmptyCarrier = errors.New("ordering: fulfillment carrier is required")
)

var rejectionSentinels = []error{
	ErrAlreadyCreated,
	ErrNotCreated,
	ErrEmptyCustomerID,
	ErrAlreadyPlaced,
	ErrEmptyOrder,
	ErrEmptySKU,
	ErrInvalidAmount,
	ErrNotPlaced,
	ErrAlreadyConfirmed,
	ErrAlreadyCanceled,
	ErrNotConfirmed,
	ErrAlreadyFulfillmentRequested,
	ErrInvalidPaymentAmount,
	ErrInsufficientPayment,
	ErrCancellationReasonRequired,
	ErrEmptyCarrier,
}

// IsRejection reports whether err represents a deterministic business rule violation.
func IsRejection(err error) bool {
	for _, target := range rejectionSentinels {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}
