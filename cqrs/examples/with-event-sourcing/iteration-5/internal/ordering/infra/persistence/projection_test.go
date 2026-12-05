package persistence_test

import (
	"context"
	"errors"
	"testing"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	"eventsalsa.dev/store"
)

func TestOrderSummaryProjectionMetadataAndInvalidEvents(t *testing.T) {
	t.Parallel()

	proj := &persistence.OrderSummaryProjection{}
	if proj.Name() != "ordering_order_summaries" {
		t.Fatalf("Name = %q, want ordering_order_summaries", proj.Name())
	}

	if err := proj.Handle(context.Background(), nil, store.PersistedEvent{
		EventType:    "UnknownEvent",
		EventVersion: 1,
		Payload:      []byte(`{}`),
	}); !errors.Is(err, store.ErrUnknownEvent) {
		t.Fatalf("unknown event err = %v, want %v", err, store.ErrUnknownEvent)
	}

	for _, eventType := range []string{"OrderCreated", "OrderItemAdded", "OrderPlaced", "OrderConfirmed"} {
		if err := proj.Handle(context.Background(), nil, store.PersistedEvent{
			EventType:    eventType,
			EventVersion: 1,
			Payload:      []byte(`{broken-json`),
		}); err == nil {
			t.Fatalf("expected unmarshal error for invalid %s JSON payload", eventType)
		}
	}
}
