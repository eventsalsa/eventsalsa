package acl

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"

	intevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/events"
	domainevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/domain/events"
)

// ErrUnsupportedDomainEvent indicates an unknown domain event could not be inspected.
var ErrUnsupportedDomainEvent = errors.New("acl: unsupported domain event type")

// OutboundIntegrationEvent wraps an external integration Protobuf contract and its public name.
type OutboundIntegrationEvent struct {
	Message   proto.Message
	EventName string
}

// MapDomainEventToIntegration translates internal domain milestones into public Protobuf events.
//
// Internal-only events (such as OrderItemAdded) return ok=false, err=nil so implementation details
// stay encapsulated inside the Orders bounded context without leaking over integration topics.
func MapDomainEventToIntegration(orderID string, ev any) (out OutboundIntegrationEvent, ok bool, err error) {
	switch e := ev.(type) {
	case domainevents.OrderPlaced:
		return OutboundIntegrationEvent{
			EventName: "OrderPlaced",
			Message: &intevents.OrderPlaced{
				OrderId:    orderID,
				CustomerId: e.CustomerID,
				TotalCents: e.TotalCents,
			},
		}, true, nil
	case domainevents.OrderItemAdded:
		return OutboundIntegrationEvent{}, false, nil
	case domainevents.OrderConfirmed:
		return OutboundIntegrationEvent{
			EventName: "OrderConfirmed",
			Message: &intevents.OrderConfirmed{
				OrderId: orderID,
			},
		}, true, nil
	case domainevents.OrderFulfillmentRequested:
		return OutboundIntegrationEvent{
			EventName: "OrderFulfillmentRequested",
			Message: &intevents.OrderFulfillmentRequested{
				OrderId: orderID,
				Carrier: e.Carrier,
			},
		}, true, nil
	default:
		return OutboundIntegrationEvent{}, false, fmt.Errorf("%w: %T", ErrUnsupportedDomainEvent, ev)
	}
}
