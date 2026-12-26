package main

import (
	"context"
	"errors"
	"sync"
	"testing"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-2/commands"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-2/internal/application"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-2/internal/domain"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-2/internal/infra/acl"
	infraqueries "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-2/internal/infra/queries"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-2/queries"
	"eventsalsa.dev/cqrs/query"
	"eventsalsa.dev/store"
)

type stubOrderRepository struct {
	mu      sync.RWMutex
	streams map[string][]any
}

func newStubOrderRepository() *stubOrderRepository {
	return &stubOrderRepository{streams: make(map[string][]any)}
}

func (r *stubOrderRepository) WithinTx(
	ctx context.Context,
	fn func(ctx context.Context, orders domain.OrderRepository) error,
) error {
	return fn(ctx, r)
}

func (r *stubOrderRepository) Load(_ context.Context, orderID string) (*domain.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	history := r.streams[orderID]
	if len(history) == 0 {
		return nil, domain.ErrOrderNotFound
	}
	order := domain.ReconstituteOrder(orderID, int64(len(history)))
	for i := range history {
		order.Evolve(history[i])
	}
	return order, nil
}

func (r *stubOrderRepository) Save(_ context.Context, order *domain.Order) error {
	if order == nil {
		return nil
	}
	uncommitted := order.UncommittedEvents()
	if len(uncommitted) == 0 {
		return nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	existing := r.streams[order.ID]
	if order.Version() == 0 && len(existing) > 0 {
		return domain.ErrAlreadyPlaced
	}
	if int64(len(existing)) != order.Version() {
		return errors.New("version mismatch")
	}

	updated := append(append([]any(nil), existing...), uncommitted...)
	r.streams[order.ID] = updated
	order.MarkCommitted(int64(len(updated)))
	return nil
}

func TestIteration2ACLAndDomainFlow(t *testing.T) {
	t.Parallel()

	ctx := cqrs.WithTraceID(context.Background(), "test-trace")
	repo := newStubOrderRepository()

	obsMW, err := command.ObservabilityMiddleware()
	if err != nil {
		t.Fatalf("ObservabilityMiddleware: %v", err)
	}
	classifyMW, err := command.ErrorClassifierMiddleware(classifyDomainError)
	if err != nil {
		t.Fatalf("ErrorClassifierMiddleware: %v", err)
	}
	var rejected []error
	bus, err := command.NewBus(
		command.WithMiddleware(
			obsMW,
			command.DisallowNestedCommandMiddleware(),
			classifyMW,
		),
		command.WithOnRejected(func(_ context.Context, _ any, rejErr error) {
			rejected = append(rejected, rejErr)
		}),
	)
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}
	if regErr := registerCommandHandlers(bus, repo); regErr != nil {
		t.Fatalf("registerCommandHandlers: %v", regErr)
	}

	// Non-positive total, duplicate PlaceOrder, and unknown ConfirmOrder are classified as rejections and returned by default.
	if dispatchErr := bus.Dispatch(ctx, &commands.PlaceOrder{
		OrderId:    "ord-invalid",
		CustomerId: "cust-42",
		TotalCents: 0,
	}); !errors.Is(dispatchErr, domain.ErrInvalidAmount) || !command.IsRejected(dispatchErr) {
		t.Fatalf("invalid PlaceOrder = %v, want rejected %v", dispatchErr, domain.ErrInvalidAmount)
	}
	if dispatchErr := bus.Dispatch(ctx, &commands.PlaceOrder{
		OrderId:    "ord-1",
		CustomerId: "cust-42",
		TotalCents: 2500,
	}); dispatchErr != nil {
		t.Fatalf("PlaceOrder: %v", dispatchErr)
	}
	if dispatchErr := bus.Dispatch(ctx, &commands.PlaceOrder{
		OrderId:    "ord-1",
		CustomerId: "cust-42",
		TotalCents: 2500,
	}); !errors.Is(dispatchErr, domain.ErrAlreadyPlaced) || !command.IsRejected(dispatchErr) {
		t.Fatalf("duplicate PlaceOrder = %v, want rejected %v", dispatchErr, domain.ErrAlreadyPlaced)
	}
	if dispatchErr := bus.Dispatch(ctx, &commands.ConfirmOrder{OrderId: "missing"}); !errors.Is(dispatchErr, domain.ErrOrderNotFound) || !command.IsRejected(dispatchErr) {
		t.Fatalf("missing ConfirmOrder = %v, want rejected %v", dispatchErr, domain.ErrOrderNotFound)
	}
	if dispatchErr := bus.Dispatch(ctx, &commands.ConfirmOrder{OrderId: "ord-1"}); dispatchErr != nil {
		t.Fatalf("ConfirmOrder: %v", dispatchErr)
	}
	// Second ConfirmOrder is an idempotent no-op leaving version at 2.
	if dispatchErr := bus.Dispatch(ctx, &commands.ConfirmOrder{OrderId: "ord-1"}); dispatchErr != nil {
		t.Fatalf("idempotent ConfirmOrder: %v", dispatchErr)
	}

	if len(rejected) != 3 ||
		!errors.Is(rejected[0], domain.ErrInvalidAmount) ||
		!errors.Is(rejected[1], domain.ErrAlreadyPlaced) ||
		!errors.Is(rejected[2], domain.ErrOrderNotFound) {
		t.Fatalf("rejected = %v, want [ErrInvalidAmount, ErrAlreadyPlaced, ErrOrderNotFound]", rejected)
	}
	if !command.IsRejected(classifyDomainError(acl.ErrEmptyCommand)) {
		t.Fatal("ErrEmptyCommand must be classified as rejection")
	}
	if command.IsRejected(classifyDomainError(store.ErrOptimisticConcurrency)) {
		t.Fatal("store optimistic concurrency fault must not be classified as rejection")
	}

	reloaded, loadErr := repo.Load(ctx, "ord-1")
	if loadErr != nil {
		t.Fatalf("repo.Load: %v", loadErr)
	}
	if !reloaded.Placed ||
		!reloaded.Confirmed ||
		reloaded.CustomerID != "cust-42" ||
		reloaded.TotalCents != 2500 ||
		reloaded.Version() != 2 {
		t.Fatalf("unexpected reloaded order: %+v version=%d", reloaded, reloaded.Version())
	}
}

func TestIteration2ACLNilSafety(t *testing.T) {
	t.Parallel()

	ctx := cqrs.WithTraceID(context.Background(), "test-nil-trace")
	repo := newStubOrderRepository()

	placeACL := acl.NewPlaceOrderACL(&application.PlaceOrderHandler{Orders: repo})
	if err := placeACL.Handle(ctx, nil); !errors.Is(err, acl.ErrEmptyCommand) {
		t.Fatalf("placeACL(nil) err = %v, want %v", err, acl.ErrEmptyCommand)
	}

	confirmACL := acl.NewConfirmOrderACL(&application.ConfirmOrderHandler{Orders: repo})
	if err := confirmACL.Handle(ctx, nil); !errors.Is(err, acl.ErrEmptyCommand) {
		t.Fatalf("confirmACL(nil) err = %v, want %v", err, acl.ErrEmptyCommand)
	}

	qHandler := &infraqueries.GetOrderOverviewHandler{}
	if _, err := qHandler.Handle(ctx, nil); !errors.Is(err, infraqueries.ErrEmptyQuery) {
		t.Fatalf("qHandler.Handle(nil) err = %v, want %v", err, infraqueries.ErrEmptyQuery)
	}

	qBus, err := newQueryBus(nil)
	if err != nil {
		t.Fatalf("newQueryBus: %v", err)
	}
	if _, err := query.Execute[*queries.OrderOverview](ctx, qBus, (*queries.GetOrderOverview)(nil)); !errors.Is(
		err, query.ErrNilQuery,
	) {
		t.Fatalf("Execute(nil) err = %v, want %v", err, query.ErrNilQuery)
	}
}
