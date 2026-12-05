package policies_test

import (
	"context"
	"testing"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/application/policies"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/payments/domain"
)

type spyDispatcher struct {
	dispatched []any
}

func (d *spyDispatcher) Dispatch(_ context.Context, cmd any) error {
	d.dispatched = append(d.dispatched, cmd)
	return nil
}

func TestCollectOnOrderPlacedDelegatesToCollectionPolicy(t *testing.T) {
	t.Parallel()

	spy := &spyDispatcher{}
	policy, err := policies.NewCollectOnOrderPlaced(spy)
	if err != nil {
		t.Fatalf("NewCollectOnOrderPlaced: %v", err)
	}

	if hErr := policy.Handle(context.Background(), domain.PlacedOrderNotice{
		OrderID:    "ord-100",
		CustomerID: "cust-42",
		TotalCents: 14900,
	}); hErr != nil {
		t.Fatalf("Handle(positive): %v", hErr)
	}
	if hErr := policy.Handle(context.Background(), domain.PlacedOrderNotice{
		OrderID:    "ord-zero",
		CustomerID: "cust-42",
		TotalCents: 0,
	}); hErr != nil {
		t.Fatalf("Handle(zero): %v", hErr)
	}

	if len(spy.dispatched) != 1 {
		t.Fatalf("dispatched %d commands, want 1", len(spy.dispatched))
	}
	want := domain.CollectPayment{
		OrderID:     "ord-100",
		CustomerID:  "cust-42",
		AmountCents: 14900,
	}
	if spy.dispatched[0] != want {
		t.Fatalf("got %#v, want %#v", spy.dispatched[0], want)
	}
}
