package domain

import "strings"

// DefaultCarrier is Ordering's standard delivery carrier selected on confirmation.
const DefaultCarrier = "express-courier"

// FulfillmentPolicy determines shipment dispatch upon order confirmation.
type FulfillmentPolicy struct{}

// PlanFulfillment produces RequestFulfillment when a confirmed order is eligible.
func (FulfillmentPolicy) PlanFulfillment(ev OrderConfirmed) (RequestFulfillment, bool) {
	if strings.TrimSpace(ev.OrderID) == "" {
		return RequestFulfillment{}, false
	}
	return RequestFulfillment{
		OrderID: ev.OrderID,
		Carrier: DefaultCarrier,
	}, true
}
