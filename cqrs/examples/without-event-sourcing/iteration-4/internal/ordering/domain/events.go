package domain

// OrderPlaced records the initial placement of an order.
type OrderPlaced struct {
	OrderID    string `json:"order_id"`
	CustomerID string `json:"customer_id"`
	TotalCents int64  `json:"total_cents"`
}

// OrderConfirmed records successful payment confirmation for an order.
type OrderConfirmed struct {
	OrderID         string `json:"order_id"`
	PaidAmountCents int64  `json:"paid_amount_cents"`
}

// OrderCanceled records order cancellation with a domain reason.
type OrderCanceled struct {
	OrderID string `json:"order_id"`
	Reason  string `json:"reason"`
}

// FulfillmentRequested records carrier dispatch initiation for a confirmed order.
type FulfillmentRequested struct {
	OrderID string `json:"order_id"`
	Carrier string `json:"carrier"`
}
