package reactors

import (
	"encoding/json"
	"errors"
	"testing"
	"uuid"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/persistence"
	paymentsevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/public/events"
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

func TestEncodePersistedEventRoutesPaymentEvents(t *testing.T) {
	t.Parallel()

	capturedEnvs, err := EncodePersistedEvent(store.PersistedEvent{
		StreamType:   persistence.StreamType,
		StreamID:     "ord-100",
		EventID:      uuid.New(),
		EventType:    "PaymentCaptured",
		EventVersion: 1,
		Payload: mustJSON(t, events.PaymentCaptured{
			PaymentID:   "pay-100",
			CustomerID:  "cust-42",
			AmountCents: 14900,
		}),
		TraceID:     store.NullString{String: "trace-9", Valid: true},
		CausationID: store.NullString{String: "cmd-9", Valid: true},
	})
	if err != nil {
		t.Fatalf("EncodePersistedEvent(PaymentCaptured): %v", err)
	}
	if len(capturedEnvs) != 1 || capturedEnvs[0].Topic != paymentsevents.PaymentCapturedTopic {
		t.Fatalf("unexpected PaymentCaptured envelopes: %#v", capturedEnvs)
	}
	var capPB paymentsevents.PaymentCaptured
	if uErr := proto.Unmarshal(capturedEnvs[0].Message.Payload, &capPB); uErr != nil {
		t.Fatalf("unmarshal PaymentCaptured: %v", uErr)
	}
	if capPB.GetPaymentId() != "pay-100" || capPB.GetAmountCents() != 14900 {
		t.Fatalf("unexpected PaymentCaptured proto: %+v", &capPB)
	}
	env, envErr := cqrsmessaging.ParseFromMap(capturedEnvs[0].Message.Metadata)
	if envErr != nil {
		t.Fatalf("ParseFromMap(PaymentCaptured): %v", envErr)
	}
	if env.TraceID != "trace-9" || env.CausationID != "cmd-9" || env.Scope != cqrsmessaging.ScopeContract {
		t.Fatalf("unexpected envelope: %+v", env)
	}

	declinedEnvs, err := EncodePersistedEvent(store.PersistedEvent{
		StreamType:   persistence.StreamType,
		StreamID:     "ord-101",
		EventID:      uuid.New(),
		EventType:    "PaymentDeclined",
		EventVersion: 1,
		Payload: mustJSON(t, events.PaymentDeclined{
			PaymentID: "pay-101",
			Reason:    "card declined",
		}),
	})
	if err != nil {
		t.Fatalf("EncodePersistedEvent(PaymentDeclined): %v", err)
	}
	if len(declinedEnvs) != 1 || declinedEnvs[0].Topic != paymentsevents.PaymentDeclinedTopic {
		t.Fatalf("unexpected PaymentDeclined envelopes: %#v", declinedEnvs)
	}

	if _, badErr := EncodePersistedEvent(store.PersistedEvent{
		EventID:      uuid.New(),
		EventType:    "Unknown",
		EventVersion: 1,
		Payload:      []byte(`{}`),
	}); !errors.Is(badErr, store.ErrUnknownEvent) {
		t.Fatalf("unknown event err = %v, want %v", badErr, store.ErrUnknownEvent)
	}
}
