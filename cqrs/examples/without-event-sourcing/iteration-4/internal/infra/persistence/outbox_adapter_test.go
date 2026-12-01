package persistence_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/events"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/acl"
	infrapersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/persistence"
	cqrspersistence "eventsalsa.dev/cqrs/persistence"
)

func testOutboxMapper(orderID string, ev any) (eventName string, msg proto.Message, err error) {
	mapped, err := acl.MapDomainEventToIntegration(orderID, ev)
	if err != nil {
		return "", nil, err
	}
	return mapped.EventName, mapped.Message, nil
}

func TestOutboxOrderAdapterCommitsDomainAndIntegrationRecordsAtomically(t *testing.T) {
	t.Parallel()

	db := infrapersistence.NewMemoryDB()
	adapter, err := infrapersistence.NewOutboxOrderAdapter(
		db,
		cqrspersistence.Decider[domain.Order, any]{
			Initial: domain.InitialOrder,
			Evolve:  domain.EvolveOrder,
		},
		infrapersistence.OutboxTopics{
			DomainEvents:      "orders.domain.events",
			IntegrationEvents: "orders.integration.events.v1",
		},
		testOutboxMapper,
	)
	if err != nil {
		t.Fatalf("NewOutboxOrderAdapter: %v", err)
	}

	handler := cqrspersistence.MustNewCommandHandler(
		adapter,
		func(cmd domain.PlaceOrder) string { return cmd.OrderID },
		domain.DecidePlaceOrder,
	)

	// First save hits MemoryDB.failFirstSave: outbox MUST remain empty on rollback/failure.
	ctx := cqrs.WithObservability(context.Background(), cqrs.Observability{
		TraceID:   "trace-outbox-1",
		CommandID: "cmd-place-1",
	})
	if hErr := handler.Handle(ctx, domain.PlaceOrder{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 2500,
	}); !errors.Is(hErr, infrapersistence.ErrTransientWrite) {
		t.Fatalf("first Handle err = %v, want %v", hErr, infrapersistence.ErrTransientWrite)
	}
	if pending := db.PendingOutbox(0); len(pending) != 0 {
		t.Fatalf("expected 0 outbox records after failed SaveWithOutbox, got %d", len(pending))
	}

	// Retry succeeds: state and BOTH outbox rows (domain JSON + integration Proto) commit atomically.
	bus, err := command.NewBus(command.WithPassthroughErrors())
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	command.MustRegister(bus, handler)
	if dErr := bus.Dispatch(ctx, domain.PlaceOrder{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 2500,
	}); dErr != nil {
		t.Fatalf("retry Dispatch: %v", dErr)
	}

	pending := db.PendingOutbox(0)
	if len(pending) != 2 {
		t.Fatalf("pending outbox count = %d, want 2 (1 domain + 1 integration)", len(pending))
	}

	if pending[0].Topic != "orders.domain.events" || pending[0].EventName != "OrderPlaced" {
		t.Fatalf("unexpected domain outbox row: %+v", pending[0])
	}
	var domEv domain.OrderPlaced
	if uErr := json.Unmarshal(pending[0].Payload, &domEv); uErr != nil {
		t.Fatalf("unmarshal domain outbox payload: %v", uErr)
	}
	if domEv.TotalCents != 2500 {
		t.Fatalf("domain outbox TotalCents = %d, want 2500", domEv.TotalCents)
	}

	if pending[1].Topic != "orders.integration.events.v1" || pending[1].EventName != "OrderPlaced" {
		t.Fatalf("unexpected integration outbox row: %+v", pending[1])
	}
	var intEv events.OrderPlaced
	if uErr := proto.Unmarshal(pending[1].Payload, &intEv); uErr != nil {
		t.Fatalf("unmarshal integration proto outbox payload: %v", uErr)
	}
	if intEv.GetOrderId() != "ord-1" || intEv.GetTotalCents() != 2500 {
		t.Fatalf("unexpected integration proto: %+v", &intEv)
	}

	obs := infrapersistence.OutboxObservability(&pending[0])
	if obs.TraceID != "trace-outbox-1" || obs.CausationID != "cmd-place-1" {
		t.Fatalf("unexpected outbox observability: %+v", obs)
	}
}
