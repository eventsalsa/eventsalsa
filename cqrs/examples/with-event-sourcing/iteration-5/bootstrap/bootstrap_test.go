package bootstrap_test

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/bootstrap"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/config"
	orderingdomain "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain"
	orderingevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
	orderingacl "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/acl"
	orderingpersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	orderingqueries "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/queries"
	paymentsevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"
	paymentspersistence "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/persistence"
	orderingcommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/ordering/commands"
	pbqueries "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/ordering/queries"
	paymentscommands "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/payments/commands"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/query"
)

type stubEventRepository struct {
	streams           map[string][]any
	mu                sync.RWMutex
	appendCalls       int
	failNextConflicts atomic.Int32
}

func newStubEventRepository() *stubEventRepository {
	return &stubEventRepository{streams: make(map[string][]any)}
}

func (r *stubEventRepository) Load(_ context.Context, id string) (events []any, version int64, err error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	history := r.streams[id]
	return slices.Clone(history), int64(len(history)), nil
}

func (r *stubEventRepository) Append(_ context.Context, id string, expectedVersion int64, events []any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.appendCalls++

	if r.failNextConflicts.Load() > 0 {
		r.failNextConflicts.Add(-1)
		return persistence.ErrConcurrencyConflict
	}

	current := r.streams[id]
	if int64(len(current)) != expectedVersion {
		return persistence.ErrConcurrencyConflict
	}
	r.streams[id] = append(slices.Clone(current), events...)
	return nil
}

func TestModuleIsolationBoundaries(t *testing.T) {
	t.Parallel()

	const base = "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/"
	rules := []struct {
		dir       string
		forbidden []string
	}{
		{dir: "../internal/ordering", forbidden: []string{base + "payments"}},
		{dir: "../internal/payments", forbidden: []string{base + "ordering"}},
		{dir: "../internal/messaging", forbidden: []string{base + "ordering", base + "payments"}},
	}

	fset := token.NewFileSet()
	for _, rule := range rules {
		walkErr := filepath.WalkDir(rule.dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			f, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if parseErr != nil {
				return parseErr
			}
			for _, imp := range f.Imports {
				importPath := strings.Trim(imp.Path.Value, `"`)
				for _, banned := range rule.forbidden {
					if strings.HasPrefix(importPath, banned) {
						t.Errorf("%s imports forbidden internal package %s", path, importPath)
					}
				}
			}
			return nil
		})
		if walkErr != nil {
			t.Fatalf("walk %s: %v", rule.dir, walkErr)
		}
	}
}

func TestOrderingAndPaymentsCommandBuses(t *testing.T) {
	t.Parallel()

	ctx := cqrs.WithTraceID(context.Background(), "test-trace")
	orderRepo := newStubEventRepository()
	orderRepo.failNextConflicts.Store(1)

	var rejected []error
	orders := persistence.FromEventRepository(orderRepo, orderingpersistence.OrderDecider())
	orderBus, err := bootstrap.NewOrderingCommandBus(
		config.Default().Retry,
		orders,
		command.WithOnRejected(func(_ context.Context, _ any, rejErr error) {
			rejected = append(rejected, rejErr)
		}),
	)
	if err != nil {
		t.Fatalf("NewOrderingCommandBus: %v", err)
	}

	if dispErr := orderBus.Dispatch(ctx, &orderingcommands.PlaceOrder{
		OrderId:    "ord-1",
		CustomerId: "cust-42",
		TotalCents: 10000,
	}); dispErr != nil {
		t.Fatalf("PlaceOrder: %v", dispErr)
	}
	if dispErr := orderBus.Dispatch(ctx, &orderingcommands.AddOrderItem{
		OrderId:   "ord-1",
		Sku:       "sku-salsa",
		UnitCents: 2500,
		Quantity:  2,
	}); dispErr != nil {
		t.Fatalf("AddOrderItem: %v", dispErr)
	}
	if dispErr := orderBus.Dispatch(ctx, &orderingcommands.ConfirmOrder{OrderId: "ord-1"}); dispErr != nil {
		t.Fatalf("ConfirmOrder: %v", dispErr)
	}
	if dispErr := orderBus.Dispatch(ctx, &orderingcommands.RequestOrderFulfillment{
		OrderId: "ord-1",
		Carrier: "fast-freight",
	}); dispErr != nil {
		t.Fatalf("RequestOrderFulfillment: %v", dispErr)
	}

	if dispErr := orderBus.Dispatch(ctx, (*orderingcommands.PlaceOrder)(nil)); !errors.Is(dispErr, command.ErrNilCommand) {
		t.Fatalf("nil command err = %v, want command.ErrNilCommand", dispErr)
	}
	if aclErr := orderingacl.NewPlaceOrderACL(nil).Handle(ctx, nil); !errors.Is(aclErr, orderingacl.ErrEmptyCommand) {
		t.Fatalf("acl nil command err = %v, want ErrEmptyCommand", aclErr)
	}
	if dispErr := orderBus.Dispatch(ctx, &orderingcommands.PlaceOrder{
		OrderId:    "ord-invalid",
		CustomerId: "cust-42",
		TotalCents: 0,
	}); dispErr != nil {
		t.Fatalf("expected invalid PlaceOrder rejection to be masked, got %v", dispErr)
	}
	if len(rejected) != 1 || !errors.Is(rejected[0], orderingdomain.ErrInvalidAmount) {
		t.Fatalf("rejected = %v, want [ErrInvalidAmount]", rejected)
	}

	history, ver, loadErr := orderRepo.Load(ctx, "ord-1")
	if loadErr != nil {
		t.Fatalf("orderRepo.Load: %v", loadErr)
	}
	if ver != 4 || len(history) != 4 {
		t.Fatalf("order history = (len=%d, ver=%d), want 4", len(history), ver)
	}
	if _, ok := history[3].(orderingevents.OrderFulfillmentRequested); !ok {
		t.Fatalf("history[3] = %T, want OrderFulfillmentRequested", history[3])
	}

	paymentRepo := newStubEventRepository()
	payments := persistence.FromEventRepository(paymentRepo, paymentspersistence.PaymentDecider())
	paymentBus, err := bootstrap.NewPaymentsCommandBus(config.Default().Retry, payments)
	if err != nil {
		t.Fatalf("NewPaymentsCommandBus: %v", err)
	}
	if dispErr := paymentBus.Dispatch(ctx, &paymentscommands.CapturePayment{
		PaymentId:   "pay-1",
		OrderId:     "ord-1",
		AmountCents: 15000,
	}); dispErr != nil {
		t.Fatalf("CapturePayment: %v", dispErr)
	}
	if dispErr := paymentBus.Dispatch(ctx, &paymentscommands.CapturePayment{
		PaymentId:   "pay-bad",
		OrderId:     "ord-missing",
		AmountCents: 0,
	}); dispErr != nil {
		t.Fatalf("expected invalid CapturePayment rejection to be masked to nil, got %v", dispErr)
	}
	pHist, pVer, pLoadErr := paymentRepo.Load(ctx, "ord-1")
	if pLoadErr != nil {
		t.Fatalf("paymentRepo.Load: %v", pLoadErr)
	}
	if pVer != 1 {
		t.Fatalf("payment ver = %d, want 1", pVer)
	}
	if ev, ok := pHist[0].(paymentsevents.PaymentCaptured); !ok || ev.AmountCents != 15000 {
		t.Fatalf("unexpected payment event: %+v", pHist[0])
	}

	if dispErr := orderBus.Dispatch(ctx, &orderingcommands.ConfirmOrder{OrderId: "missing-ord"}); dispErr != nil {
		t.Fatalf("expected ConfirmOrder on missing order rejection to be masked, got %v", dispErr)
	}
	if len(rejected) != 2 || !errors.Is(rejected[1], orderingdomain.ErrNotPlaced) {
		t.Fatalf("rejected = %v, want second rejection ErrNotPlaced", rejected)
	}

	// Ensure NewQueryBus rejects empty DB as expected.
	qBus, err := bootstrap.NewQueryBus(nil)
	if err != nil {
		t.Fatalf("NewQueryBus: %v", err)
	}
	_, qErr := query.Execute[*pbqueries.OrderOverview](ctx, qBus, &pbqueries.GetOrderOverview{OrderId: "ord-1"})
	if !errors.Is(qErr, orderingqueries.ErrMissingDB) {
		t.Fatalf("query err = %v, want ErrMissingDB", qErr)
	}
}
