package events

// OrderCanceled records order cancellation with a domain reason.
type OrderCanceled struct {
	Reason string `json:"reason"`
}
