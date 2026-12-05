package domain

import "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"

// Order lifecycle statuses projected for queries and decision guards.
const (
	StatusDraft                = "DRAFT"
	StatusPlaced               = "PLACED"
	StatusConfirmed            = "CONFIRMED"
	StatusCanceled             = "CANCELED"
	StatusFulfillmentRequested = "FULFILLMENT_REQUESTED"
)

// Order holds pure write-side decision state reconstituted from snapshots and domain events.
// Version counts applied domain events so snapshot infrastructure verifies state parity.
type Order struct {
	ID                 string `json:"id"`
	CustomerID         string `json:"customer_id"`
	Status             string `json:"status"`
	CancelReason       string `json:"cancel_reason,omitempty"`
	FulfillmentCarrier string `json:"fulfillment_carrier,omitempty"`
	TotalCents         int64  `json:"total_cents"`
	PaidAmountCents    int64  `json:"paid_amount_cents"`
	ItemCount          int64  `json:"item_count"`
	Version            int64  `json:"version"`
}

// InitialOrder constructs the zero decision state for orderID.
func InitialOrder(orderID string) Order {
	return Order{ID: orderID}
}

// EvolveOrder folds one domain event onto Order state without side effects.
//
//nolint:gocritic // hugeParam: matches persistence.Decider value signature
func EvolveOrder(state Order, ev any) Order {
	switch e := ev.(type) {
	case events.OrderCreated:
		state.CustomerID = e.CustomerID
		state.Status = StatusDraft
		state.Version++
	case events.OrderItemAdded:
		state.ItemCount += e.Quantity
		state.TotalCents += e.UnitCents * e.Quantity
		state.Version++
	case events.OrderPlaced:
		state.CustomerID = e.CustomerID
		state.TotalCents = e.TotalCents
		state.Status = StatusPlaced
		state.Version++
	case events.OrderConfirmed:
		state.Status = StatusConfirmed
		state.PaidAmountCents = e.PaidAmountCents
		state.Version++
	case events.OrderCanceled:
		state.Status = StatusCanceled
		state.CancelReason = e.Reason
		state.Version++
	case events.FulfillmentRequested:
		state.Status = StatusFulfillmentRequested
		state.FulfillmentCarrier = e.Carrier
		state.Version++
	}
	return state
}
