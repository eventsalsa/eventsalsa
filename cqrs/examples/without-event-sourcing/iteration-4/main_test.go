package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/commands"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/events"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/acl"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/messaging"
	infrapersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/persistence"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/upstream/payments"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/queries"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/query"
)

func TestIteration4EndToEndOutboxAndIntegrationFlow(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var rejected []error
	app, err := newApp(watermill.NopLogger{}, command.WithOnRejected(
		func(_ context.Context, _ any, rejErr error) {
			rejected = append(rejected, rejErr)
		},
	))
	if err != nil {
		t.Fatalf("newApp: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := app.Close(); closeErr != nil {
			t.Errorf("Close: %v", closeErr)
		}
	})

	integrationCh, err := app.pubsub.Subscribe(ctx, messaging.TopicIntegrationEvents)
	if err != nil {
		t.Fatalf("Subscribe integration: %v", err)
	}

	routerErrCh, fwdErrCh, err := startBackgroundWorkers(ctx, app)
	if err != nil {
		t.Fatalf("startBackgroundWorkers: %v", err)
	}

	reqCtx := cqrs.WithTraceID(ctx, "test-trace")

	// Missing view returns persistence.ErrNotFound.
	if _, qErr := query.Execute[*queries.OrderSummary](
		ctx, app.queries, &queries.GetOrderSummary{OrderId: "missing"},
	); !errors.Is(qErr, persistence.ErrNotFound) {
		t.Fatalf("missing query err = %v, want %v", qErr, persistence.ErrNotFound)
	}

	// PlaceOrder executes synchronously via command.Bus, recovers transient save fault, and emits both outbox rows.
	if dErr := app.commands.Dispatch(reqCtx, &commands.PlaceOrder{
		OrderId:    "ord-1",
		CustomerId: "cust-42",
		TotalCents: 2500,
	}); dErr != nil {
		t.Fatalf("PlaceOrder: %v", dErr)
	}

	placedMsg, err := readIntegrationMessage(ctx, integrationCh)
	if err != nil {
		t.Fatalf("read OrderPlaced integration msg: %v", err)
	}
	var placedProto events.OrderPlaced
	if uErr := proto.Unmarshal(placedMsg.Payload, &placedProto); uErr != nil {
		t.Fatalf("unmarshal OrderPlaced: %v", uErr)
	}
	if placedProto.GetOrderId() != "ord-1" || placedProto.GetTotalCents() != 2500 {
		t.Fatalf("unexpected OrderPlaced integration proto: %+v", &placedProto)
	}

	// Inbound foreign PaymentFailed triggers Inbound ACL -> synchronous CancelOrder -> OrderCanceled.
	failBytes, err := proto.Marshal(&payments.PaymentFailed{
		PaymentId: "pay-42",
		OrderId:   "ord-1",
		Reason:    "fraud suspected",
	})
	if err != nil {
		t.Fatalf("Marshal PaymentFailed: %v", err)
	}
	inMsg := message.NewMessage("pay-evt-42", failBytes)
	inMsg.Metadata.Set(messaging.HeaderEventID, "pay-evt-42")
	messaging.InjectObservability(inMsg, "test-trace", "")
	if pErr := app.pubsub.Publish(messaging.TopicPaymentsInbound, inMsg); pErr != nil {
		t.Fatalf("Publish PaymentFailed: %v", pErr)
	}

	canceled, err := waitUntilCanceled(ctx, app.queries, "ord-1")
	if err != nil {
		t.Fatalf("waitUntilCanceled: %v", err)
	}
	if canceled.GetDisplayTotal() != "$25.00" || canceled.GetCustomerName() != "Ada Lovelace" {
		t.Fatalf("unexpected view after cancel: %+v", canceled)
	}
	if aErr := waitAuditCount(ctx, app.auditStore, 2); aErr != nil {
		t.Fatalf("waitAuditCount: %v", aErr)
	}

	canceledMsg, err := readIntegrationMessage(ctx, integrationCh)
	if err != nil {
		t.Fatalf("read OrderCanceled integration msg: %v", err)
	}
	var canceledProto events.OrderCanceled
	if uErr := proto.Unmarshal(canceledMsg.Payload, &canceledProto); uErr != nil {
		t.Fatalf("unmarshal OrderCanceled: %v", uErr)
	}
	if canceledProto.GetReason() != "fraud suspected" {
		t.Fatalf("canceled reason = %q, want %q", canceledProto.GetReason(), "fraud suspected")
	}
	if canceledMsg.Metadata.Get(messaging.HeaderTraceID) != "test-trace" {
		t.Fatalf("canceled trace = %q, want test-trace", canceledMsg.Metadata.Get(messaging.HeaderTraceID))
	}

	// Verify in-BC async domain audit received both OrderPlaced and OrderCanceled with trace intact.
	auditEntries := app.auditStore.Entries()
	if len(auditEntries) != 2 ||
		auditEntries[0].EventName != "OrderPlaced" ||
		auditEntries[1].EventName != "OrderCanceled" ||
		auditEntries[1].TraceID != "test-trace" {
		t.Fatalf("unexpected audit entries: %+v", auditEntries)
	}

	// Duplicate cancel via synchronous command.Bus is masked cleanly without writing extra outbox rows.
	if dErr := app.commands.Dispatch(reqCtx, &commands.CancelOrder{
		OrderId: "ord-1",
		Reason:  "duplicate",
	}); dErr != nil {
		t.Fatalf("duplicate CancelOrder should be masked: %v", dErr)
	}
	if len(rejected) != 1 || !errors.Is(rejected[0], domain.ErrAlreadyCanceled) {
		t.Fatalf("rejected = %v, want [ErrAlreadyCanceled]", rejected)
	}

	cancel()
	if rErr := <-routerErrCh; rErr != nil && !errors.Is(rErr, context.Canceled) {
		t.Fatalf("routerErrCh: %v", rErr)
	}
	if fErr := <-fwdErrCh; fErr != nil && !errors.Is(fErr, context.Canceled) {
		t.Fatalf("fwdErrCh: %v", fErr)
	}
}

func TestIteration4RunAndBoundaryGuards(t *testing.T) {
	t.Parallel()

	if err := run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}

	if _, err := infrapersistence.NewOutboxOrderAdapter(
		nil,
		persistence.Decider[domain.Order, any]{Initial: domain.InitialOrder, Evolve: domain.EvolveOrder},
		infrapersistence.OutboxTopics{DomainEvents: "a", IntegrationEvents: "b"},
		mapOutboundIntegration,
	); !errors.Is(err, persistence.ErrNilRepository) {
		t.Fatalf("NewOutboxOrderAdapter(nil db) err = %v, want %v", err, persistence.ErrNilRepository)
	}
	if err := acl.NewPlaceOrderACL(nil).Handle(t.Context(), nil); !errors.Is(err, acl.ErrEmptyCommand) {
		t.Fatalf("PlaceOrderACL(nil) err = %v, want %v", err, acl.ErrEmptyCommand)
	}
}
