package domain

import "strings"

// FulfillmentPolicy determines shipment dispatch upon order confirmation.
type FulfillmentPolicy struct {
	DefaultCarrier string
}

// PlanFulfillment produces RequestFulfillment when a confirmed order is eligible.
func (p FulfillmentPolicy) PlanFulfillment(ev OrderConfirmed) (RequestFulfillment, bool) {
	if strings.TrimSpace(ev.OrderID) == "" || strings.TrimSpace(p.DefaultCarrier) == "" {
		return RequestFulfillment{}, false
	}
	return RequestFulfillment{
		OrderID: ev.OrderID,
		Carrier: p.DefaultCarrier,
	}, true
}
