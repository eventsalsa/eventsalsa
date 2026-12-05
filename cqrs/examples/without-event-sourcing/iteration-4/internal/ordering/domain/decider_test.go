package domain_test

import (
	"testing"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	"eventsalsa.dev/spectest"
)

func TestOrderDeciderAndPolicies(t *testing.T) {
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
		})

	spec.Given(domain.OrderPlaced{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 14900,
	}).When("ord-1", domain.ConfirmOrder{
		OrderID: "ord-1",
	}, domain.DecideConfirmOrder).
		Then(domain.OrderConfirmed{OrderID: "ord-1"})

	spec.Given(
		domain.OrderPlaced{OrderID: "ord-1", CustomerID: "cust-42", TotalCents: 14900},
		domain.OrderConfirmed{OrderID: "ord-1"},
	).When("ord-1", domain.RequestFulfillment{
		OrderID: "ord-1",
		Carrier: "fast-freight",
	}, domain.DecideRequestFulfillment).
		Then(domain.FulfillmentRequested{
			OrderID: "ord-1",
			Carrier: "fast-freight",
		}).
		ThenState(func(o domain.Order) {
			if o.Status != domain.StatusFulfillmentRequested || o.FulfillmentCarrier != "fast-freight" {
				t.Fatalf("unexpected fulfilled state: %+v", o)
			}
		})

	spec.Given(
		domain.OrderPlaced{OrderID: "ord-1", CustomerID: "cust-42", TotalCents: 14900},
		domain.OrderConfirmed{OrderID: "ord-1"},
	).When("ord-1", domain.CancelOrder{
		OrderID: "ord-1",
		Reason:  "too late",
	}, domain.DecideCancelOrder).
		ThenErrorIs(domain.ErrAlreadyConfirmed)

	policy := domain.PaymentPolicy{}
	order := domain.Order{ID: "ord-1", Status: domain.StatusPlaced, TotalCents: 14900}

	if cmd, ok := policy.DecideOnCapture(order, domain.CapturedPayment{
		PaymentID:   "pay-1",
		OrderID:     "ord-1",
		AmountCents: 14900,
	}); !ok || cmd != (domain.ConfirmOrder{OrderID: "ord-1"}) {
		t.Fatalf("DecideOnCapture exact match = (%#v, %v)", cmd, ok)
	}

	if cmd, ok := policy.DecideOnCapture(order, domain.CapturedPayment{
		PaymentID:   "pay-1",
		OrderID:     "ord-1",
		AmountCents: 5000,
	}); !ok || cmd != (domain.CancelOrder{OrderID: "ord-1", Reason: "insufficient payment amount"}) {
		t.Fatalf("DecideOnCapture short pay = (%#v, %v)", cmd, ok)
	}

	if cancelCmd := policy.DecideOnDecline(domain.DeclinedPayment{
		PaymentID: "pay-2",
		OrderID:   "ord-2",
		Reason:    "card declined",
	}); cancelCmd.Reason != "card declined" {
		t.Fatalf("DecideOnDecline = %+v", cancelCmd)
	}

	fPolicy := domain.FulfillmentPolicy{DefaultCarrier: "fast-freight"}
	if fCmd, ok := fPolicy.PlanFulfillment(domain.OrderConfirmed{OrderID: "ord-1"}); !ok || fCmd.Carrier != "fast-freight" {
		t.Fatalf("PlanFulfillment = (%+v, %v)", fCmd, ok)
	}
}
