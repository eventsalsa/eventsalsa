package events

// FulfillmentRequested records carrier dispatch initiation for a confirmed order.
type FulfillmentRequested struct {
	OrderID string `json:"order_id"`
	Carrier string `json:"carrier"`
}
