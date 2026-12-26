package messaging

import (
	"encoding/json"
	"errors"
	"testing"

	watermillsql "github.com/ThreeDotsLabs/watermill-sql/v4/pkg/sql"
	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain/events/v1"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/persistence"
	orderingevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/public/events"
	cqrsmessaging "eventsalsa.dev/cqrs/messaging"
)

func TestEncodeEventRoutesEachEventToDedicatedTopics(t *testing.T) {
	t.Parallel()

	obs := cqrs.Observability{CommandID: "cmd-1", TraceID: "trace-1"}
	placedEnvs, err := EncodeEvent("ord-42", eventsv1.OrderPlaced{
		OrderID:    "ord-42",
		CustomerID: "cust-42",
		TotalCents: 14900,
	}, obs)
	if err != nil {
		t.Fatalf("EncodeEvent(OrderPlaced): %v", err)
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
	if env.TraceID != "trace-1" || env.CausationID != "cmd-1" || env.EventID == "" || env.Scope != cqrsmessaging.ScopeContract {
		t.Fatalf("unexpected envelope: %+v", env)
	}

	confirmedEnvs, err := EncodeEvent("ord-42", eventsv1.OrderConfirmed{
		OrderID:         "ord-42",
		PaidAmountCents: 14900,
	}, obs)
	if err != nil {
		t.Fatalf("EncodeEvent(OrderConfirmed): %v", err)
	}
	if len(confirmedEnvs) != 2 ||
		confirmedEnvs[0].Topic != InternalOrderConfirmedTopic ||
		confirmedEnvs[1].Topic != orderingevents.OrderConfirmedTopic {
		t.Fatalf("unexpected OrderConfirmed envelopes: %#v", confirmedEnvs)
	}

	var confirmedJSON eventsv1.OrderConfirmed
	if uErr := json.Unmarshal(confirmedEnvs[0].Message.Payload, &confirmedJSON); uErr != nil {
		t.Fatalf("unmarshal internal OrderConfirmed: %v", uErr)
	}
	if confirmedJSON.PaidAmountCents != 14900 {
		t.Fatalf("unexpected internal OrderConfirmed: %+v", confirmedJSON)
	}
	intEnv, intErr := cqrsmessaging.ParseFromMap(confirmedEnvs[0].Message.Metadata)
	if intErr != nil || intEnv.Scope != cqrsmessaging.ScopeInternal || intEnv.ContentType != cqrsmessaging.ContentTypeJSON {
		t.Fatalf("unexpected internal envelope: %+v err=%v", intEnv, intErr)
	}

	canceledEnvs, err := EncodeEvent("ord-42", eventsv1.OrderCanceled{
		OrderID: "ord-42",
		Reason:  "card declined",
	}, obs)
	if err != nil {
		t.Fatalf("EncodeEvent(OrderCanceled): %v", err)
	}
	if len(canceledEnvs) != 1 || canceledEnvs[0].Topic != orderingevents.OrderCanceledTopic {
		t.Fatalf("unexpected OrderCanceled envelopes: %#v", canceledEnvs)
	}

	fulfilledEnvs, err := EncodeEvent("ord-42", eventsv1.FulfillmentRequested{
		OrderID: "ord-42",
		Carrier: "express-courier",
	}, obs)
	if err != nil {
		t.Fatalf("EncodeEvent(FulfillmentRequested): %v", err)
	}
	if len(fulfilledEnvs) != 1 || fulfilledEnvs[0].Topic != orderingevents.FulfillmentRequestedTopic {
		t.Fatalf("unexpected FulfillmentRequested envelopes: %#v", fulfilledEnvs)
	}

	if _, badErr := EncodeEvent("ord-42", struct{}{}, cqrs.Observability{}); !errors.Is(badErr, ErrUnsupportedEvent) {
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
