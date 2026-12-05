package events

// PaymentDeclined records payment refusal for a payment stream.
type PaymentDeclined struct {
	PaymentID  string `json:"payment_id"`
	CustomerID string `json:"customer_id"`
	Reason     string `json:"reason"`
}
