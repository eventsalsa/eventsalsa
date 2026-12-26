package domain_test

import (
	"testing"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	eventsv1 "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain/events/v1"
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
		Then(eventsv1.OrderPlaced{
			OrderID:    "ord-1",
			CustomerID: "cust-42",
			TotalCents: 14900,
		})

	spec.Given(eventsv1.OrderPlaced{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 14900,
	}).When("ord-1", domain.ConfirmOrder{
		OrderID:         "ord-1",
		PaidAmountCents: 14900,
	}, domain.DecideConfirmOrder).
		Then(eventsv1.OrderConfirmed{
			OrderID:         "ord-1",
			PaidAmountCents: 14900,
		}).
		ThenState(func(o domain.Order) {
			if o.Status != domain.StatusConfirmed || o.PaidAmountCents != 14900 {
				t.Fatalf("unexpected confirmed state: %+v", o)
			}
		})

	spec.Given(eventsv1.OrderPlaced{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 14900,
	}).When("ord-1", domain.ConfirmOrder{
		OrderID:         "ord-1",
		PaidAmountCents: 5000,
	}, domain.DecideConfirmOrder).
		ThenErrorIs(domain.ErrInsufficientPayment)

	spec.Given(
		eventsv1.OrderPlaced{OrderID: "ord-1", CustomerID: "cust-42", TotalCents: 14900},
		eventsv1.OrderConfirmed{OrderID: "ord-1", PaidAmountCents: 14900},
	).When("ord-1", domain.RequestFulfillment{
		OrderID: "ord-1",
		Carrier: domain.DefaultCarrier,
	}, domain.DecideRequestFulfillment).
		Then(eventsv1.FulfillmentRequested{
			OrderID: "ord-1",
			Carrier: domain.DefaultCarrier,
		}).
		ThenState(func(o domain.Order) {
			if o.Status != domain.StatusFulfillmentRequested || o.FulfillmentCarrier != domain.DefaultCarrier {
				t.Fatalf("unexpected fulfilled state: %+v", o)
			}
		})

	spec.Given(
		eventsv1.OrderPlaced{OrderID: "ord-1", CustomerID: "cust-42", TotalCents: 14900},
		eventsv1.OrderConfirmed{OrderID: "ord-1", PaidAmountCents: 14900},
	).When("ord-1", domain.CancelOrder{
		OrderID: "ord-1",
		Reason:  "too late",
	}, domain.DecideCancelOrder).
		ThenErrorIs(domain.ErrAlreadyConfirmed)

	policy := domain.PaymentPolicy{}
	if cmd, ok := policy.DecideOnCapture(domain.CapturedPayment{
		PaymentID:   "pay-1",
		OrderID:     "ord-1",
		AmountCents: 14900,
	}); !ok || cmd != (domain.ConfirmOrder{OrderID: "ord-1", PaidAmountCents: 14900}) {
		t.Fatalf("DecideOnCapture = (%#v, %v)", cmd, ok)
	}

	if cancelCmd := policy.DecideOnDecline(domain.DeclinedPayment{
		PaymentID: "pay-2",
		OrderID:   "ord-2",
		Reason:    "card declined",
	}); cancelCmd.Reason != "card declined" {
		t.Fatalf("DecideOnDecline = %+v", cancelCmd)
	}

	var fPolicy domain.FulfillmentPolicy
	if fCmd, ok := fPolicy.PlanFulfillment(eventsv1.OrderConfirmed{
		OrderID:         "ord-1",
		PaidAmountCents: 14900,
	}); !ok || fCmd.Carrier != domain.DefaultCarrier {
		t.Fatalf("PlanFulfillment = (%+v, %v)", fCmd, ok)
	}
}
