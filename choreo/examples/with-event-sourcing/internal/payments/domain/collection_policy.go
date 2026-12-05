package domain

// PlacedOrderNotice represents order placement facts translated into Payments' ubiquitous language.
type PlacedOrderNotice struct {
	OrderID    string
	CustomerID string
	TotalCents int64
}

// CollectionPolicy determines when Payments initiates collection for a newly placed order.
type CollectionPolicy struct{}

// OnOrderPlaced plans a CollectPayment command when order amount is positive.
func (CollectionPolicy) OnOrderPlaced(order PlacedOrderNotice) (CollectPayment, bool) {
	if order.OrderID == "" || order.TotalCents <= 0 {
		return CollectPayment{}, false
	}
	return CollectPayment{
		OrderID:     order.OrderID,
		CustomerID:  order.CustomerID,
		AmountCents: order.TotalCents,
	}, true
}
