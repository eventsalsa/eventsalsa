package acl

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/events"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
)

// ErrUnsupportedDomainEvent indicates a domain event has no public integration mapping.
var ErrUnsupportedDomainEvent = errors.New("acl: unsupported domain integration event")

// OutboundIntegrationEvent pairs the public event type name with its serialized Protobuf payload.
type OutboundIntegrationEvent struct {
	Message   proto.Message
	EventName string
}

// MapDomainEventToIntegration translates internal domain facts into public Protobuf contracts.
func MapDomainEventToIntegration(orderID string, ev any) (OutboundIntegrationEvent, error) {
	switch e := ev.(type) {
	case domain.OrderPlaced:
		return OutboundIntegrationEvent{
			EventName: "OrderPlaced",
			Message: &events.OrderPlaced{
				OrderId:    e.OrderID,
				CustomerId: e.CustomerID,
				TotalCents: e.TotalCents,
			},
		}, nil
	case domain.OrderCanceled:
		return OutboundIntegrationEvent{
			EventName: "OrderCanceled",
			Message: &events.OrderCanceled{
				OrderId: orderID,
				Reason:  e.Reason,
			},
		}, nil
	default:
		return OutboundIntegrationEvent{}, fmt.Errorf("%w: %T", ErrUnsupportedDomainEvent, ev)
	}
}
