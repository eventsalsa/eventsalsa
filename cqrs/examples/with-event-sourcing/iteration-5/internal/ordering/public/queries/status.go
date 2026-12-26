package queries

// Public OrderSummary status values exposed to delivery and CLI callers.
const (
	StatusDraft                = "DRAFT"
	StatusPlaced               = "PLACED"
	StatusConfirmed            = "CONFIRMED"
	StatusCanceled             = "CANCELED"
	StatusFulfillmentRequested = "FULFILLMENT_REQUESTED"
)
