package events

// PaymentCaptured records successful funds capture for a payment stream.
type PaymentCaptured struct {
	PaymentID   string `json:"payment_id"`
	CustomerID  string `json:"customer_id"`
	AmountCents int64  `json:"amount_cents"`
}
