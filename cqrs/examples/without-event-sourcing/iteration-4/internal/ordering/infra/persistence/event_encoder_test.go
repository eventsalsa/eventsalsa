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

	envelopes, err := EncodeEvent("ord-42", domain.OrderPlaced{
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
	if len(envelopes) != 2 {
		t.Fatalf("len(envelopes) = %d, want 2", len(envelopes))
	}
	if envelopes[0].Topic != DomainOrderPlacedTopic || envelopes[1].Topic != orderingevents.OrderPlacedTopic {
		t.Fatalf("unexpected topics: %q, %q", envelopes[0].Topic, envelopes[1].Topic)
	}
	if envelopes[1].Message.Metadata.Get("trace_id") != "tr-1" ||
		envelopes[1].Message.Metadata.Get("causation_id") != "cmd-1" ||
		envelopes[1].Message.Metadata.Get("aggregate_id") != "ord-42" {
		t.Fatalf("unexpected integration metadata: %+v", envelopes[1].Message.Metadata)
	}

	var dom domain.OrderPlaced
	if uErr := json.Unmarshal(envelopes[0].Message.Payload, &dom); uErr != nil {
		t.Fatalf("unmarshal domain json: %v", uErr)
	}
	if dom.OrderID != "ord-42" || dom.TotalCents != 14900 {
		t.Fatalf("unexpected domain event: %+v", dom)
	}

	var pb orderingevents.OrderPlaced
	if uErr := proto.Unmarshal(envelopes[1].Message.Payload, &pb); uErr != nil {
		t.Fatalf("unmarshal public proto: %v", uErr)
	}
	if pb.GetOrderId() != "ord-42" || pb.GetTotalCents() != 14900 {
		t.Fatalf("unexpected decoded proto: %+v", &pb)
	}

	confirmedEnvs, err := EncodeEvent("ord-42", domain.OrderConfirmed{
		OrderID:         "ord-42",
		PaidAmountCents: 14900,
	}, cqrs.Observability{})
	if err != nil {
		t.Fatalf("EncodeEvent(OrderConfirmed): %v", err)
	}
	if confirmedEnvs[0].Topic != DomainOrderConfirmedTopic ||
		confirmedEnvs[1].Topic != orderingevents.OrderConfirmedTopic {
		t.Fatalf("unexpected confirmed topics: %q, %q", confirmedEnvs[0].Topic, confirmedEnvs[1].Topic)
	}
	var confirmedPB orderingevents.OrderConfirmed
	if uErr := proto.Unmarshal(confirmedEnvs[1].Message.Payload, &confirmedPB); uErr != nil {
		t.Fatalf("unmarshal confirmed proto: %v", uErr)
	}
	if confirmedPB.GetPaidAmountCents() != 14900 {
		t.Fatalf("PaidAmountCents = %d, want 14900", confirmedPB.GetPaidAmountCents())
	}

	if _, badErr := EncodeEvent("ord-42", struct{}{}, cqrs.Observability{}); !errors.Is(badErr, ErrUnsupportedEvent) {
		t.Fatalf("err = %v, want ErrUnsupportedEvent", badErr)
	}
}
