package events

// Public Protobuf integration event topics owned by Ordering.
const (
	OrderPlacedTopic          = "ordering.integration.order_placed.v1"
	OrderConfirmedTopic       = "ordering.integration.order_confirmed.v1"
	OrderCanceledTopic        = "ordering.integration.order_canceled.v1"
	FulfillmentRequestedTopic = "ordering.integration.fulfillment_requested.v1"
)
