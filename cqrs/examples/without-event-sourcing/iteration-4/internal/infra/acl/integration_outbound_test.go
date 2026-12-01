package acl_test

import (
	"errors"
	"testing"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/events"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/acl"
)

func TestMapDomainEventToIntegration(t *testing.T) {
	t.Parallel()

	placedOut, err := acl.MapDomainEventToIntegration("ord-1", domain.OrderPlaced{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 2500,
	})
	if err != nil {
		t.Fatalf("MapDomainEventToIntegration(OrderPlaced): %v", err)
	}
	placedProto, ok := placedOut.Message.(*events.OrderPlaced)
	if !ok || placedOut.EventName != "OrderPlaced" ||
		placedProto.GetOrderId() != "ord-1" ||
		placedProto.GetCustomerId() != "cust-42" ||
		placedProto.GetTotalCents() != 2500 {
		t.Fatalf("unexpected placed integration event: %+v", placedOut)
	}

	canceledOut, err := acl.MapDomainEventToIntegration("ord-1", domain.OrderCanceled{
		Reason: "payment failed",
	})
	if err != nil {
		t.Fatalf("MapDomainEventToIntegration(OrderCanceled): %v", err)
	}
	canceledProto, ok := canceledOut.Message.(*events.OrderCanceled)
	if !ok || canceledOut.EventName != "OrderCanceled" ||
		canceledProto.GetOrderId() != "ord-1" ||
		canceledProto.GetReason() != "payment failed" {
		t.Fatalf("unexpected canceled integration event: %+v", canceledOut)
	}

	if _, err := acl.MapDomainEventToIntegration("ord-1", struct{}{}); !errors.Is(
		err, acl.ErrUnsupportedDomainEvent,
	) {
		t.Fatalf("unsupported err = %v, want %v", err, acl.ErrUnsupportedDomainEvent)
	}
}
