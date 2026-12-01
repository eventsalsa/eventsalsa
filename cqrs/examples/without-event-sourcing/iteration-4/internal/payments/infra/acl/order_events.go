package acl

import (
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	orderingevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/events"
	paymentscommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/payments/commands"
)

// TranslateOrderEvent decodes Ordering integration events into native Payments commands
// (returning nil, nil for ordering lifecycle events that Payments does not act upon).
func TranslateOrderEvent(eventType string, payload []byte) (any, error) {
	if eventType != "OrderPlaced" {
		return nil, nil
	}

	var ev orderingevents.OrderPlaced
	if err := proto.Unmarshal(payload, &ev); err != nil {
		return nil, messaging.Permanent(fmt.Errorf("%w: %w", ErrInvalidOrderEvent, err))
	}
	if strings.TrimSpace(ev.GetOrderId()) == "" {
		return nil, messaging.Permanent(ErrInvalidOrderEvent)
	}
	return &paymentscommands.ProcessPayment{
		OrderId:     ev.GetOrderId(),
		CustomerId:  ev.GetCustomerId(),
		AmountCents: ev.GetTotalCents(),
	}, nil
}
