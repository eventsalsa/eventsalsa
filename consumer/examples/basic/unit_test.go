package main

import (
	"testing"

	"eventsalsa.dev/store"
)

func TestDecodeOrderPayload(t *testing.T) {
	t.Run("valid payload", func(t *testing.T) {
		payload, err := decodeOrderPayload(store.PersistedEvent{
			StreamID:  "ord-1",
			EventType: eventPlaced,
			Payload:   []byte(`{"order_id":"ord-1","total_cents":2500}`),
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if payload.OrderID != "ord-1" || payload.TotalCents != 2500 {
			t.Fatalf("unexpected payload: %+v", payload)
		}
	})

	t.Run("malformed JSON fails loudly", func(t *testing.T) {
		if _, err := decodeOrderPayload(store.PersistedEvent{
			StreamID:  "ord-bad",
			EventType: eventPlaced,
			Payload:   []byte(`{invalid`),
		}); err == nil {
			t.Fatal("expected error for malformed JSON")
		}
	})

	t.Run("missing order_id fails loudly", func(t *testing.T) {
		if _, err := decodeOrderPayload(store.PersistedEvent{
			StreamID:  "ord-empty",
			EventType: eventPlaced,
			Payload:   []byte(`{"total_cents":100}`),
		}); err == nil {
			t.Fatal("expected error for missing order_id")
		}
	})
}
