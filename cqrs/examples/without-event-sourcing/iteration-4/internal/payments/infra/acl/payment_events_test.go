package acl_test

import (
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/infra/acl"
	orderingevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/events"
	paymentscommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/payments/commands"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/payments/events"
)

func TestTranslateOrderEvent(t *testing.T) {
	placedRaw, err := proto.Marshal(&orderingevents.OrderPlaced{
		OrderId:    "ord-100",
		CustomerId: "cust-42",
		TotalCents: 14900,
	})
	if err != nil {
		t.Fatalf("marshal OrderPlaced: %v", err)
	}

	cmd, err := acl.TranslateOrderEvent("OrderPlaced", placedRaw)
	if err != nil {
		t.Fatalf("TranslateOrderEvent(OrderPlaced): %v", err)
	}
	pp, ok := cmd.(*paymentscommands.ProcessPayment)
	if !ok || pp.GetOrderId() != "ord-100" || pp.GetAmountCents() != 14900 {
		t.Fatalf("got %#v, want ProcessPayment(ord-100, 14900)", cmd)
	}

	ignored, err := acl.TranslateOrderEvent("OrderConfirmed", nil)
	if err != nil || ignored != nil {
		t.Fatalf("got (%v, %v), want (nil, nil) for OrderConfirmed", ignored, err)
	}

	_, err = acl.TranslateOrderEvent("OrderPlaced", []byte{0xff, 0x01})
	if !errors.Is(err, acl.ErrInvalidOrderEvent) || !messaging.IsPermanent(err) {
		t.Fatalf("err = %v, want permanent ErrInvalidOrderEvent", err)
	}
}

func TestMarshalPaymentIntegrationEvent(t *testing.T) {
	name, raw, publish, err := acl.MarshalPaymentIntegrationEvent("ord-101", domain.PaymentFailed{
		PaymentID: "pay-ord-101",
		OrderID:   "ord-101",
		Reason:    "card declined",
	})
	if err != nil {
		t.Fatalf("MarshalPaymentIntegrationEvent: %v", err)
	}
	if !publish || name != "PaymentFailed" {
		t.Fatalf("got (%q, %v), want (PaymentFailed, true)", name, publish)
	}

	var failed paymentsevents.PaymentFailed
	if err := proto.Unmarshal(raw, &failed); err != nil {
		t.Fatalf("unmarshal PaymentFailed: %v", err)
	}
	if failed.GetOrderId() != "ord-101" || failed.GetReason() != "card declined" {
		t.Fatalf("unexpected decoded proto: %+v", &failed)
	}
}
