package domain_test

import (
	"testing"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	"eventsalsa.dev/spectest"
)

func TestPaymentDeciderSpecs(t *testing.T) {
	t.Parallel()

	spec := spectest.For(t, domain.InitialPayment, domain.EvolvePayment)

	spec.When("ord-1", domain.ProcessPayment{
		OrderID:     "ord-1",
		CustomerID:  "cust-42",
		AmountCents: 14900,
	}, domain.DecideProcessPayment).
		Then(domain.PaymentCaptured{
			PaymentID:   "pay-ord-1",
			OrderID:     "ord-1",
			AmountCents: 14900,
		}).
		ThenState(func(p domain.Payment) {
			if p.Status != domain.StatusCaptured {
				t.Fatalf("status = %q, want CAPTURED", p.Status)
			}
		})

	spec.When("ord-1", domain.ProcessPayment{
		OrderID:     "ord-1",
		CustomerID:  "cust-declined",
		AmountCents: 9900,
	}, domain.DecideProcessPayment).
		Then(domain.PaymentFailed{
			PaymentID: "pay-ord-1",
			OrderID:   "ord-1",
			Reason:    "card declined",
		}).
		ThenState(func(p domain.Payment) {
			if p.Status != domain.StatusFailed {
				t.Fatalf("status = %q, want FAILED", p.Status)
			}
		})

	spec.Given(domain.PaymentCaptured{
		PaymentID:   "pay-ord-1",
		OrderID:     "ord-1",
		AmountCents: 14900,
	}).When("ord-1", domain.ProcessPayment{
		OrderID:     "ord-1",
		CustomerID:  "cust-42",
		AmountCents: 14900,
	}, domain.DecideProcessPayment).
		ThenErrorIs(domain.ErrAlreadyProcessed)
}
