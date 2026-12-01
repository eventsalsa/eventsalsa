package acl_test

import (
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/messaging"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/acl"
	orderingcommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/ordering/commands"
	paymentsevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/payments/events"
)

func TestTranslatePaymentEvent(t *testing.T) {
	t.Parallel()

	raw, err := proto.Marshal(&paymentsevents.PaymentCaptured{
		PaymentId:   "pay-1",
		OrderId:     "ord-42",
		AmountCents: 16900,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	cmd, err := acl.TranslatePaymentEvent("PaymentCaptured", raw)
	if err != nil {
		t.Fatalf("TranslatePaymentEvent: %v", err)
	}
	confirm, ok := cmd.(*orderingcommands.ConfirmOrder)
	if !ok || confirm.GetOrderId() != "ord-42" {
		t.Fatalf("got %#v, want ConfirmOrder(ord-42)", cmd)
	}

	_, err = acl.TranslatePaymentEvent("PaymentCaptured", []byte{0xff})
	if !errors.Is(err, acl.ErrInvalidPaymentEvent) || !messaging.IsPermanent(err) {
		t.Fatalf("err = %v, want permanent ErrInvalidPaymentEvent", err)
	}
}
