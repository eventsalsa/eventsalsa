package events

// OrderCanceled records order cancellation with a domain reason.
type OrderCanceled struct {
	OrderID string `json:"order_id"`
	Reason  string `json:"reason"`
}
