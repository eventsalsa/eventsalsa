package domain_test

import (
	"testing"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
	"eventsalsa.dev/spectest"
)

func TestOrderDeciderAndPolicies(t *testing.T) {
	t.Parallel()

	spec := spectest.For(t, domain.InitialOrder, domain.EvolveOrder)

	spec.When("ord-1", domain.CreateOrder{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
	}, domain.DecideCreateOrder).
		Then(events.OrderCreated{CustomerID: "cust-42"})

	spec.Given(
		events.OrderCreated{CustomerID: "cust-42"},
		events.OrderItemAdded{SKU: "SKU-BOOT", UnitCents: 5000, Quantity: 2},
	).When("ord-1", domain.AddOrderItem{
		OrderID:   "ord-1",
		SKU:       "SKU-SOCK",
		UnitCents: 2450,
		Quantity:  2,
	}, domain.DecideAddOrderItem).
		Then(events.OrderItemAdded{SKU: "SKU-SOCK", UnitCents: 2450, Quantity: 2}).
		ThenState(func(o domain.Order) {
			if o.TotalCents != 14900 || o.ItemCount != 4 || o.Version != 3 {
				t.Fatalf("unexpected draft state: %+v", o)
			}
		})

	spec.Given(
		events.OrderCreated{CustomerID: "cust-42"},
	).When("ord-1", domain.PlaceOrder{OrderID: "ord-1"}, domain.DecidePlaceOrder).
		ThenErrorIs(domain.ErrEmptyOrder)

	spec.Given(
		events.OrderCreated{CustomerID: "cust-42"},
		events.OrderItemAdded{SKU: "SKU-BOOT", UnitCents: 5000, Quantity: 2},
		events.OrderItemAdded{SKU: "SKU-SOCK", UnitCents: 2450, Quantity: 2},
	).When("ord-1", domain.PlaceOrder{OrderID: "ord-1"}, domain.DecidePlaceOrder).
		Then(events.OrderPlaced{CustomerID: "cust-42", TotalCents: 14900})

	spec.Given(
		events.OrderCreated{CustomerID: "cust-42"},
		events.OrderItemAdded{SKU: "SKU-BOOT", UnitCents: 5000, Quantity: 2},
		events.OrderItemAdded{SKU: "SKU-SOCK", UnitCents: 2450, Quantity: 2},
		events.OrderPlaced{CustomerID: "cust-42", TotalCents: 14900},
	).When("ord-1", domain.AddOrderItem{
		OrderID:   "ord-1",
		SKU:       "SKU-HAT",
		UnitCents: 1000,
		Quantity:  1,
	}, domain.DecideAddOrderItem).
		ThenErrorIs(domain.ErrAlreadyPlaced)

	spec.Given(
		events.OrderCreated{CustomerID: "cust-42"},
		events.OrderItemAdded{SKU: "SKU-BOOT", UnitCents: 5000, Quantity: 2},
		events.OrderItemAdded{SKU: "SKU-SOCK", UnitCents: 2450, Quantity: 2},
		events.OrderPlaced{CustomerID: "cust-42", TotalCents: 14900},
	).When("ord-1", domain.ConfirmOrder{
		OrderID:         "ord-1",
		PaidAmountCents: 5000,
	}, domain.DecideConfirmOrder).
		ThenErrorIs(domain.ErrInsufficientPayment)

	spec.Given(
		events.OrderCreated{CustomerID: "cust-42"},
		events.OrderItemAdded{SKU: "SKU-BOOT", UnitCents: 5000, Quantity: 2},
		events.OrderItemAdded{SKU: "SKU-SOCK", UnitCents: 2450, Quantity: 2},
		events.OrderPlaced{CustomerID: "cust-42", TotalCents: 14900},
		events.OrderConfirmed{PaidAmountCents: 14900},
	).When("ord-1", domain.RequestFulfillment{
		OrderID: "ord-1",
		Carrier: "fast-freight",
	}, domain.DecideRequestFulfillment).
		Then(events.FulfillmentRequested{Carrier: "fast-freight"}).
		ThenState(func(o domain.Order) {
			if o.Status != domain.StatusFulfillmentRequested || o.PaidAmountCents != 14900 || o.Version != 6 {
				t.Fatalf("unexpected fulfilled state: %+v", o)
			}
		})

	pPolicy := domain.PaymentPolicy{}
	if cmd, ok := pPolicy.DecideOnCapture(domain.CapturedPayment{
		PaymentID:   "pay-1",
		OrderID:     "ord-1",
		AmountCents: 14900,
	}); !ok || cmd != (domain.ConfirmOrder{OrderID: "ord-1", PaidAmountCents: 14900}) {
		t.Fatalf("DecideOnCapture = (%#v, %v)", cmd, ok)
	}
	if cancelCmd := pPolicy.DecideOnDecline(domain.DeclinedPayment{
		PaymentID: "pay-2",
		OrderID:   "ord-2",
		Reason:    "card declined",
	}); cancelCmd.Reason != "card declined" {
		t.Fatalf("DecideOnDecline = %+v", cancelCmd)
	}

	fPolicy := domain.FulfillmentPolicy{DefaultCarrier: "fast-freight"}
	if fCmd, ok := fPolicy.PlanFulfillment(domain.OrderConfirmedNotice{
		OrderID:         "ord-1",
		PaidAmountCents: 14900,
	}); !ok || fCmd.Carrier != "fast-freight" {
		t.Fatalf("PlanFulfillment = (%+v, %v)", fCmd, ok)
	}
}
