package domain

import "strings"

// DefaultCarrier is Ordering's standard delivery carrier selected on confirmation.
const DefaultCarrier = "express-courier"

// OrderConfirmedNotice carries order confirmation facts from Ordering's internal topic.
type OrderConfirmedNotice struct {
	OrderID         string
	PaidAmountCents int64
}

// FulfillmentPolicy determines shipment dispatch upon order confirmation.
type FulfillmentPolicy struct{}

// PlanFulfillment produces RequestFulfillment using Ordering's domain default carrier.
func (FulfillmentPolicy) PlanFulfillment(ev OrderConfirmedNotice) (RequestFulfillment, bool) {
	if strings.TrimSpace(ev.OrderID) == "" {
		return RequestFulfillment{}, false
	}
	return RequestFulfillment{
		OrderID: ev.OrderID,
		Carrier: DefaultCarrier,
	}, true
}
