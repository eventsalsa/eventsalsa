package acl_test

import (
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	domainevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/acl"
	orderingevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/ordering/events"
)

func TestMarshalOrderIntegrationEvent(t *testing.T) {
	t.Parallel()

	name, raw, publish, err := acl.MarshalOrderIntegrationEvent("ord-1", domainevents.OrderPlaced{
		CustomerID: "cust-42",
		TotalCents: 10000,
	})
	if err != nil || !publish || name != "OrderPlaced" {
		t.Fatalf("OrderPlaced = (%q, %v, %v)", name, publish, err)
	}
	var placed orderingevents.OrderPlaced
	if uErr := proto.Unmarshal(raw, &placed); uErr != nil {
		t.Fatalf("unmarshal placed: %v", uErr)
	}
	if placed.GetOrderId() != "ord-1" || placed.GetTotalCents() != 10000 {
		t.Fatalf("unexpected OrderPlaced proto: %+v", &placed)
	}

	name, _, publish, err = acl.MarshalOrderIntegrationEvent("ord-1", domainevents.OrderItemAdded{
		SKU:       "sku-1",
		UnitCents: 500,
		Quantity:  1,
	})
	if err != nil || publish || name != "" {
		t.Fatalf("OrderItemAdded should remain internal; got (%q, %v, %v)", name, publish, err)
	}

	_, _, _, err = acl.MarshalOrderIntegrationEvent("ord-1", struct{}{})
	if !errors.Is(err, acl.ErrUnsupportedEvent) {
		t.Fatalf("err = %v, want ErrUnsupportedEvent", err)
	}
}
