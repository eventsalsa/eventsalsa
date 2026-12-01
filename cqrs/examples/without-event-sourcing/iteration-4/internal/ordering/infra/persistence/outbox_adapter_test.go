package persistence_test

import (
	"context"
	"errors"
	"testing"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/acl"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/persistence"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

func TestOrderAdapterDualAppendsAndRollsBackOnFaults(t *testing.T) {
	store := persistence.NewOrderStore(true)
	adapter, err := persistence.NewOrderAdapter(
		store,
		cqrspersistence.Decider[domain.Order, any]{
			Initial: domain.InitialOrder,
			Evolve:  domain.EvolveOrder,
		},
		acl.MarshalOrderIntegrationEvent,
	)
	if err != nil {
		t.Fatalf("NewOrderAdapter: %v", err)
	}
	handler, err := cqrspersistence.NewCommandHandler(
		adapter,
		func(cmd domain.PlaceOrder) string { return cmd.OrderID },
		domain.DecidePlaceOrder,
	)
	if err != nil {
		t.Fatalf("NewCommandHandler: %v", err)
	}

	ctx := cqrs.WithObservability(context.Background(), cqrs.Observability{
		TraceID:   "tr-outbox-1",
		CommandID: "cmd-outbox-1",
	})

	cmd := domain.PlaceOrder{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 12000,
	}

	// First attempt hits simulated transient write fault -> state and outbox must stay empty.
	err = handler.Handle(ctx, cmd)
	if !errors.Is(err, persistence.ErrTransientWrite) {
		t.Fatalf("first attempt err = %v, want ErrTransientWrite", err)
	}
	if total, _ := store.OutboxStats(); total != 0 {
		t.Fatalf("outbox total = %d, want 0 after failed write", total)
	}

	// Retry succeeds atomically, writing both domain and integration outbox entries.
	if handleErr := handler.Handle(ctx, cmd); handleErr != nil {
		t.Fatalf("retry Handle: %v", handleErr)
	}

	total, pending := store.OutboxStats()
	if total != 2 || pending != 2 {
		t.Fatalf("outbox = (%d total, %d pending), want (2, 2)", total, pending)
	}

	recs := store.PendingOutbox(10)
	if recs[0].Topic != messaging.TopicOrderingDomainEvents || recs[1].Topic != messaging.TopicOrderingEvents {
		t.Fatalf("unexpected topics: %q, %q", recs[0].Topic, recs[1].Topic)
	}
	if recs[0].TraceID != "tr-outbox-1" || recs[1].CausationID != "cmd-outbox-1" {
		t.Fatalf("unexpected observability propagation: %+v / %+v", recs[0], recs[1])
	}
}
