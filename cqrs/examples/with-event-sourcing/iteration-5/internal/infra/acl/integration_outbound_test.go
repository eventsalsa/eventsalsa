package acl_test

import (
	"errors"
	"testing"

	intevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/events"
	domainevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/domain/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/acl"
)

func TestMapDomainEventToIntegration(t *testing.T) {
	t.Parallel()

	out, ok, err := acl.MapDomainEventToIntegration("ord-1", domainevents.OrderPlaced{
		CustomerID: "cust-42",
		TotalCents: 10000,
	})
	if err != nil || !ok {
		t.Fatalf("OrderPlaced = (%+v, %v, %v)", out, ok, err)
	}
	placed, isPlaced := out.Message.(*intevents.OrderPlaced)
	if !isPlaced || placed.GetOrderId() != "ord-1" || placed.GetTotalCents() != 10000 {
		t.Fatalf("unexpected OrderPlaced integration proto: %+v", out.Message)
	}

	// OrderItemAdded remains internal to Orders BC and is intentionally omitted from outbound contracts.
	if _, itemOK, itemErr := acl.MapDomainEventToIntegration(
		"ord-1", domainevents.OrderItemAdded{SKU: "s", UnitCents: 10, Quantity: 1},
	); itemErr != nil || itemOK {
		t.Fatalf("OrderItemAdded = (ok=%v, err=%v), want (false, nil)", itemOK, itemErr)
	}

	out, ok, err = acl.MapDomainEventToIntegration("ord-1", domainevents.OrderConfirmed{})
	if err != nil || !ok || out.EventName != "OrderConfirmed" {
		t.Fatalf("OrderConfirmed = (%+v, %v, %v)", out, ok, err)
	}

	out, ok, err = acl.MapDomainEventToIntegration(
		"ord-1", domainevents.OrderFulfillmentRequested{Carrier: "fast-freight"},
	)
	if err != nil || !ok {
		t.Fatalf("OrderFulfillmentRequested = (%+v, %v, %v)", out, ok, err)
	}
	fulfill, isFulfill := out.Message.(*intevents.OrderFulfillmentRequested)
	if !isFulfill || fulfill.GetCarrier() != "fast-freight" {
		t.Fatalf("unexpected OrderFulfillmentRequested proto: %+v", out.Message)
	}

	if _, _, err = acl.MapDomainEventToIntegration("ord-1", struct{}{}); !errors.Is(
		err, acl.ErrUnsupportedDomainEvent,
	) {
		t.Fatalf("unknown err = %v, want %v", err, acl.ErrUnsupportedDomainEvent)
	}
}
