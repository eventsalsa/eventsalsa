// Package events holds versioned v1 Payments domain event contracts.
package events

// PaymentCaptured records successful funds capture for an order.
type PaymentCaptured struct {
	PaymentID   string `json:"payment_id"`
	OrderID     string `json:"order_id"`
	AmountCents int64  `json:"amount_cents"`
}
