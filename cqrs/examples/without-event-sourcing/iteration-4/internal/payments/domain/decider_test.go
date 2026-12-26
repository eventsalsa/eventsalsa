package domain_test

import (
	"testing"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
	eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain/events/v1"
	"eventsalsa.dev/spectest"
)

func TestPaymentDeciderAndPolicy(t *testing.T) {
	t.Parallel()

	spec := spectest.For(t, domain.InitialPayment, domain.EvolvePayment)

	spec.When("ord-1", domain.CollectPayment{
		OrderID:     "ord-1",
		CustomerID:  "cust-42",
		AmountCents: 14900,
	}, domain.DecideCollectPayment).
		Then(eventsv1.PaymentCaptured{
			PaymentID:   "pay-ord-1",
			OrderID:     "ord-1",
			AmountCents: 14900,
		}).
		ThenState(func(p domain.Payment) {
			if p.Status != domain.StatusCaptured {
				t.Fatalf("status = %q, want CAPTURED", p.Status)
			}
		})

	spec.When("ord-2", domain.CollectPayment{
		OrderID:     "ord-2",
		CustomerID:  "cust-declined",
		AmountCents: 9900,
	}, domain.DecideCollectPayment).
		Then(eventsv1.PaymentDeclined{
			PaymentID: "pay-ord-2",
			OrderID:   "ord-2",
			Reason:    "card declined",
		}).
		ThenState(func(p domain.Payment) {
			if p.Status != domain.StatusDeclined || p.DeclineReason != "card declined" {
				t.Fatalf("unexpected declined state: %+v", p)
			}
		})

	spec.Given(eventsv1.PaymentCaptured{
		PaymentID:   "pay-ord-1",
		OrderID:     "ord-1",
		AmountCents: 14900,
	}).When("ord-1", domain.CollectPayment{
		OrderID:     "ord-1",
		CustomerID:  "cust-42",
		AmountCents: 14900,
	}, domain.DecideCollectPayment).
		ThenErrorIs(domain.ErrAlreadyCollected)

	policy := domain.CollectionPolicy{}
	cmd, ok := policy.OnOrderPlaced(domain.PlacedOrderNotice{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 14900,
	})
	if !ok || cmd.OrderID != "ord-1" || cmd.AmountCents != 14900 {
		t.Fatalf("OnOrderPlaced = (%+v, %v)", cmd, ok)
	}
}
