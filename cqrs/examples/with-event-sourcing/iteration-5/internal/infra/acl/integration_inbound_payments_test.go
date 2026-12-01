package acl_test

import (
	"errors"
	"testing"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/acl"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/upstream/payments"
)

func TestTranslatePaymentCaptured(t *testing.T) {
	t.Parallel()

	cmd, err := acl.TranslatePaymentCaptured(&payments.PaymentCaptured{
		PaymentId:   "pay-1",
		OrderId:     "ord-42",
		AmountCents: 16900,
	})
	if err != nil {
		t.Fatalf("TranslatePaymentCaptured: %v", err)
	}
	if cmd.GetOrderId() != "ord-42" {
		t.Fatalf("OrderId = %q, want ord-42", cmd.GetOrderId())
	}

	if _, err := acl.TranslatePaymentCaptured(nil); !errors.Is(err, acl.ErrInvalidIntegrationEvent) {
		t.Fatalf("nil err = %v, want %v", err, acl.ErrInvalidIntegrationEvent)
	}
	if _, err := acl.TranslatePaymentCaptured(&payments.PaymentCaptured{OrderId: "  "}); !errors.Is(
		err, acl.ErrInvalidIntegrationEvent,
	) {
		t.Fatalf("blank order_id err = %v, want %v", err, acl.ErrInvalidIntegrationEvent)
	}
}
