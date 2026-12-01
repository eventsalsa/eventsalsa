package acl

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	domainevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
	orderingevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/ordering/events"
)

// MarshalOrderIntegrationEvent translates internal Ordering milestones into public Protobuf
// integration contracts. Internal-only facts such as OrderItemAdded return publish=false so
// internal aggregate granularity stays encapsulated inside Ordering.
func MarshalOrderIntegrationEvent(
	orderID string,
	ev any,
) (eventType string, payload []byte, publish bool, err error) {
	var pb proto.Message
	switch e := ev.(type) {
	case domainevents.OrderPlaced:
		eventType = "OrderPlaced"
		pb = &orderingevents.OrderPlaced{
			OrderId:    orderID,
			CustomerId: e.CustomerID,
			TotalCents: e.TotalCents,
		}
	case domainevents.OrderItemAdded:
		return "", nil, false, nil
	case domainevents.OrderConfirmed:
		eventType = "OrderConfirmed"
		pb = &orderingevents.OrderConfirmed{
			OrderId: orderID,
		}
	case domainevents.OrderFulfillmentRequested:
		eventType = "OrderFulfillmentRequested"
		pb = &orderingevents.OrderFulfillmentRequested{
			OrderId: orderID,
			Carrier: e.Carrier,
		}
	default:
		return "", nil, false, fmt.Errorf("%w: %T", ErrUnsupportedEvent, ev)
	}

	raw, err := proto.Marshal(pb)
	if err != nil {
		return "", nil, false, fmt.Errorf("ordering acl: marshal %s: %w", eventType, err)
	}
	return eventType, raw, true, nil
}
