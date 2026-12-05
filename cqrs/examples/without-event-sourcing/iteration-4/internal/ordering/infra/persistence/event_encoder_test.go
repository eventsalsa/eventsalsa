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

func testTopics() Topics {
	return Topics{
		OrderPlacedDomain:          "ordering.domain.order_placed",
		OrderConfirmedDomain:       "ordering.domain.order_confirmed",
		OrderCanceledDomain:        "ordering.domain.order_canceled",
		FulfillmentRequestedDomain: "ordering.domain.fulfillment_requested",
		OrderPlacedPublic:          "ordering.order_placed.v1",
		OrderConfirmedPublic:       "ordering.order_confirmed.v1",
		OrderCanceledPublic:        "ordering.order_canceled.v1",
		FulfillmentRequestedPublic: "ordering.fulfillment_requested.v1",
	}
}

func TestEventEncoderRoutesEachEventToDedicatedTopics(t *testing.T) {
	t.Parallel()

	encoder := EventEncoder{Topics: testTopics()}

	envelopes, err := encoder.Encode("ord-42", domain.OrderPlaced{
		OrderID:    "ord-42",
		CustomerID: "cust-42",
		TotalCents: 14900,
	}, cqrs.Observability{
		TraceID:   "tr-1",
		CommandID: "cmd-1",
	})
	if err != nil {
		t.Fatalf("Encode(OrderPlaced): %v", err)
	}
	if len(envelopes) != 2 {
		t.Fatalf("len(envelopes) = %d, want 2", len(envelopes))
	}
	if envelopes[0].Topic != "ordering.domain.order_placed" || envelopes[1].Topic != "ordering.order_placed.v1" {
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

	confirmedEnvs, err := encoder.Encode("ord-42", domain.OrderConfirmed{
		OrderID:         "ord-42",
		PaidAmountCents: 14900,
	}, cqrs.Observability{})
	if err != nil {
		t.Fatalf("Encode(OrderConfirmed): %v", err)
	}
	if confirmedEnvs[0].Topic != "ordering.domain.order_confirmed" ||
		confirmedEnvs[1].Topic != "ordering.order_confirmed.v1" {
		t.Fatalf("unexpected confirmed topics: %q, %q", confirmedEnvs[0].Topic, confirmedEnvs[1].Topic)
	}
	var confirmedPB orderingevents.OrderConfirmed
	if uErr := proto.Unmarshal(confirmedEnvs[1].Message.Payload, &confirmedPB); uErr != nil {
		t.Fatalf("unmarshal confirmed proto: %v", uErr)
	}
	if confirmedPB.GetPaidAmountCents() != 14900 {
		t.Fatalf("PaidAmountCents = %d, want 14900", confirmedPB.GetPaidAmountCents())
	}

	if _, badErr := encoder.Encode("ord-42", struct{}{}, cqrs.Observability{}); !errors.Is(badErr, ErrUnsupportedEvent) {
		t.Fatalf("err = %v, want ErrUnsupportedEvent", badErr)
	}

	emptyEnc := EventEncoder{}
	if _, missErr := emptyEnc.Encode("ord-42", domain.OrderConfirmed{OrderID: "ord-42"}, cqrs.Observability{}); !errors.Is(missErr, ErrMissingTopic) {
		t.Fatalf("err = %v, want ErrMissingTopic", missErr)
	}
}
