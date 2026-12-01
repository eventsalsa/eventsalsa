package events

// OrderFulfillmentRequested records asynchronous fulfillment dispatch for a confirmed order.
type OrderFulfillmentRequested struct {
	Carrier string `json:"carrier"`
}
