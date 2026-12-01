package domain_test

import (
	"testing"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"
	"eventsalsa.dev/spectest"
)

func TestPaymentDeciderSpecs(t *testing.T) {
	t.Parallel()

	spec := spectest.For(t, domain.InitialPayment, domain.EvolvePayment)

	spec.When("ord-1", domain.CapturePayment{
		OrderID:     "ord-1",
		PaymentID:   "pay-1",
		AmountCents: 16900,
	}, domain.DecideCapturePayment).
		Then(events.PaymentCaptured{
			PaymentID:   "pay-1",
			OrderID:     "ord-1",
			AmountCents: 16900,
		}).
		ThenState(func(p domain.Payment) {
			if !p.Captured || p.AmountCents != 16900 {
				t.Fatalf("unexpected state: %+v", p)
			}
		})

	spec.Given(events.PaymentCaptured{
		PaymentID:   "pay-1",
		OrderID:     "ord-1",
		AmountCents: 16900,
	}).When("ord-1", domain.CapturePayment{
		OrderID:     "ord-1",
		PaymentID:   "pay-2",
		AmountCents: 16900,
	}, domain.DecideCapturePayment).
		ThenErrorIs(domain.ErrAlreadyCaptured)
}
