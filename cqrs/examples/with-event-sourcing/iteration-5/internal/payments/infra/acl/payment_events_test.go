package acl_test

import (
	"testing"

	"google.golang.org/protobuf/proto"

	domainevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/acl"
	paymentsevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/payments/events"
)

func TestMarshalPaymentIntegrationEvent(t *testing.T) {
	t.Parallel()

	name, raw, publish, err := acl.MarshalPaymentIntegrationEvent("ord-1", domainevents.PaymentCaptured{
		PaymentID:   "pay-1",
		OrderID:     "ord-1",
		AmountCents: 16900,
	})
	if err != nil || !publish || name != "PaymentCaptured" {
		t.Fatalf("got (%q, %v, %v)", name, publish, err)
	}
	var pb paymentsevents.PaymentCaptured
	if uErr := proto.Unmarshal(raw, &pb); uErr != nil {
		t.Fatalf("unmarshal: %v", uErr)
	}
	if pb.GetPaymentId() != "pay-1" || pb.GetOrderId() != "ord-1" || pb.GetAmountCents() != 16900 {
		t.Fatalf("unexpected proto: %+v", &pb)
	}
}
