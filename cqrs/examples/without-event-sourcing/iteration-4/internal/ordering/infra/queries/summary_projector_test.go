package queries_test

import (
	"context"
	"encoding/json"
	"testing"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/queries"
	orderingqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/queries"
)

func TestSummaryProjectorUpdatesReadModel(t *testing.T) {
	store := queries.NewSummaryStore()
	projector, err := queries.NewSummaryProjector(store)
	if err != nil {
		t.Fatalf("NewSummaryProjector: %v", err)
	}
	handler := &queries.GetOrderSummaryHandler{Store: store}

	placedRaw, err := json.Marshal(domain.OrderPlaced{
		OrderID:    "ord-10",
		CustomerID: "cust-42",
		TotalCents: 14900,
	})
	if err != nil {
		t.Fatalf("marshal OrderPlaced: %v", err)
	}
	if applyErr := projector.Apply("OrderPlaced", placedRaw); applyErr != nil {
		t.Fatalf("Apply(OrderPlaced): %v", applyErr)
	}

	confirmedRaw, err := json.Marshal(domain.OrderConfirmed{OrderID: "ord-10"})
	if err != nil {
		t.Fatalf("marshal OrderConfirmed: %v", err)
	}
	if applyErr := projector.Apply("OrderConfirmed", confirmedRaw); applyErr != nil {
		t.Fatalf("Apply(OrderConfirmed): %v", applyErr)
	}

	view, err := handler.Handle(context.Background(), &orderingqueries.GetOrderSummary{OrderId: "ord-10"})
	if err != nil {
		t.Fatalf("GetOrderSummary: %v", err)
	}
	if view.GetCustomerName() != "Ada Lovelace" || view.GetStatus() != "CONFIRMED" || view.GetDisplayTotal() != "$149.00" {
		t.Fatalf("unexpected projected view: %+v", view)
	}

	if err := projector.Apply("OrderPlaced", []byte("{bad")); !messaging.IsPermanent(err) {
		t.Fatalf("err = %v, want permanent decode error", err)
	}
}
