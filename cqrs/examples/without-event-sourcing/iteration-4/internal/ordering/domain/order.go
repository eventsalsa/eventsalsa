package domain

// Order lifecycle statuses stored in ordering.orders.
const (
	StatusPlaced               = "PLACED"
	StatusConfirmed            = "CONFIRMED"
	StatusCanceled             = "CANCELED"
	StatusFulfillmentRequested = "FULFILLMENT_REQUESTED"
)

// Order holds the write-side decision state for one order aggregate.
type Order struct {
	ID                 string
	CustomerID         string
	Status             string
	CancelReason       string
	FulfillmentCarrier string
	TotalCents         int64
	PaidAmountCents    int64
}

// InitialOrder constructs the zero Order decision state for orderID.
func InitialOrder(orderID string) Order {
	return Order{ID: orderID}
}

// EvolveOrder folds one domain event onto Order state without side effects.
//
//nolint:gocritic // hugeParam: matches persistence.Decider value signature
func EvolveOrder(state Order, ev any) Order {
	switch e := ev.(type) {
	case OrderPlaced:
		state.ID = e.OrderID
		state.CustomerID = e.CustomerID
		state.Status = StatusPlaced
		state.TotalCents = e.TotalCents
	case OrderConfirmed:
		state.Status = StatusConfirmed
		state.PaidAmountCents = e.PaidAmountCents
	case OrderCanceled:
		state.Status = StatusCanceled
		state.CancelReason = e.Reason
	case FulfillmentRequested:
		state.Status = StatusFulfillmentRequested
		state.FulfillmentCarrier = e.Carrier
	}
	return state
}
