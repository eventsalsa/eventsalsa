package events

// OrderPlaced marks a draft order finalized with its total amount for payment collection.
type OrderPlaced struct {
	CustomerID string `json:"customer_id"`
	TotalCents int64  `json:"total_cents"`
}
