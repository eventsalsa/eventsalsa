package domain_test

import (
	"testing"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"
	"eventsalsa.dev/spectest"
)

func TestPaymentDeciderAndPolicy(t *testing.T) {
	t.Parallel()

	spec := spectest.For(t, domain.InitialPayment, domain.EvolvePayment)

	spec.When("ord-100", domain.CollectPayment{
		OrderID:     "ord-100",
		CustomerID:  "cust-42",
		AmountCents: 14900,
	}, domain.DecideCollectPayment).
		Then(events.PaymentCaptured{
			PaymentID:   "pay-ord-100",
			CustomerID:  "cust-42",
			AmountCents: 14900,
		}).
		ThenState(func(p domain.Payment) {
			if p.Status != domain.StatusCaptured || p.Version != 1 {
				t.Fatalf("unexpected captured state: %+v", p)
			}
		})

	spec.When("ord-101", domain.CollectPayment{
		OrderID:     "ord-101",
		CustomerID:  "cust-declined",
		AmountCents: 9900,
	}, domain.DecideCollectPayment).
		Then(events.PaymentDeclined{
			PaymentID:  "pay-ord-101",
			CustomerID: "cust-declined",
			Reason:     "card declined",
		})

	spec.Given(events.PaymentCaptured{
		PaymentID:   "pay-ord-100",
		CustomerID:  "cust-42",
		AmountCents: 14900,
	}).When("ord-100", domain.CollectPayment{
		OrderID:     "ord-100",
		CustomerID:  "cust-42",
		AmountCents: 14900,
	}, domain.DecideCollectPayment).
		ThenErrorIs(domain.ErrAlreadyProcessed)

	policy := domain.CollectionPolicy{}
	if cmd, ok := policy.OnOrderPlaced(domain.PlacedOrderNotice{
		OrderID:    "ord-100",
		CustomerID: "cust-42",
		TotalCents: 14900,
	}); !ok || cmd.AmountCents != 14900 {
		t.Fatalf("OnOrderPlaced = (%+v, %v)", cmd, ok)
	}
	if _, ok := policy.OnOrderPlaced(domain.PlacedOrderNotice{OrderID: "ord-zero", TotalCents: 0}); ok {
		t.Fatal("expected zero amount order not to emit CollectPayment")
	}
}
