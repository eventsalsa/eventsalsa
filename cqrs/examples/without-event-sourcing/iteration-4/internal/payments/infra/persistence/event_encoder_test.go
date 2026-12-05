package persistence

import (
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/public/events"
)

func TestEncodeEventRoutesPaymentEventsToDedicatedTopics(t *testing.T) {
	t.Parallel()

	capturedEnvs, err := EncodeEvent("ord-100", domain.PaymentCaptured{
		PaymentID:   "pay-ord-100",
		OrderID:     "ord-100",
		AmountCents: 14900,
	}, cqrs.Observability{
		TraceID:   "tr-100",
		CommandID: "cmd-pay-100",
	})
	if err != nil {
		t.Fatalf("EncodeEvent(PaymentCaptured): %v", err)
	}
	if len(capturedEnvs) != 1 || capturedEnvs[0].Topic != paymentsevents.PaymentCapturedTopic {
		t.Fatalf("unexpected captured envelopes: %+v", capturedEnvs)
	}

	var capPB paymentsevents.PaymentCaptured
	if uErr := proto.Unmarshal(capturedEnvs[0].Message.Payload, &capPB); uErr != nil {
		t.Fatalf("unmarshal captured: %v", uErr)
	}
	if capPB.GetOrderId() != "ord-100" || capPB.GetAmountCents() != 14900 {
		t.Fatalf("unexpected decoded captured proto: %+v", &capPB)
	}

	declinedEnvs, err := EncodeEvent("ord-101", domain.PaymentDeclined{
		PaymentID: "pay-ord-101",
		OrderID:   "ord-101",
		Reason:    "card declined",
	}, cqrs.Observability{
		TraceID:   "tr-101",
		CommandID: "cmd-pay-101",
	})
	if err != nil {
		t.Fatalf("EncodeEvent(PaymentDeclined): %v", err)
	}
	if len(declinedEnvs) != 1 || declinedEnvs[0].Topic != paymentsevents.PaymentDeclinedTopic {
		t.Fatalf("unexpected declined envelopes: %+v", declinedEnvs)
	}

	var decPB paymentsevents.PaymentDeclined
	if uErr := proto.Unmarshal(declinedEnvs[0].Message.Payload, &decPB); uErr != nil {
		t.Fatalf("unmarshal declined: %v", uErr)
	}
	if decPB.GetOrderId() != "ord-101" || decPB.GetReason() != "card declined" {
		t.Fatalf("unexpected decoded declined proto: %+v", &decPB)
	}

	if _, badErr := EncodeEvent("ord-101", struct{}{}, cqrs.Observability{}); !errors.Is(badErr, ErrUnsupportedEvent) {
		t.Fatalf("err = %v, want ErrUnsupportedEvent", badErr)
	}
}
