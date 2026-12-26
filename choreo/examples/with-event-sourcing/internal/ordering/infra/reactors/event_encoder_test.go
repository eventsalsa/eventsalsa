package reactors

import (
	"encoding/json"
	"errors"
	"testing"
	"uuid"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/domain/events"
	orderingevents "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/ordering/public/events"
	"eventsalsa.dev/cqrs/messaging"
	"eventsalsa.dev/store"
)

func mustMarshalJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json marshal %T: %v", v, err)
	}
	return b
}

func TestEncodePersistedEventRoutesLifecycleAndSkipsPrivateFacts(t *testing.T) {
	t.Parallel()

	eventID := uuid.New()

	// Private events (OrderCreated, OrderItemAdded) must produce zero Watermill envelopes.
	for _, priv := range []struct {
		eventType string
		payload   any
	}{
		{"OrderCreated", events.OrderCreated{CustomerID: "cust-42"}},
		{"OrderItemAdded", events.OrderItemAdded{SKU: "SKU-BOOT", UnitCents: 5000, Quantity: 2}},
	} {
		envs, err := EncodePersistedEvent(store.PersistedEvent{
			StreamID:     "ord-42",
			EventID:      eventID,
			EventType:    priv.eventType,
			EventVersion: 1,
			Payload:      mustMarshalJSON(t, priv.payload),
		})
		if err != nil {
			t.Fatalf("EncodePersistedEvent(%s): %v", priv.eventType, err)
		}
		if len(envs) != 0 {
			t.Fatalf("EncodePersistedEvent(%s) emitted %d envelopes, want 0", priv.eventType, len(envs))
		}
	}

	placedEnvs, err := EncodePersistedEvent(store.PersistedEvent{
		StreamID:     "ord-42",
		EventID:      eventID,
		EventType:    "OrderPlaced",
		EventVersion: 1,
		Payload:      mustMarshalJSON(t, events.OrderPlaced{CustomerID: "cust-42", TotalCents: 14900}),
		TraceID:      store.NullString{String: "tr-42", Valid: true},
		CausationID:  store.NullString{String: "cmd-42", Valid: true},
	})
	if err != nil {
		t.Fatalf("EncodePersistedEvent(OrderPlaced): %v", err)
	}
	if len(placedEnvs) != 1 || placedEnvs[0].Topic != orderingevents.OrderPlacedTopic {
		t.Fatalf("unexpected OrderPlaced envelopes: %+v", placedEnvs)
	}
	placedMeta, err := messaging.ParseFromMap(placedEnvs[0].Message.Metadata)
	if err != nil {
		t.Fatalf("ParseFromMap(OrderPlaced): %v", err)
	}
	if placedMeta.Kind != messaging.KindEvent ||
		placedMeta.Scope != messaging.ScopeContract ||
		placedMeta.Type != "OrderPlaced" ||
		placedMeta.BC != "ordering" ||
		placedMeta.ContentType != messaging.ContentTypeProtobuf ||
		placedMeta.TraceID != "tr-42" ||
		placedMeta.CausationID != "cmd-42" ||
		placedMeta.EventID != eventID.String() {
		t.Fatalf("unexpected canonical envelope: %+v", placedMeta)
	}

	var placedPB orderingevents.OrderPlaced
	if uErr := proto.Unmarshal(placedEnvs[0].Message.Payload, &placedPB); uErr != nil {
		t.Fatalf("unmarshal OrderPlaced: %v", uErr)
	}
	if placedPB.GetOrderId() != "ord-42" || placedPB.GetTotalCents() != 14900 {
		t.Fatalf("unexpected proto: %+v", &placedPB)
	}

	confirmedEnvs, err := EncodePersistedEvent(store.PersistedEvent{
		StreamID:     "ord-42",
		EventID:      eventID,
		EventType:    "OrderConfirmed",
		EventVersion: 1,
		Payload:      mustMarshalJSON(t, events.OrderConfirmed{PaidAmountCents: 14900}),
	})
	if err != nil {
		t.Fatalf("EncodePersistedEvent(OrderConfirmed): %v", err)
	}
	if len(confirmedEnvs) != 2 ||
		confirmedEnvs[0].Topic != InternalOrderConfirmedTopic ||
		confirmedEnvs[1].Topic != orderingevents.OrderConfirmedTopic {
		t.Fatalf("unexpected OrderConfirmed envelopes: %+v", confirmedEnvs)
	}
	internalMeta, err := messaging.ParseFromMap(confirmedEnvs[0].Message.Metadata)
	if err != nil {
		t.Fatalf("ParseFromMap(internal OrderConfirmed): %v", err)
	}
	if internalMeta.Scope != messaging.ScopeInternal || internalMeta.ContentType != messaging.ContentTypeJSON {
		t.Fatalf("unexpected internal envelope: %+v", internalMeta)
	}

	var internalConfirmed events.OrderConfirmed
	if uErr := json.Unmarshal(confirmedEnvs[0].Message.Payload, &internalConfirmed); uErr != nil {
		t.Fatalf("unmarshal internal OrderConfirmed: %v", uErr)
	}
	if internalConfirmed.PaidAmountCents != 14900 {
		t.Fatalf("internal PaidAmountCents = %d, want 14900", internalConfirmed.PaidAmountCents)
	}
	if confirmedEnvs[0].Message.Metadata.Get("aggregate_id") != "ord-42" {
		t.Fatalf("aggregate_id = %q, want ord-42", confirmedEnvs[0].Message.Metadata.Get("aggregate_id"))
	}

	if _, badErr := EncodePersistedEvent(store.PersistedEvent{
		StreamID:     "ord-42",
		EventType:    "Unknown",
		EventVersion: 1,
		Payload:      []byte(`{}`),
	}); !errors.Is(badErr, store.ErrUnknownEvent) {
		t.Fatalf("err = %v, want store.ErrUnknownEvent", badErr)
	}
}
