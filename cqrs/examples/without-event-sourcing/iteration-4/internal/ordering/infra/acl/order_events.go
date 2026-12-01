package acl

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/events"
)

// MarshalOrderIntegrationEvent translates internal ordering facts into serialized Protobuf contracts.
func MarshalOrderIntegrationEvent(
	orderID string,
	ev any,
) (eventType string, payload []byte, publish bool, err error) {
	var pb proto.Message
	switch e := ev.(type) {
	case domain.OrderPlaced:
		eventType = "OrderPlaced"
		pb = &orderingevents.OrderPlaced{
			OrderId:    e.OrderID,
			CustomerId: e.CustomerID,
			TotalCents: e.TotalCents,
		}
	case domain.OrderConfirmed:
		eventType = "OrderConfirmed"
		pb = &orderingevents.OrderConfirmed{
			OrderId: orderID,
		}
	case domain.OrderCanceled:
		eventType = "OrderCanceled"
		pb = &orderingevents.OrderCanceled{
			OrderId: orderID,
			Reason:  e.Reason,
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
