package main

import (
	"context"
	"testing"
	"uuid"

	"eventsalsa.dev/store"

	"eventsalsa.dev/consumer/failure"
)

func TestDecodeOrder_ClassifiesMalformedPayloadPermanent(t *testing.T) {
	_, err := decodeOrder(store.PersistedEvent{EventType: eventPlaced, Payload: []byte(`{bad`)})
	if !failure.IsPermanent(err) {
		t.Fatalf("expected permanent error for invalid JSON, got %v", err)
	}

	_, err = decodeOrder(store.PersistedEvent{EventType: eventPlaced, Payload: []byte(`{"total_cents":50}`)})
	if !failure.IsPermanent(err) {
		t.Fatalf("expected permanent error for missing order_id, got %v", err)
	}
}

func TestInMemorySearchSink_VersionGuard(t *testing.T) {
	sink := NewInMemorySearchSink()
	ctx := context.Background()

	if err := sink.Upsert(ctx, SearchDocument{OrderID: "ord-1", StreamVersion: 2, TotalCents: 200}); err != nil {
		t.Fatalf("upsert v2: %v", err)
	}
	if err := sink.Upsert(ctx, SearchDocument{OrderID: "ord-1", StreamVersion: 1, TotalCents: 100}); err != nil {
		t.Fatalf("upsert stale v1: %v", err)
	}

	doc := sink.Docs()["ord-1"]
	if doc.StreamVersion != 2 || doc.TotalCents != 200 {
		t.Fatalf("stale version overwrote newer document: %+v", doc)
	}
}

func TestInMemoryBulkSink_IdempotentByEventID(t *testing.T) {
	sink := NewInMemoryBulkSink()
	id := uuid.New()
	ev := store.PersistedEvent{EventID: id, StreamID: "ord-1", EventType: eventPlaced}

	if err := sink.IndexBatch(context.Background(), []store.PersistedEvent{ev, ev}); err != nil {
		t.Fatalf("IndexBatch: %v", err)
	}

	got, sizes := sink.Snapshot()
	if len(got) != 1 || len(sizes) != 1 || sizes[0] != 2 {
		t.Fatalf("unexpected bulk snapshot: events=%d sizes=%v", len(got), sizes)
	}
}
