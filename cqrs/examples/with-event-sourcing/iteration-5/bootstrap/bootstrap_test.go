package bootstrap_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/bootstrap"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/commands"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/config"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/domain"
	domainevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/domain/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/acl"
	infrapersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/persistence"
	infraqueries "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/queries"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/queries"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/query"
)

type stubEventRepository struct {
	mu                sync.RWMutex
	streams           map[string][]any
	appendCalls       int
	failNextConflicts atomic.Int32
}

func newStubEventRepository() *stubEventRepository {
	return &stubEventRepository{streams: make(map[string][]any)}
}

func (r *stubEventRepository) Load(_ context.Context, orderID string) (events []any, version int64, err error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	history := r.streams[orderID]
	return slices.Clone(history), int64(len(history)), nil
}

func (r *stubEventRepository) Append(_ context.Context, orderID string, expectedVersion int64, events []any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.appendCalls++

	if r.failNextConflicts.Load() > 0 {
		r.failNextConflicts.Add(-1)
		return persistence.ErrConcurrencyConflict
	}

	current := r.streams[orderID]
	if int64(len(current)) != expectedVersion {
		return persistence.ErrConcurrencyConflict
	}
	r.streams[orderID] = append(slices.Clone(current), events...)
	return nil
}

func TestCommandBusWiringAndFlow(t *testing.T) {
	t.Parallel()

	ctx := cqrs.WithTraceID(context.Background(), "test-trace")
	repo := newStubEventRepository()
	repo.failNextConflicts.Store(1)

	var rejected []error
	orders := persistence.FromEventRepository(repo, infrapersistence.OrderDecider())
	bus, err := bootstrap.NewCommandBus(
		config.Default().Retry,
		orders,
		command.WithOnRejected(func(_ context.Context, _ any, rejErr error) {
			rejected = append(rejected, rejErr)
		}),
	)
	if err != nil {
		t.Fatalf("NewCommandBus: %v", err)
	}

	// PlaceOrder recovers cleanly from the injected OCC conflict on retry.
	if dispatchErr := bus.Dispatch(ctx, &commands.PlaceOrder{
		OrderId:    "ord-1",
		CustomerId: "cust-42",
		TotalCents: 10000,
	}); dispatchErr != nil {
		t.Fatalf("PlaceOrder: %v", dispatchErr)
	}
	if dispatchErr := bus.Dispatch(ctx, &commands.AddOrderItem{
		OrderId:   "ord-1",
		Sku:       "sku-salsa",
		UnitCents: 2500,
		Quantity:  2,
	}); dispatchErr != nil {
		t.Fatalf("AddOrderItem 1: %v", dispatchErr)
	}
	if dispatchErr := bus.Dispatch(ctx, &commands.AddOrderItem{
		OrderId:   "ord-1",
		Sku:       "sku-chips",
		UnitCents: 1900,
		Quantity:  1,
	}); dispatchErr != nil {
		t.Fatalf("AddOrderItem 2: %v", dispatchErr)
	}
	if dispatchErr := bus.Dispatch(ctx, &commands.ConfirmOrder{OrderId: "ord-1"}); dispatchErr != nil {
		t.Fatalf("ConfirmOrder: %v", dispatchErr)
	}
	if dispatchErr := bus.Dispatch(ctx, &commands.RequestOrderFulfillment{
		OrderId: "ord-1",
		Carrier: "fast-freight",
	}); dispatchErr != nil {
		t.Fatalf("RequestOrderFulfillment: %v", dispatchErr)
	}

	// Idempotent ConfirmOrder leaves stream untouched without Append.
	callsBeforeNoop := repo.appendCalls
	if dispatchErr := bus.Dispatch(ctx, &commands.ConfirmOrder{OrderId: "ord-1"}); dispatchErr != nil {
		t.Fatalf("idempotent ConfirmOrder: %v", dispatchErr)
	}
	if repo.appendCalls != callsBeforeNoop {
		t.Fatalf("idempotent ConfirmOrder called Append: got %d, want %d", repo.appendCalls, callsBeforeNoop)
	}

	// Domain errors are classified as caller rejections and masked cleanly.
	for _, cmd := range []any{
		&commands.PlaceOrder{OrderId: "ord-bad", CustomerId: "cust-42", TotalCents: 0},
		&commands.PlaceOrder{OrderId: "ord-1", CustomerId: "cust-42", TotalCents: 100},
		&commands.AddOrderItem{OrderId: "missing", Sku: "s", UnitCents: 10, Quantity: 1},
		&commands.AddOrderItem{OrderId: "ord-1", Sku: "s", UnitCents: 10, Quantity: 1},
	} {
		if dErr := bus.Dispatch(ctx, cmd); dErr != nil {
			t.Fatalf("expected masked rejection for %T, got %v", cmd, dErr)
		}
	}
	if len(rejected) != 4 ||
		!errors.Is(rejected[0], domain.ErrInvalidAmount) ||
		!errors.Is(rejected[1], domain.ErrAlreadyPlaced) ||
		!errors.Is(rejected[2], domain.ErrNotPlaced) ||
		!errors.Is(rejected[3], domain.ErrAlreadyConfirmed) {
		t.Fatalf("unexpected rejections: %v", rejected)
	}

	// Command bus rejects typed-nil dispatch payloads before reaching handlers; ACL translators guard direct nil calls.
	if err := bus.Dispatch(ctx, (*commands.PlaceOrder)(nil)); !errors.Is(err, command.ErrNilCommand) {
		t.Fatalf("Dispatch(nil *PlaceOrder) err = %v, want %v", err, command.ErrNilCommand)
	}
	placeACL := acl.NewPlaceOrderACL(command.Func[domain.PlaceOrder](func(context.Context, domain.PlaceOrder) error {
		return nil
	}))
	if err := placeACL.Handle(ctx, nil); !errors.Is(err, acl.ErrEmptyCommand) {
		t.Fatalf("placeACL.Handle(nil) err = %v, want %v", err, acl.ErrEmptyCommand)
	}
	addItemACL := acl.NewAddOrderItemACL(command.Func[domain.AddOrderItem](func(context.Context, domain.AddOrderItem) error {
		return nil
	}))
	if err := addItemACL.Handle(ctx, nil); !errors.Is(err, acl.ErrEmptyCommand) {
		t.Fatalf("addItemACL.Handle(nil) err = %v, want %v", err, acl.ErrEmptyCommand)
	}
	confirmACL := acl.NewConfirmOrderACL(command.Func[domain.ConfirmOrder](func(context.Context, domain.ConfirmOrder) error {
		return nil
	}))
	if err := confirmACL.Handle(ctx, nil); !errors.Is(err, acl.ErrEmptyCommand) {
		t.Fatalf("confirmACL.Handle(nil) err = %v, want %v", err, acl.ErrEmptyCommand)
	}
	fulfillACL := acl.NewRequestFulfillmentACL(
		command.Func[domain.RequestOrderFulfillment](func(context.Context, domain.RequestOrderFulfillment) error {
			return nil
		}),
	)
	if err := fulfillACL.Handle(ctx, nil); !errors.Is(err, acl.ErrEmptyCommand) {
		t.Fatalf("fulfillACL.Handle(nil) err = %v, want %v", err, acl.ErrEmptyCommand)
	}

	history, ver, loadErr := repo.Load(ctx, "ord-1")
	if loadErr != nil || ver != 5 || len(history) != 5 {
		t.Fatalf("Load = (%v, %d, %v), want 5 events ver=5", history, ver, loadErr)
	}
	state := domain.InitialOrder("ord-1")
	for _, ev := range history {
		state = domain.EvolveOrder(state, ev)
	}
	if state.TotalCents != 16900 || state.ItemCount != 3 || state.Version != 5 ||
		!state.Confirmed || !state.FulfillmentRequested {
		t.Fatalf("unexpected reconstituted state: %+v", state)
	}
	if _, ok := history[1].(domainevents.OrderItemAdded); !ok {
		t.Fatalf("history[1] = %#v, want OrderItemAdded", history[1])
	}
	if _, ok := history[4].(domainevents.OrderFulfillmentRequested); !ok {
		t.Fatalf("history[4] = %#v, want OrderFulfillmentRequested", history[4])
	}

	// Policy command bus returns wrapped command.Reject errors directly for Watermill retry skipping.
	policyBus, err := bootstrap.NewPolicyCommandBus(config.Default().Retry, orders)
	if err != nil {
		t.Fatalf("NewPolicyCommandBus: %v", err)
	}
	policyErr := policyBus.Dispatch(ctx, &commands.RequestOrderFulfillment{
		OrderId: "ord-missing",
		Carrier: "fast-freight",
	})
	if !command.IsRejected(policyErr) || !errors.Is(policyErr, domain.ErrNotPlaced) {
		t.Fatalf("policyBus rejected err = %v, want wrapped command.Reject(ErrNotPlaced)", policyErr)
	}
}

func TestBootstrapGuardsAndQueryBus(t *testing.T) {
	t.Parallel()

	ctx := cqrs.WithTraceID(context.Background(), "test-nil-trace")

	if _, err := bootstrap.Open(ctx, config.Config{}); !errors.Is(err, config.ErrBlankDatabaseURL) {
		t.Fatalf("Open(zero cfg) err = %v, want %v", err, config.ErrBlankDatabaseURL)
	}
	if _, err := bootstrap.NewCommandBus(config.Default().Retry, persistence.Adapter[domain.Order, any]{}); !errors.Is(
		err, persistence.ErrNilAdapter,
	) {
		t.Fatalf("NewCommandBus(zero adapter) err = %v, want %v", err, persistence.ErrNilAdapter)
	}

	qHandler := &infraqueries.GetOrderOverviewHandler{}
	if _, err := qHandler.Handle(ctx, &queries.GetOrderOverview{OrderId: "ord-1"}); !errors.Is(err, infraqueries.ErrMissingDB) {
		t.Fatalf("qHandler.Handle(nil DB) err = %v, want %v", err, infraqueries.ErrMissingDB)
	}
	var typedNilHandler *infraqueries.GetOrderOverviewHandler
	if _, err := typedNilHandler.Handle(ctx, nil); !errors.Is(err, infraqueries.ErrMissingDB) {
		t.Fatalf("typedNilHandler.Handle err = %v, want %v", err, infraqueries.ErrMissingDB)
	}

	qBus, err := bootstrap.NewQueryBus(nil)
	if err != nil {
		t.Fatalf("NewQueryBus: %v", err)
	}
	if _, err := query.Execute[*queries.OrderOverview](ctx, qBus, (*queries.GetOrderOverview)(nil)); !errors.Is(
		err, query.ErrNilQuery,
	) {
		t.Fatalf("Execute(nil) err = %v, want %v", err, query.ErrNilQuery)
	}
	if _, err := query.Execute[*queries.OrderOverview](ctx, qBus, &queries.GetOrderOverview{OrderId: "ord-1"}); !errors.Is(
		err, infraqueries.ErrMissingDB,
	) {
		t.Fatalf("Execute(nil pool) err = %v, want %v", err, infraqueries.ErrMissingDB)
	}

	var nilApp *bootstrap.App
	if closeErr := nilApp.Close(); closeErr != nil {
		t.Fatalf("nilApp.Close() = %v, want nil", closeErr)
	}
}
