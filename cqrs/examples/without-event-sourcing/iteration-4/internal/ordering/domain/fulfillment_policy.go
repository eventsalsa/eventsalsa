package domain

import (
	"strings"

	eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain/events/v1"
)

// DefaultCarrier is Ordering's standard delivery carrier selected on confirmation.
const DefaultCarrier = "express-courier"

// FulfillmentPolicy determines shipment dispatch upon order confirmation.
type FulfillmentPolicy struct{}

// PlanFulfillment produces RequestFulfillment when a confirmed order is eligible.
func (FulfillmentPolicy) PlanFulfillment(ev eventsv1.OrderConfirmed) (RequestFulfillment, bool) {
	if strings.TrimSpace(ev.OrderID) == "" {
		return RequestFulfillment{}, false
	}
	return RequestFulfillment{
		OrderID: ev.OrderID,
		Carrier: DefaultCarrier,
	}, true
}
