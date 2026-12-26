package events

// OrderConfirmed records successful payment confirmation for an order.
type OrderConfirmed struct {
	OrderID         string `json:"order_id"`
	PaidAmountCents int64  `json:"paid_amount_cents"`
}
