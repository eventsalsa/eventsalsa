package messaging_test

import (
	"testing"
	"uuid"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/messaging"
	"eventsalsa.dev/store"
)

func TestNewIntegrationEventHandlerFiltersAndPropagatesCausation(t *testing.T) {
	t.Parallel()

	handler, err := messaging.NewIntegrationEventHandler(
		func(pe store.PersistedEvent) (any, error) { return pe.EventType, nil },
		func(orderID string, ev any) (string, []byte, bool, error) {
			if ev == "OrderItemAdded" {
				return "", nil, false, nil
			}
			return "OrderConfirmed", []byte("proto-bytes:" + orderID), true, nil
		},
	)
	if err != nil {
		t.Fatalf("NewIntegrationEventHandler: %v", err)
	}

	evID := uuid.New()
	inMsg, err := messaging.MessageFromPersistedEvent(store.PersistedEvent{
		EventID:   evID,
		StreamID:  "ord-55",
		EventType: "OrderConfirmed",
		TraceID:   store.NullString{String: "tr-55", Valid: true},
	})
	if err != nil {
		t.Fatalf("MessageFromPersistedEvent: %v", err)
	}

	outMsgs, err := handler(inMsg)
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if len(outMsgs) != 1 {
		t.Fatalf("len(outMsgs) = %d, want 1", len(outMsgs))
	}
	if outMsgs[0].Metadata.Get(messaging.HeaderCausationID) != evID.String() ||
		outMsgs[0].Metadata.Get(messaging.HeaderTraceID) != "tr-55" ||
		outMsgs[0].Metadata.Get(messaging.HeaderEventType) != "OrderConfirmed" {
		t.Fatalf("unexpected integration metadata: %+v", outMsgs[0].Metadata)
	}

	internalMsg, err := messaging.MessageFromPersistedEvent(store.PersistedEvent{
		EventID:   uuid.New(),
		StreamID:  "ord-55",
		EventType: "OrderItemAdded",
	})
	if err != nil {
		t.Fatalf("MessageFromPersistedEvent internal: %v", err)
	}
	skipped, err := handler(internalMsg)
	if err != nil || len(skipped) != 0 {
		t.Fatalf("expected skipped internal event, got (%v, %v)", skipped, err)
	}
}
