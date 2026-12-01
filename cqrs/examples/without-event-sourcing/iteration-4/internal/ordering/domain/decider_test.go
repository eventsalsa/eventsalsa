package domain_test

import (
	"testing"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	"eventsalsa.dev/spectest"
)

func TestOrderDeciderSpecs(t *testing.T) {
	t.Parallel()

	spec := spectest.For(t, domain.InitialOrder, domain.EvolveOrder)

	spec.When("ord-1", domain.PlaceOrder{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 14900,
	}, domain.DecidePlaceOrder).
		Then(domain.OrderPlaced{
			OrderID:    "ord-1",
			CustomerID: "cust-42",
			TotalCents: 14900,
		}).
		ThenState(func(o domain.Order) {
			if o.Status != domain.StatusPlaced || o.TotalCents != 14900 {
				t.Fatalf("unexpected state after PlaceOrder: %+v", o)
			}
		})

	spec.Given(domain.OrderPlaced{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 14900,
	}).When("ord-1", domain.ConfirmOrder{
		OrderID: "ord-1",
	}, domain.DecideConfirmOrder).
		Then(domain.OrderConfirmed{OrderID: "ord-1"}).
		ThenState(func(o domain.Order) {
			if o.Status != domain.StatusConfirmed {
				t.Fatalf("status = %q, want CONFIRMED", o.Status)
			}
		})

	spec.Given(domain.OrderPlaced{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 14900,
	}).When("ord-1", domain.CancelOrder{
		OrderID: "ord-1",
		Reason:  "card declined",
	}, domain.DecideCancelOrder).
		Then(domain.OrderCanceled{
			OrderID: "ord-1",
			Reason:  "card declined",
		})

	spec.Given(
		domain.OrderPlaced{OrderID: "ord-1", CustomerID: "cust-42", TotalCents: 14900},
		domain.OrderConfirmed{OrderID: "ord-1"},
	).When("ord-1", domain.CancelOrder{
		OrderID: "ord-1",
		Reason:  "too late",
	}, domain.DecideCancelOrder).
		ThenErrorIs(domain.ErrAlreadyConfirmed)
}
