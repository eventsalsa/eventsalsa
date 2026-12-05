package events

// OrderConfirmed records confirmed payment coverage for an order stream.
type OrderConfirmed struct {
	PaidAmountCents int64 `json:"paid_amount_cents"`
}
