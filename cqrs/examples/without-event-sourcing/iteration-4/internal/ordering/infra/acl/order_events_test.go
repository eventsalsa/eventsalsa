package acl_test

import (
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/acl"
	orderingevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/events"
)

func TestMarshalOrderIntegrationEvent(t *testing.T) {
	name, raw, publish, err := acl.MarshalOrderIntegrationEvent("ord-1", domain.OrderPlaced{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 14900,
	})
	if err != nil {
		t.Fatalf("MarshalOrderIntegrationEvent(OrderPlaced): %v", err)
	}
	if !publish || name != "OrderPlaced" {
		t.Fatalf("got (%q, publish=%v), want (OrderPlaced, true)", name, publish)
	}

	var placed orderingevents.OrderPlaced
	if err := proto.Unmarshal(raw, &placed); err != nil {
		t.Fatalf("unmarshal placed proto: %v", err)
	}
	if placed.GetOrderId() != "ord-1" || placed.GetTotalCents() != 14900 {
		t.Fatalf("unexpected decoded proto: %+v", &placed)
	}

	_, _, _, err = acl.MarshalOrderIntegrationEvent("ord-1", struct{}{})
	if !errors.Is(err, acl.ErrUnsupportedEvent) {
		t.Fatalf("err = %v, want ErrUnsupportedEvent", err)
	}
}
