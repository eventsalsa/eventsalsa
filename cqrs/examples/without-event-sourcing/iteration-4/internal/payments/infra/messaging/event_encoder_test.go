package messaging

import (
	"errors"
	"testing"

	watermillsql "github.com/ThreeDotsLabs/watermill-sql/v4/pkg/sql"
	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain/events/v1"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/persistence"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/public/events"
	cqrsmessaging "eventsalsa.dev/cqrs/messaging"
)

func TestEncodeEventRoutesPaymentEventsToDedicatedTopics(t *testing.T) {
	t.Parallel()

	obs := cqrs.Observability{CommandID: "cmd-9", TraceID: "trace-9"}
	capturedEnvs, err := EncodeEvent("ord-100", eventsv1.PaymentCaptured{
		PaymentID:   "pay-100",
		OrderID:     "ord-100",
		AmountCents: 14900,
	}, obs)
	if err != nil {
		t.Fatalf("EncodeEvent(PaymentCaptured): %v", err)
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
	if env.TraceID != "trace-9" || env.CausationID != "cmd-9" || env.EventID == "" || env.Scope != cqrsmessaging.ScopeContract {
		t.Fatalf("unexpected envelope: %+v", env)
	}

	declinedEnvs, err := EncodeEvent("ord-101", eventsv1.PaymentDeclined{
		PaymentID: "pay-101",
		OrderID:   "ord-101",
		Reason:    "card declined",
	}, obs)
	if err != nil {
		t.Fatalf("EncodeEvent(PaymentDeclined): %v", err)
	}
	if len(declinedEnvs) != 1 || declinedEnvs[0].Topic != paymentsevents.PaymentDeclinedTopic {
		t.Fatalf("unexpected PaymentDeclined envelopes: %#v", declinedEnvs)
	}
	var decPB paymentsevents.PaymentDeclined
	if uErr := proto.Unmarshal(declinedEnvs[0].Message.Payload, &decPB); uErr != nil {
		t.Fatalf("unmarshal PaymentDeclined: %v", uErr)
	}
	if decPB.GetReason() != "card declined" {
		t.Fatalf("unexpected PaymentDeclined proto: %+v", &decPB)
	}

	if _, badErr := EncodeEvent("ord-101", struct{}{}, cqrs.Observability{}); !errors.Is(badErr, ErrUnsupportedEvent) {
		t.Fatalf("unsupported event err = %v, want %v", badErr, ErrUnsupportedEvent)
	}
}

func TestOutboxSchemaAdapter_ByteaAndTextMetadata(t *testing.T) {
	t.Parallel()

	schema := persistence.OutboxSchemaAdapter()
	if got := schema.PayloadColumnType("ignored"); got != "BYTEA" {
		t.Fatalf("PayloadColumnType = %q, want BYTEA", got)
	}
	msg := message.NewMessage("u1", []byte{0x01, 0x02})
	msg.Metadata.Set(cqrsmessaging.MetaKind, string(cqrsmessaging.KindEvent))
	q, err := schema.InsertQuery(watermillsql.InsertQueryParams{
		Topic: persistence.OutboxTopic,
		Msgs:  message.Messages{msg},
	})
	if err != nil {
		t.Fatalf("InsertQuery: %v", err)
	}
	if _, ok := q.Args[1].([]byte); !ok {
		t.Fatalf("payload arg should remain []byte, got %T", q.Args[1])
	}
	if _, ok := q.Args[2].(string); !ok {
		t.Fatalf("metadata arg should be string for QueryExecModeExec, got %T", q.Args[2])
	}
}
