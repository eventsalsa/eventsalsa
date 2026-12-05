package events

// OrderItemAdded appends quantity units of a SKU to a draft order stream.
type OrderItemAdded struct {
	SKU       string `json:"sku"`
	UnitCents int64  `json:"unit_cents"`
	Quantity  int64  `json:"quantity"`
}
