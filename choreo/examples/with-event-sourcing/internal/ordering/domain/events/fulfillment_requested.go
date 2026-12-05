package events

// FulfillmentRequested records carrier dispatch initiation for a confirmed order stream.
type FulfillmentRequested struct {
	Carrier string `json:"carrier"`
}
