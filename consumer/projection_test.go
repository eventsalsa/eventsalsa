package consumer

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"eventsalsa.dev/store"
)

func TestOnStreamTypes(t *testing.T) {
	mockProj := &recordingProjection{name: "test-proj"}
	entry := registrationForTest(t, mockProj, OnStreamTypes("order", "invoice"))

	if entry.name != "test-proj" {
		t.Fatalf("entry.name = %q, want %q", entry.name, "test-proj")
	}

	ctx := context.Background()

	events := []store.PersistedEvent{
		{
			EventID:    uuid.New(),
			StreamType: "order",
			EventType:  "OrderCreated",
		},
		{
			EventID:    uuid.New(),
			StreamType: "user",
			EventType:  "UserRegistered",
		},
	}

	handled, err := entry.applier.apply(ctx, nil, events)
	if err != nil {
		t.Fatalf("apply() error = %v", err)
	}
	if handled != 1 {
		t.Fatalf("handled = %d, want 1", handled)
	}
	if len(mockProj.handled) != 1 || mockProj.handled[0].StreamType != "order" {
		t.Fatalf("expected 1 handled order event, got %v", mockProj.handled)
	}
}

func TestOnStreamTypesEmptyAllowsAll(t *testing.T) {
	mockProj := &recordingProjection{name: "test-proj"}
	entry := registrationForTest(t, mockProj, OnStreamTypes())

	ctx := context.Background()
	event := store.PersistedEvent{
		EventID:    uuid.New(),
		StreamType: "anything",
	}
	if _, err := entry.applier.apply(ctx, nil, []store.PersistedEvent{event}); err != nil {
		t.Fatalf("apply() error = %v", err)
	}
	if len(mockProj.handled) != 1 {
		t.Fatalf("expected 1 handled event, got %d", len(mockProj.handled))
	}
}

func TestOnEventTypes(t *testing.T) {
	mockProj := &recordingProjection{name: "test-proj"}
	entry := registrationForTest(t, mockProj, OnEventTypes("OrderPlaced", "OrderCancelled"))

	if entry.name != "test-proj" {
		t.Fatalf("entry.name = %q, want %q", entry.name, "test-proj")
	}

	ctx := context.Background()

	events := []store.PersistedEvent{
		{
			EventID:    uuid.New(),
			StreamType: "order",
			EventType:  "OrderPlaced",
		},
		{
			EventID:    uuid.New(),
			StreamType: "order",
			EventType:  "PaymentReceived",
		},
	}
	if _, err := entry.applier.apply(ctx, nil, events); err != nil {
		t.Fatalf("apply() error = %v", err)
	}
	if len(mockProj.handled) != 1 || mockProj.handled[0].EventType != "OrderPlaced" {
		t.Fatalf("expected 1 handled OrderPlaced event, got %v", mockProj.handled)
	}
}
