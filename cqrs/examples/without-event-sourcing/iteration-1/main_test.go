package main

import (
	"context"
	"errors"
	"testing"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-1/commands"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-1/internal/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-1/internal/infra"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-1/queries"
	"eventsalsa.dev/cqrs/query"
)

func TestIteration1Example(t *testing.T) {
	t.Parallel()

	ctx := cqrs.WithTraceID(context.Background(), "test-trace")
	db := infra.NewMemoryDB()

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

	// Non-positive total is classified as a domain rejection and returned to the caller.
	if err := cmdBus.Dispatch(ctx, commands.PlaceOrder{
		OrderID:    "ord-invalid",
		CustomerID: "cust-42",
		TotalCents: 0,
	}); !errors.Is(err, domain.ErrInvalidOrderTotal) || !command.IsRejected(err) {
		t.Fatalf("invalid PlaceOrder err = %v, want rejected %v", err, domain.ErrInvalidOrderTotal)
	}

	// Canceling a non-existent order surfaces ErrOrderNotFound directly (unmasked).
	if err := cmdBus.Dispatch(ctx, commands.CancelOrder{
		OrderID: "missing",
		Reason:  "unknown",
	}); !errors.Is(err, domain.ErrOrderNotFound) {
		t.Fatalf("CancelOrder missing err = %v, want %v", err, domain.ErrOrderNotFound)
	}
	if _, err := query.Execute[queries.OrderSummary](ctx, qBus, queries.GetOrderSummary{OrderID: "missing"}); !errors.Is(
		err, domain.ErrOrderNotFound,
	) {
		t.Fatalf("GetOrderSummary missing err = %v, want %v", err, domain.ErrOrderNotFound)
	}

	if err := cmdBus.Dispatch(ctx, commands.PlaceOrder{
		OrderID:    "ord-1",
		CustomerID: "cust-42",
		TotalCents: 2500,
	}); err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}

	view, err := query.Execute[queries.OrderSummary](ctx, qBus, queries.GetOrderSummary{OrderID: "ord-1"})
	if err != nil {
		t.Fatalf("Execute GetOrderSummary: %v", err)
	}
	if view.CustomerName != "Ada Lovelace" || view.DisplayTotal != "$25.00" || view.Status != domain.StatusPending {
		t.Fatalf("unexpected view: %+v", view)
	}

	if err := cmdBus.Dispatch(ctx, commands.CancelOrder{OrderID: "ord-1", Reason: "test"}); err != nil {
		t.Fatalf("first CancelOrder: %v", err)
	}
	if err := cmdBus.Dispatch(ctx, commands.CancelOrder{OrderID: "ord-1", Reason: "duplicate"}); !errors.Is(
		err, domain.ErrAlreadyCanceled,
	) || !command.IsRejected(err) {
		t.Fatalf("duplicate CancelOrder err = %v, want rejected %v", err, domain.ErrAlreadyCanceled)
	}
	if len(rejected) != 2 || !errors.Is(rejected[0], domain.ErrInvalidOrderTotal) || !errors.Is(rejected[1], domain.ErrAlreadyCanceled) {
		t.Fatalf("rejected = %v, want [ErrInvalidOrderTotal, ErrAlreadyCanceled]", rejected)
	}

	canceled, err := query.Execute[queries.OrderSummary](ctx, qBus, queries.GetOrderSummary{OrderID: "ord-1"})
	if err != nil {
		t.Fatalf("Execute after cancel: %v", err)
	}
	if canceled.Status != domain.StatusCanceled {
		t.Fatalf("status = %q, want %q", canceled.Status, domain.StatusCanceled)
	}
}

func TestIteration1StrictOpaqueDispatchAndGuards(t *testing.T) {
	t.Parallel()

	ctx := cqrs.WithTraceID(context.Background(), "test-opaque-trace")
	db := infra.NewMemoryDB()

	var observed []error
	opaqueBus, err := newCommandBus(db, command.WithStrictOpaqueDispatch(func(_ context.Context, _ any, dispErr error) {
		observed = append(observed, dispErr)
	}))
	if err != nil {
		t.Fatalf("newCommandBus(strict opaque): %v", err)
	}

	// Post-lookup rejections return nil to Dispatch callers while flowing to onError.
	if err := opaqueBus.Dispatch(ctx, commands.PlaceOrder{
		OrderID:    "ord-opaque-invalid",
		CustomerID: "cust-42",
		TotalCents: 0,
	}); err != nil {
		t.Fatalf("opaque invalid PlaceOrder = %v, want nil", err)
	}
	if len(observed) != 1 || !errors.Is(observed[0], domain.ErrInvalidOrderTotal) || !command.IsRejected(observed[0]) {
		t.Fatalf("observed = %v, want [rejected ErrInvalidOrderTotal]", observed)
	}

	// Verify nested command dispatch and query execution inside command scope are blocked.
	qBus, err := newQueryBus(db)
	if err != nil {
		t.Fatalf("newQueryBus: %v", err)
	}
	type triggerNestedCmd struct{}
	if regErr := command.Register(opaqueBus, command.Func[triggerNestedCmd](func(cmdCtx context.Context, _ triggerNestedCmd) error {
		if _, qErr := query.Execute[queries.OrderSummary](cmdCtx, qBus, queries.GetOrderSummary{OrderID: "ord-1"}); !errors.Is(qErr, query.ErrQueryInCommand) {
			return qErr
		}
		return opaqueBus.Dispatch(cmdCtx, commands.PlaceOrder{OrderID: "nested", CustomerID: "cust-42", TotalCents: 100})
	})); regErr != nil {
		t.Fatalf("Register(triggerNestedCmd): %v", regErr)
	}
	if err := opaqueBus.Dispatch(ctx, triggerNestedCmd{}); err != nil {
		t.Fatalf("opaque triggerNestedCmd = %v, want nil", err)
	}
	if len(observed) != 2 || !errors.Is(observed[1], command.ErrNestedCommand) {
		t.Fatalf("observed[1] = %v, want ErrNestedCommand", observed)
	}
}
