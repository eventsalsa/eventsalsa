package acl_test

import (
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/acl"
	orderingcommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/commands"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/payments/events"
)

func TestTranslatePaymentEvent(t *testing.T) {
	capturedRaw, err := proto.Marshal(&paymentsevents.PaymentCaptured{
		PaymentId:   "pay-1",
		OrderId:     "ord-100",
		AmountCents: 14900,
	})
	if err != nil {
		t.Fatalf("marshal PaymentCaptured: %v", err)
	}

	cmd, err := acl.TranslatePaymentEvent("PaymentCaptured", capturedRaw)
	if err != nil {
		t.Fatalf("TranslatePaymentEvent(PaymentCaptured): %v", err)
	}
	confirm, ok := cmd.(*orderingcommands.ConfirmOrder)
	if !ok || confirm.GetOrderId() != "ord-100" {
		t.Fatalf("got %#v, want ConfirmOrder(ord-100)", cmd)
	}

	failedRaw, err := proto.Marshal(&paymentsevents.PaymentFailed{
		PaymentId: "pay-2",
		OrderId:   "ord-101",
		Reason:    "card declined",
	})
	if err != nil {
		t.Fatalf("marshal PaymentFailed: %v", err)
	}
	cmd, err = acl.TranslatePaymentEvent("PaymentFailed", failedRaw)
	if err != nil {
		t.Fatalf("TranslatePaymentEvent(PaymentFailed): %v", err)
	}
	cancel, ok := cmd.(*orderingcommands.CancelOrder)
	if !ok || cancel.GetOrderId() != "ord-101" || cancel.GetReason() != "card declined" {
		t.Fatalf("got %#v, want CancelOrder(ord-101, card declined)", cmd)
	}

	invalidRaw, err := proto.Marshal(&paymentsevents.PaymentFailed{OrderId: ""})
	if err != nil {
		t.Fatalf("marshal invalid: %v", err)
	}
	_, err = acl.TranslatePaymentEvent("PaymentFailed", invalidRaw)
	if !errors.Is(err, acl.ErrInvalidPaymentEvent) || !messaging.IsPermanent(err) {
		t.Fatalf("err = %v, want permanent ErrInvalidPaymentEvent", err)
	}
}
