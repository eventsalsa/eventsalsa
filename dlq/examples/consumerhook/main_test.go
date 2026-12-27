package main

import (
	"encoding/json"
	"errors"
	"testing"
	"uuid"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/dlq"
	"eventsalsa.dev/store"
)

func TestBuildConsumerDLQEntries_ClassificationAndEnvelope(t *testing.T) {
	t.Parallel()

	evID := uuid.New()
	events := []store.PersistedEvent{
		{
			EventID:        evID,
			StreamType:     orderStreamType,
			StreamID:       "order-99",
			StreamVersion:  3,
			EventType:      eventPlaced,
			EventVersion:   1,
			GlobalPosition: 42,
			Payload:        []byte(`{bad`),
		},
	}

	perm, err := buildConsumerDLQEntries(reactorName, events, failure.Permanent(errors.New("bad json")), maxRetries)
	if err != nil {
		t.Fatalf("buildConsumerDLQEntries permanent: %v", err)
	}
	if len(perm) != 1 {
		t.Fatalf("len(perm) = %d, want 1", len(perm))
	}
	if perm[0].ErrorClass != dlq.ErrorClassPermanent || perm[0].Attempts != 1 {
		t.Errorf("permanent entry = (%q, %d), want (%q, 1)", perm[0].ErrorClass, perm[0].Attempts, dlq.ErrorClassPermanent)
	}
	if perm[0].IdempotencyKey != "order_webhook_reactor:42" {
		t.Errorf("IdempotencyKey = %q, want order_webhook_reactor:42", perm[0].IdempotencyKey)
	}
	if perm[0].Queue != reactorName || perm[0].Source != "Order/OrderPlaced" || perm[0].OriginalID != evID.String() || perm[0].SubjectID != "order-99" {
		t.Errorf("unexpected permanent entry fields: %+v", perm[0])
	}

	var meta eventEnvelopeMeta
	if err := json.Unmarshal(perm[0].Metadata, &meta); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	if meta.StreamType != orderStreamType || meta.StreamID != "order-99" || meta.StreamVersion != 3 || meta.EventType != eventPlaced || meta.EventVersion != 1 || meta.GlobalPosition != 42 {
		t.Errorf("unexpected envelope metadata: %+v", meta)
	}

	exhausted, err := buildConsumerDLQEntries(reactorName, events, failure.Retryable(errors.New("503")), 2)
	if err != nil {
		t.Fatalf("buildConsumerDLQEntries exhausted: %v", err)
	}
	if exhausted[0].ErrorClass != dlq.ErrorClassRetriesExhausted || exhausted[0].Attempts != 3 {
		t.Errorf("exhausted entry = (%q, %d), want (%q, 3)", exhausted[0].ErrorClass, exhausted[0].Attempts, dlq.ErrorClassRetriesExhausted)
	}
}

func TestOrderWebhookReactor_ErrorClassification(t *testing.T) {
	t.Parallel()

	r := newOrderWebhookReactor(true)
	if err := r.React(t.Context(), store.PersistedEvent{Payload: []byte(`{not-json`)}); !failure.IsPermanent(err) {
		t.Errorf("malformed JSON error = %v, want Permanent", err)
	}
	if err := r.React(t.Context(), store.PersistedEvent{Payload: []byte(`{"total_cents":100}`)}); !failure.IsPermanent(err) {
		t.Errorf("missing order_id error = %v, want Permanent", err)
	}
	if err := r.React(t.Context(), store.PersistedEvent{Payload: []byte(`{"order_id":"order-flaky","total_cents":100}`)}); !failure.IsRetryable(err) {
		t.Errorf("flaky order while down error = %v, want Retryable", err)
	}

	r.downstreamDown.Store(false)
	if err := r.React(t.Context(), store.PersistedEvent{Payload: []byte(`{"order_id":"order-flaky","total_cents":100}`)}); err != nil {
		t.Errorf("flaky order after recovery error = %v, want nil", err)
	}
	if _, ok := r.snapshot()["order-flaky"]; !ok {
		t.Error("expected order-flaky recorded in delivered map")
	}
}
