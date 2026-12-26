// Package events holds versioned v1 Ordering domain event contracts.
package events

// OrderPlaced records the initial placement of an order.
type OrderPlaced struct {
	OrderID    string `json:"order_id"`
	CustomerID string `json:"customer_id"`
	TotalCents int64  `json:"total_cents"`
}
