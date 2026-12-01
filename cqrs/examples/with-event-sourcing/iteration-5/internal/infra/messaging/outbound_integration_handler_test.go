package messaging_test

import (
	"testing"
	"uuid"

	"google.golang.org/protobuf/proto"

	intevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/messaging"
	"eventsalsa.dev/store"
)

func TestOutboundIntegrationHandlerFiltersAndMapsMilestones(t *testing.T) {
	t.Parallel()

	handler := messaging.NewOutboundIntegrationHandler()

	// OrderItemAdded is an internal-only event and produces no integration message.
	itemMsg, err := messaging.MessageFromPersistedEvent(store.PersistedEvent{
		EventID:      uuid.New(),
		StreamID:     "ord-1",
		EventType:    "OrderItemAdded",
		EventVersion: 1,
		Payload:      []byte(`{"sku":"sku-salsa","unit_cents":2500,"quantity":2}`),
	})
	if err != nil {
		t.Fatalf("MessageFromPersistedEvent: %v", err)
	}
	out, err := handler(itemMsg)
	if err != nil || len(out) != 0 {
		t.Fatalf("OrderItemAdded handler = (%v, %v), want ([], nil)", out, err)
	}

	// OrderFulfillmentRequested produces a public integration Protobuf message.
	fulfillID := uuid.New()
	fulfillMsg, err := messaging.MessageFromPersistedEvent(store.PersistedEvent{
		EventID:      fulfillID,
		StreamID:     "ord-1",
		EventType:    "OrderFulfillmentRequested",
		EventVersion: 1,
		Payload:      []byte(`{"carrier":"fast-freight"}`),
		TraceID:      store.NullString{String: "trace-out", Valid: true},
	})
	if err != nil {
		t.Fatalf("MessageFromPersistedEvent fulfill: %v", err)
	}
	out, err = handler(fulfillMsg)
	if err != nil || len(out) != 1 {
		t.Fatalf("OrderFulfillmentRequested handler = (%v, %v), want 1 msg", out, err)
	}

	var decoded intevents.OrderFulfillmentRequested
	if uErr := proto.Unmarshal(out[0].Payload, &decoded); uErr != nil {
		t.Fatalf("proto.Unmarshal: %v", uErr)
	}
	if decoded.GetOrderId() != "ord-1" || decoded.GetCarrier() != "fast-freight" {
		t.Fatalf("unexpected integration proto: %+v", &decoded)
	}
	if out[0].Metadata.Get(messaging.HeaderTraceID) != "trace-out" ||
		out[0].Metadata.Get(messaging.HeaderCausationID) != fulfillID.String() {
		t.Fatalf("unexpected outbound metadata: %+v", out[0].Metadata)
	}
}
