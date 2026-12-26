package reactors

import (
	"encoding/json"
	"errors"
	"testing"
	"uuid"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	orderingevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/public/events"
	cqrsmessaging "eventsalsa.dev/cqrs/messaging"
	"eventsalsa.dev/store"
)

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal(%T): %v", v, err)
	}
	return b
}

func TestEncodePersistedEventRoutesLifecycleAndSkipsPrivateFacts(t *testing.T) {
	t.Parallel()

	for _, priv := range []struct {
		eventType string
		payload   any
	}{
		{eventType: "OrderCreated", payload: events.OrderCreated{CustomerID: "cust-42"}},
		{eventType: "OrderItemAdded", payload: events.OrderItemAdded{SKU: "SKU-1", UnitCents: 1000, Quantity: 2}},
	} {
		envs, err := EncodePersistedEvent(store.PersistedEvent{
			StreamType:   persistence.StreamType,
			StreamID:     "ord-42",
			EventID:      uuid.New(),
			EventType:    priv.eventType,
			EventVersion: 1,
			Payload:      mustJSON(t, priv.payload),
		})
		if err != nil {
			t.Fatalf("EncodePersistedEvent(%s): %v", priv.eventType, err)
		}
		if len(envs) != 0 {
			t.Fatalf("EncodePersistedEvent(%s) emitted %d envelopes, want 0", priv.eventType, len(envs))
		}
	}

	placedEnvs, err := EncodePersistedEvent(store.PersistedEvent{
		StreamType:   persistence.StreamType,
		StreamID:     "ord-42",
		EventID:      uuid.New(),
		EventType:    "OrderPlaced",
		EventVersion: 1,
		Payload:      mustJSON(t, events.OrderPlaced{CustomerID: "cust-42", TotalCents: 14900}),
		TraceID:      store.NullString{String: "trace-1", Valid: true},
		CausationID:  store.NullString{String: "cmd-1", Valid: true},
	})
	if err != nil {
		t.Fatalf("EncodePersistedEvent(OrderPlaced): %v", err)
	}
	if len(placedEnvs) != 1 || placedEnvs[0].Topic != orderingevents.OrderPlacedTopic {
		t.Fatalf("unexpected OrderPlaced envelopes: %#v", placedEnvs)
	}
	var placedPB orderingevents.OrderPlaced
	if uErr := proto.Unmarshal(placedEnvs[0].Message.Payload, &placedPB); uErr != nil {
		t.Fatalf("unmarshal OrderPlaced: %v", uErr)
	}
	if placedPB.GetOrderId() != "ord-42" || placedPB.GetTotalCents() != 14900 {
		t.Fatalf("unexpected OrderPlaced proto: %+v", &placedPB)
	}
	env, envErr := cqrsmessaging.ParseFromMap(placedEnvs[0].Message.Metadata)
	if envErr != nil {
		t.Fatalf("ParseFromMap(OrderPlaced): %v", envErr)
	}
	if env.TraceID != "trace-1" || env.CausationID != "cmd-1" || env.Scope != cqrsmessaging.ScopeContract {
		t.Fatalf("unexpected envelope: %+v", env)
	}

	confirmedEnvs, err := EncodePersistedEvent(store.PersistedEvent{
		StreamType:   persistence.StreamType,
		StreamID:     "ord-42",
		EventID:      uuid.New(),
		EventType:    "OrderConfirmed",
		EventVersion: 1,
		Payload:      mustJSON(t, events.OrderConfirmed{PaidAmountCents: 14900}),
	})
	if err != nil {
		t.Fatalf("EncodePersistedEvent(OrderConfirmed): %v", err)
	}
	if len(confirmedEnvs) != 2 ||
		confirmedEnvs[0].Topic != InternalOrderConfirmedTopic ||
		confirmedEnvs[1].Topic != orderingevents.OrderConfirmedTopic {
		t.Fatalf("unexpected OrderConfirmed envelopes: %#v", confirmedEnvs)
	}
	intEnv, intErr := cqrsmessaging.ParseFromMap(confirmedEnvs[0].Message.Metadata)
	if intErr != nil || intEnv.Scope != cqrsmessaging.ScopeInternal || intEnv.ContentType != cqrsmessaging.ContentTypeJSON {
		t.Fatalf("unexpected internal envelope: %+v err=%v", intEnv, intErr)
	}

	if _, badErr := EncodePersistedEvent(store.PersistedEvent{
		EventID:      uuid.New(),
		EventType:    "UnknownEvent",
		EventVersion: 1,
		Payload:      []byte(`{}`),
	}); !errors.Is(badErr, store.ErrUnknownEvent) {
		t.Fatalf("unknown event err = %v, want %v", badErr, store.ErrUnknownEvent)
	}
}
