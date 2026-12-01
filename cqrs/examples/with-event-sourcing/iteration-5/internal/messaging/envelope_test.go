package messaging_test

import (
	"context"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/messaging"
	"eventsalsa.dev/store"
)

func TestEnvelopeRoundTripAndCausationRestoration(t *testing.T) {
	t.Parallel()

	eventID := uuid.New()
	now := time.Now().UTC().Truncate(time.Microsecond)
	in := store.PersistedEvent{
		EventID:        eventID,
		StreamType:     "Order",
		StreamID:       "ord-42",
		StreamVersion:  3,
		GlobalPosition: 10,
		TransactionID:  77,
		EventType:      "OrderConfirmed",
		EventVersion:   1,
		Payload:        []byte(`{"order_id":"ord-42"}`),
		CreatedAt:      now,
		TraceID:        store.NullString{String: "tr-1", Valid: true},
		CausationID:    store.NullString{String: "cmd-pay-1", Valid: true},
	}

	msg, err := messaging.MessageFromPersistedEvent(in)
	if err != nil {
		t.Fatalf("MessageFromPersistedEvent: %v", err)
	}
	out, err := messaging.PersistedEventFromMessage(msg)
	if err != nil {
		t.Fatalf("PersistedEventFromMessage: %v", err)
	}
	if out.EventID != eventID || out.StreamID != "ord-42" || out.EventType != "OrderConfirmed" {
		t.Fatalf("roundtrip mismatch: %+v", out)
	}

	ctx := messaging.ContextWithMessageEventCausation(context.Background(), msg)
	obs, ok := cqrs.ObservabilityFromContext(ctx)
	if !ok || obs.TraceID != "tr-1" || obs.CausationID != eventID.String() || obs.CommandID != "" {
		t.Fatalf("unexpected restored observability: %+v (ok=%v)", obs, ok)
	}
}
