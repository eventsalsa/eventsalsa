package reactors

import (
	"encoding/json"
	"errors"
	"testing"
	"uuid"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/domain/events"
	paymentsevents "eventsalsa.dev/choreo/examples/with-event-sourcing/internal/payments/public/events"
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

func TestEncodePersistedEventRoutesPaymentsToIntegrationTopics(t *testing.T) {
	t.Parallel()

	eventID := uuid.New()
	capEnvs, err := EncodePersistedEvent(store.PersistedEvent{
		StreamID:     "ord-100",
		EventID:      eventID,
		EventType:    "PaymentCaptured",
		EventVersion: 1,
		Payload: mustMarshalJSON(t, events.PaymentCaptured{
			PaymentID:   "pay-ord-100",
			CustomerID:  "cust-42",
			AmountCents: 14900,
		}),
		TraceID:     store.NullString{String: "tr-100", Valid: true},
		CausationID: store.NullString{String: "cmd-pay-100", Valid: true},
	})
	if err != nil {
		t.Fatalf("EncodePersistedEvent(PaymentCaptured): %v", err)
	}
	if len(capEnvs) != 1 || capEnvs[0].Topic != paymentsevents.PaymentCapturedTopic {
		t.Fatalf("unexpected captured envelopes: %+v", capEnvs)
	}
	capMeta, err := messaging.ParseFromMap(capEnvs[0].Message.Metadata)
	if err != nil {
		t.Fatalf("ParseFromMap(PaymentCaptured): %v", err)
	}
	if capMeta.Kind != messaging.KindEvent ||
		capMeta.Scope != messaging.ScopeContract ||
		capMeta.Type != "PaymentCaptured" ||
		capMeta.BC != "payments" ||
		capMeta.ContentType != messaging.ContentTypeProtobuf ||
		capMeta.TraceID != "tr-100" ||
		capMeta.CausationID != "cmd-pay-100" ||
		capMeta.EventID != eventID.String() {
		t.Fatalf("unexpected canonical envelope: %+v", capMeta)
	}

	var capPB paymentsevents.PaymentCaptured
	if uErr := proto.Unmarshal(capEnvs[0].Message.Payload, &capPB); uErr != nil {
		t.Fatalf("unmarshal captured proto: %v", uErr)
	}
	if capPB.GetOrderId() != "ord-100" || capPB.GetAmountCents() != 14900 {
		t.Fatalf("unexpected captured proto: %+v", &capPB)
	}

	decEnvs, err := EncodePersistedEvent(store.PersistedEvent{
		StreamID:     "ord-101",
		EventID:      uuid.New(),
		EventType:    "PaymentDeclined",
		EventVersion: 1,
		Payload: mustMarshalJSON(t, events.PaymentDeclined{
			PaymentID:  "pay-ord-101",
			CustomerID: "cust-declined",
			Reason:     "card declined",
		}),
	})
	if err != nil {
		t.Fatalf("EncodePersistedEvent(PaymentDeclined): %v", err)
	}
	if len(decEnvs) != 1 || decEnvs[0].Topic != paymentsevents.PaymentDeclinedTopic {
		t.Fatalf("unexpected declined envelopes: %+v", decEnvs)
	}

	if _, badErr := EncodePersistedEvent(store.PersistedEvent{
		StreamID:     "ord-101",
		EventType:    "Unknown",
		EventVersion: 1,
		Payload:      []byte(`{}`),
	}); !errors.Is(badErr, store.ErrUnknownEvent) {
		t.Fatalf("err = %v, want store.ErrUnknownEvent", badErr)
	}
}
