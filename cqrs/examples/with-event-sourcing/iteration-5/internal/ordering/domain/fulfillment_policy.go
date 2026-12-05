package domain

import "strings"

// OrderConfirmedNotice carries order confirmation facts from Ordering's internal topic.
type OrderConfirmedNotice struct {
	OrderID         string
	PaidAmountCents int64
}

// FulfillmentPolicy determines shipment dispatch upon order confirmation.
type FulfillmentPolicy struct {
	DefaultCarrier string
}

// PlanFulfillment produces RequestFulfillment when a confirmed order is eligible.
func (p FulfillmentPolicy) PlanFulfillment(ev OrderConfirmedNotice) (RequestFulfillment, bool) {
	if strings.TrimSpace(ev.OrderID) == "" || strings.TrimSpace(p.DefaultCarrier) == "" {
		return RequestFulfillment{}, false
	}
	return RequestFulfillment{
		OrderID: ev.OrderID,
		Carrier: p.DefaultCarrier,
	}, true
}
