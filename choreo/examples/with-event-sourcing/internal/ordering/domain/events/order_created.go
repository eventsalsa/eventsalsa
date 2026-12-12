package events

// OrderCreated initializes a new draft order stream.
type OrderCreated struct {
	CustomerID string `json:"customer_id"`
}
