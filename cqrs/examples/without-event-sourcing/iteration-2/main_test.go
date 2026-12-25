package main

import (
	"context"
	"errors"
	"testing"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-2/commands"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-2/internal/application"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-2/internal/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-2/internal/infra/acl"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-2/internal/infra/persistence"
	infraqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-2/internal/infra/queries"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-2/queries"
	"eventsalsa.dev/cqrs/query"
)

func TestIteration2Example(t *testing.T) {
	t.Parallel()

	ctx := cqrs.WithTraceID(context.Background(), "test-trace")
	db := persistence.NewMemoryDB()

	var rejected []error
	cmdBus, err := newCommandBus(db, command.WithOnRejected(func(_ context.Context, _ any, rejErr error) {
		rejected = append(rejected, rejErr)
	}))
	if err != nil {
		t.Fatalf("newCommandBus: %v", err)
	}
	qBus, err := newQueryBus(db)
	if err != nil {
		t.Fatalf("newQueryBus: %v", err)
	}

	// Non-positive order total is classified as a rejection; unknown order misses fail unmasked.
	if err := cmdBus.Dispatch(ctx, &commands.PlaceOrder{
		OrderId:    "ord-invalid",
		CustomerId: "cust-42",
		TotalCents: -10,
	}); !errors.Is(err, domain.ErrInvalidOrderTotal) || !command.IsRejected(err) {
		t.Fatalf("invalid PlaceOrder err = %v, want rejected %v", err, domain.ErrInvalidOrderTotal)
	}
	if err := cmdBus.Dispatch(ctx, &commands.CancelOrder{
		OrderId: "missing",
		Reason:  "unknown",
	}); !errors.Is(err, domain.ErrOrderNotFound) {
		t.Fatalf("missing CancelOrder err = %v, want %v", err, domain.ErrOrderNotFound)
	}
	if _, err := query.Execute[*queries.OrderSummary](ctx, qBus, &queries.GetOrderSummary{OrderId: "missing"}); !errors.Is(
		err, domain.ErrOrderNotFound,
	) {
		t.Fatalf("missing GetOrderSummary err = %v, want %v", err, domain.ErrOrderNotFound)
	}

	if err := cmdBus.Dispatch(ctx, &commands.PlaceOrder{
		OrderId:    "ord-1",
		CustomerId: "cust-42",
		TotalCents: 2500,
	}); err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}

	view, err := query.Execute[*queries.OrderSummary](ctx, qBus, &queries.GetOrderSummary{OrderId: "ord-1"})
	if err != nil {
		t.Fatalf("Execute GetOrderSummary: %v", err)
	}
	if view.GetCustomerName() != "Ada Lovelace" ||
		view.GetDisplayTotal() != "$25.00" ||
		view.GetStatus() != domain.StatusPending {
		t.Fatalf("unexpected view: %+v", view)
	}

	// Blank reason is classified as a rejection, leaving the order pending.
	if err := cmdBus.Dispatch(ctx, &commands.CancelOrder{OrderId: "ord-1", Reason: "   "}); !errors.Is(
		err, domain.ErrCancellationReasonRequired,
	) || !command.IsRejected(err) {
		t.Fatalf("blank-reason CancelOrder err = %v, want rejected %v", err, domain.ErrCancellationReasonRequired)
	}
	stillPending, err := query.Execute[*queries.OrderSummary](ctx, qBus, &queries.GetOrderSummary{OrderId: "ord-1"})
	if err != nil {
		t.Fatalf("Execute after blank-reason cancel: %v", err)
	}
	if stillPending.GetStatus() != domain.StatusPending {
		t.Fatalf("status = %q, want %q", stillPending.GetStatus(), domain.StatusPending)
	}

	if err := cmdBus.Dispatch(ctx, &commands.CancelOrder{OrderId: "ord-1", Reason: "test"}); err != nil {
		t.Fatalf("first CancelOrder: %v", err)
	}
	if err := cmdBus.Dispatch(ctx, &commands.CancelOrder{OrderId: "ord-1", Reason: "duplicate"}); !errors.Is(
		err, domain.ErrAlreadyCanceled,
	) || !command.IsRejected(err) {
		t.Fatalf("duplicate CancelOrder err = %v, want rejected %v", err, domain.ErrAlreadyCanceled)
	}
	if len(rejected) != 3 ||
		!errors.Is(rejected[0], domain.ErrInvalidOrderTotal) ||
		!errors.Is(rejected[1], domain.ErrCancellationReasonRequired) ||
		!errors.Is(rejected[2], domain.ErrAlreadyCanceled) {
		t.Fatalf("rejected = %v, want [ErrInvalidOrderTotal, ErrCancellationReasonRequired, ErrAlreadyCanceled]", rejected)
	}

	canceled, err := query.Execute[*queries.OrderSummary](ctx, qBus, &queries.GetOrderSummary{OrderId: "ord-1"})
	if err != nil {
		t.Fatalf("Execute after cancel: %v", err)
	}
	if canceled.GetStatus() != domain.StatusCanceled {
		t.Fatalf("status = %q, want %q", canceled.GetStatus(), domain.StatusCanceled)
	}
}

func TestIteration2ACLNilSafety(t *testing.T) {
	t.Parallel()

	ctx := cqrs.WithTraceID(context.Background(), "test-nil-trace")
	db := persistence.NewMemoryDB()

	placeACL := acl.NewPlaceOrderACL(&application.PlaceOrderHandler{
		Orders: db,
	})
	if err := placeACL.Handle(ctx, nil); !errors.Is(err, acl.ErrEmptyCommand) {
		t.Fatalf("placeACL(nil) err = %v, want %v", err, acl.ErrEmptyCommand)
	}

	cancelACL := acl.NewCancelOrderACL(&application.CancelOrderHandler{Orders: db})
	if err := cancelACL.Handle(ctx, nil); !errors.Is(err, acl.ErrEmptyCommand) {
		t.Fatalf("cancelACL(nil) err = %v, want %v", err, acl.ErrEmptyCommand)
	}

	qHandler := &infraqueries.GetOrderSummaryHandler{DB: db}
	if _, err := qHandler.Handle(ctx, nil); !errors.Is(err, infraqueries.ErrEmptyQuery) {
		t.Fatalf("qHandler.Handle(nil) err = %v, want %v", err, infraqueries.ErrEmptyQuery)
	}

	qBus, err := newQueryBus(db)
	if err != nil {
		t.Fatalf("newQueryBus: %v", err)
	}
	if _, err := query.Execute[*queries.OrderSummary](ctx, qBus, (*queries.GetOrderSummary)(nil)); !errors.Is(
		err, query.ErrNilQuery,
	) {
		t.Fatalf("Execute(nil) err = %v, want %v", err, query.ErrNilQuery)
	}
}
