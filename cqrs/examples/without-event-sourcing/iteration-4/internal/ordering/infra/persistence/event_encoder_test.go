package persistence

import (
	"encoding/json"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/public/events"
)

func TestEncodeEventRoutesEachEventToDedicatedTopics(t *testing.T) {
	t.Parallel()

	placedEnvs, err := EncodeEvent("ord-42", domain.OrderPlaced{
		OrderID:    "ord-42",
		CustomerID: "cust-42",
		TotalCents: 14900,
	}, cqrs.Observability{
		TraceID:   "tr-1",
		CommandID: "cmd-1",
	})
	if err != nil {
		t.Fatalf("EncodeEvent(OrderPlaced): %v", err)
	}
	if len(placedEnvs) != 1 || placedEnvs[0].Topic != orderingevents.OrderPlacedTopic {
		t.Fatalf("unexpected OrderPlaced envelopes: %+v", placedEnvs)
	}
	if placedEnvs[0].Message.Metadata.Get("trace_id") != "tr-1" ||
		placedEnvs[0].Message.Metadata.Get("causation_id") != "cmd-1" ||
		placedEnvs[0].Message.Metadata.Get("aggregate_id") != "ord-42" {
		t.Fatalf("unexpected integration metadata: %+v", placedEnvs[0].Message.Metadata)
	}

	var placedPB orderingevents.OrderPlaced
	if uErr := proto.Unmarshal(placedEnvs[0].Message.Payload, &placedPB); uErr != nil {
		t.Fatalf("unmarshal public proto: %v", uErr)
	}
	if placedPB.GetOrderId() != "ord-42" || placedPB.GetTotalCents() != 14900 {
		t.Fatalf("unexpected decoded proto: %+v", &placedPB)
	}

	confirmedEnvs, err := EncodeEvent("ord-42", domain.OrderConfirmed{
		OrderID:         "ord-42",
		PaidAmountCents: 14900,
	}, cqrs.Observability{})
	if err != nil {
		t.Fatalf("EncodeEvent(OrderConfirmed): %v", err)
	}
	if len(confirmedEnvs) != 2 ||
		confirmedEnvs[0].Topic != InternalOrderConfirmedTopic ||
		confirmedEnvs[1].Topic != orderingevents.OrderConfirmedTopic {
		t.Fatalf("unexpected confirmed envelopes: %+v", confirmedEnvs)
	}

	var dom domain.OrderConfirmed
	if uErr := json.Unmarshal(confirmedEnvs[0].Message.Payload, &dom); uErr != nil {
		t.Fatalf("unmarshal internal json: %v", uErr)
	}
	if dom.OrderID != "ord-42" || dom.PaidAmountCents != 14900 {
		t.Fatalf("unexpected internal event: %+v", dom)
	}

	var confirmedPB orderingevents.OrderConfirmed
	if uErr := proto.Unmarshal(confirmedEnvs[1].Message.Payload, &confirmedPB); uErr != nil {
		t.Fatalf("unmarshal confirmed proto: %v", uErr)
	}
	if confirmedPB.GetPaidAmountCents() != 14900 {
		t.Fatalf("PaidAmountCents = %d, want 14900", confirmedPB.GetPaidAmountCents())
	}

	canceledEnvs, err := EncodeEvent("ord-42", domain.OrderCanceled{
		OrderID: "ord-42",
		Reason:  "card declined",
	}, cqrs.Observability{})
	if err != nil {
		t.Fatalf("EncodeEvent(OrderCanceled): %v", err)
	}
	if len(canceledEnvs) != 1 || canceledEnvs[0].Topic != orderingevents.OrderCanceledTopic {
		t.Fatalf("unexpected OrderCanceled envelopes: %+v", canceledEnvs)
	}

	fulfilledEnvs, err := EncodeEvent("ord-42", domain.FulfillmentRequested{
		OrderID: "ord-42",
		Carrier: domain.DefaultCarrier,
	}, cqrs.Observability{})
	if err != nil {
		t.Fatalf("EncodeEvent(FulfillmentRequested): %v", err)
	}
	if len(fulfilledEnvs) != 1 || fulfilledEnvs[0].Topic != orderingevents.FulfillmentRequestedTopic {
		t.Fatalf("unexpected FulfillmentRequested envelopes: %+v", fulfilledEnvs)
	}

	if _, badErr := EncodeEvent("ord-42", struct{}{}, cqrs.Observability{}); !errors.Is(badErr, ErrUnsupportedEvent) {
		t.Fatalf("err = %v, want ErrUnsupportedEvent", badErr)
	}
}
