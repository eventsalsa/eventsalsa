package events

// Public Protobuf integration event topics owned by Ordering.
const (
	OrderPlacedTopic          = "ordering.order_placed.v1"
	OrderConfirmedTopic       = "ordering.order_confirmed.v1"
	OrderCanceledTopic        = "ordering.order_canceled.v1"
	FulfillmentRequestedTopic = "ordering.fulfillment_requested.v1"
)
