package acl_test

import (
	"errors"
	"testing"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/acl"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/upstream/payments"
)

func TestTranslatePaymentFailed(t *testing.T) {
	t.Parallel()

	cmd, err := acl.TranslatePaymentFailed(&payments.PaymentFailed{
		PaymentId: "pay-1",
		OrderId:   "ord-9",
		Reason:    "card declined",
	})
	if err != nil {
		t.Fatalf("TranslatePaymentFailed: %v", err)
	}
	if cmd.GetOrderId() != "ord-9" || cmd.GetReason() != "card declined" {
		t.Fatalf("unexpected CancelOrder: %+v", cmd)
	}

	cmdDefaultReason, err := acl.TranslatePaymentFailed(&payments.PaymentFailed{
		PaymentId: "pay-2",
		OrderId:   "ord-9",
	})
	if err != nil || cmdDefaultReason.GetReason() != "payment failed" {
		t.Fatalf("expected default reason fallback, got (%+v, %v)", cmdDefaultReason, err)
	}

	if _, err := acl.TranslatePaymentFailed(nil); !errors.Is(err, acl.ErrInvalidIntegrationEvent) {
		t.Fatalf("nil event err = %v, want %v", err, acl.ErrInvalidIntegrationEvent)
	}
	if _, err := acl.TranslatePaymentFailed(&payments.PaymentFailed{OrderId: "  "}); !errors.Is(
		err, acl.ErrInvalidIntegrationEvent,
	) {
		t.Fatalf("empty order_id err = %v, want %v", err, acl.ErrInvalidIntegrationEvent)
	}
}
