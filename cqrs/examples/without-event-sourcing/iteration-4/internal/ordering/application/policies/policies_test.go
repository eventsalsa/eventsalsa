package policies_test

import (
	"context"
	"testing"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/application/policies"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
)

type stubOrderReader struct {
	orders map[string]domain.Order
}

func (s stubOrderReader) Load(_ context.Context, orderID string) (domain.Order, error) {
	return s.orders[orderID], nil
}

type spyDispatcher struct {
	dispatched []any
}

func (d *spyDispatcher) Dispatch(_ context.Context, cmd any) error {
	d.dispatched = append(d.dispatched, cmd)
	return nil
}

func TestOrderingApplicationPolicies(t *testing.T) {
	t.Parallel()

	reader := stubOrderReader{
		orders: map[string]domain.Order{
			"ord-1": {ID: "ord-1", Status: domain.StatusPlaced, TotalCents: 14900},
			"ord-2": {ID: "ord-2", Status: domain.StatusPlaced, TotalCents: 14900},
		},
	}
	dispatcher := &spyDispatcher{}

	confirmPolicy, err := policies.NewConfirmOnPaymentCaptured(reader, dispatcher)
	if err != nil {
		t.Fatalf("NewConfirmOnPaymentCaptured: %v", err)
	}
	declinePolicy, err := policies.NewCancelOnPaymentDeclined(dispatcher)
	if err != nil {
		t.Fatalf("NewCancelOnPaymentDeclined: %v", err)
	}
	fulfillPolicy, err := policies.NewRequestFulfillmentOnConfirmation(dispatcher, "fast-freight")
	if err != nil {
		t.Fatalf("NewRequestFulfillmentOnConfirmation: %v", err)
	}

	if hErr := confirmPolicy.Handle(context.Background(), domain.CapturedPayment{
		PaymentID:   "pay-1",
		OrderID:     "ord-1",
		AmountCents: 14900,
	}); hErr != nil {
		t.Fatalf("ConfirmOnPaymentCaptured exact: %v", hErr)
	}
	if hErr := confirmPolicy.Handle(context.Background(), domain.CapturedPayment{
		PaymentID:   "pay-2",
		OrderID:     "ord-2",
		AmountCents: 5000,
	}); hErr != nil {
		t.Fatalf("ConfirmOnPaymentCaptured short pay: %v", hErr)
	}
	if hErr := declinePolicy.Handle(context.Background(), domain.DeclinedPayment{
		PaymentID: "pay-3",
		OrderID:   "ord-3",
		Reason:    "card declined",
	}); hErr != nil {
		t.Fatalf("CancelOnPaymentDeclined: %v", hErr)
	}
	if hErr := fulfillPolicy.Handle(context.Background(), domain.OrderConfirmed{OrderID: "ord-1"}); hErr != nil {
		t.Fatalf("RequestFulfillmentOnConfirmation: %v", hErr)
	}

	want := []any{
		domain.ConfirmOrder{OrderID: "ord-1"},
		domain.CancelOrder{OrderID: "ord-2", Reason: "insufficient payment amount"},
		domain.CancelOrder{OrderID: "ord-3", Reason: "card declined"},
		domain.RequestFulfillment{OrderID: "ord-1", Carrier: "fast-freight"},
	}
	if len(dispatcher.dispatched) != len(want) {
		t.Fatalf("dispatched %d commands, want %d: %#v", len(dispatcher.dispatched), len(want), dispatcher.dispatched)
	}
	for i := range want {
		if dispatcher.dispatched[i] != want[i] {
			t.Fatalf("dispatched[%d] = %#v, want %#v", i, dispatcher.dispatched[i], want[i])
		}
	}
}
