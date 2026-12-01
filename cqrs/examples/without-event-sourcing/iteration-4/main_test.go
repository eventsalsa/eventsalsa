package main

import (
	"context"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
	orderingdomain "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/domain"
	orderingpersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/ordering/infra/persistence"
	orderingcommands "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/commands"
	orderingqueries "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/ordering/queries"
	paymentsevents "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/payments/events"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/query"
)

func TestModuleIsolationBoundaries(t *testing.T) {
	const base = "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/"
	rules := []struct {
		dir       string
		forbidden []string
	}{
		{dir: "internal/ordering", forbidden: []string{base + "payments"}},
		{dir: "internal/payments", forbidden: []string{base + "ordering"}},
		{dir: "internal/messaging", forbidden: []string{base + "ordering", base + "payments"}},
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

func TestModularChoreographyWithDualAppendOutboxAndReadModel(t *testing.T) {
	app, err := newApp(watermill.NopLogger{}, true)
	if err != nil {
		t.Fatalf("newApp: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := app.Close(); closeErr != nil {
			t.Errorf("close app: %v", closeErr)
		}
	})

	runCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	paymentIntSub, err := app.pubsub.Subscribe(runCtx, messaging.TopicPaymentsEvents)
	if err != nil {
		t.Fatalf("subscribe payments events: %v", err)
	}
	startTestApp(runCtx, t, app)

	// 1. Place order for normal customer -> confirmed flow.
	if dispErr := app.orderingCommands.Dispatch(
		cqrs.WithTraceID(runCtx, "trace-e2e-ok"),
		&orderingcommands.PlaceOrder{
			OrderId:    "ord-100",
			CustomerId: "cust-42",
			TotalCents: 14900,
		},
	); dispErr != nil {
		t.Fatalf("PlaceOrder ord-100: %v", dispErr)
	}

	// Verify Payments emitted PaymentCaptured carrying trace-e2e-ok across modules.
	select {
	case pm := <-paymentIntSub:
		if pm.Metadata.Get(messaging.HeaderTraceID) != "trace-e2e-ok" {
			t.Fatalf("PaymentCaptured TraceID = %q, want trace-e2e-ok", pm.Metadata.Get(messaging.HeaderTraceID))
		}
		if pm.Metadata.Get(messaging.HeaderEventType) != "PaymentCaptured" {
			t.Fatalf("PaymentCaptured EventType = %q, want PaymentCaptured", pm.Metadata.Get(messaging.HeaderEventType))
		}
		pm.Ack()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for PaymentCaptured integration event")
	}

	confirmed, err := waitForSummaryStatus(runCtx, app.orderingQueries, "ord-100", orderingdomain.StatusConfirmed)
	if err != nil {
		t.Fatalf("waitForSummaryStatus(CONFIRMED): %v", err)
	}
	if confirmed.GetCustomerName() != "Ada Lovelace" || confirmed.GetDisplayTotal() != "$149.00" {
		t.Fatalf("unexpected projected summary: %+v", confirmed)
	}

	// 2. Place order for declined customer -> PaymentFailed -> CancelOrder -> async projection CANCELED.
	if dispErr := app.orderingCommands.Dispatch(
		cqrs.WithTraceID(runCtx, "trace-e2e-fail"),
		&orderingcommands.PlaceOrder{
			OrderId:    "ord-101",
			CustomerId: "cust-declined",
			TotalCents: 9900,
		},
	); dispErr != nil {
		t.Fatalf("PlaceOrder ord-101: %v", dispErr)
	}

	canceled, err := waitForSummaryStatus(runCtx, app.orderingQueries, "ord-101", orderingdomain.StatusCanceled)
	if err != nil {
		t.Fatalf("waitForSummaryStatus(CANCELED): %v", err)
	}
	if canceled.GetCancelReason() != "card declined" {
		t.Fatalf("CancelReason = %q, want card declined", canceled.GetCancelReason())
	}

	// Verify async read model query returns the projected view directly.
	queried, err := query.Execute[*orderingqueries.OrderSummary](
		runCtx,
		app.orderingQueries,
		&orderingqueries.GetOrderSummary{OrderId: "ord-101"},
	)
	if err != nil || queried.GetStatus() != orderingdomain.StatusCanceled {
		t.Fatalf("GetOrderSummary(ord-101) = (%+v, %v)", queried, err)
	}
}

func TestPoisonQueueReceivesMalformedIntegrationMessage(t *testing.T) {
	app, err := newApp(watermill.NopLogger{}, false)
	if err != nil {
		t.Fatalf("newApp: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := app.Close(); closeErr != nil {
			t.Errorf("close app: %v", closeErr)
		}
	})

	runCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	poisonSub, err := app.pubsub.Subscribe(runCtx, messaging.TopicPoison)
	if err != nil {
		t.Fatalf("subscribe poison: %v", err)
	}
	startTestApp(runCtx, t, app)

	badRaw, err := proto.Marshal(&paymentsevents.PaymentFailed{OrderId: ""})
	if err != nil {
		t.Fatalf("marshal bad proto: %v", err)
	}
	badMsg := message.NewMessage("bad-payment-1", badRaw)
	badMsg.Metadata.Set(messaging.HeaderEventType, "PaymentFailed")
	if pubErr := app.pubsub.Publish(messaging.TopicPaymentsEvents, badMsg); pubErr != nil {
		t.Fatalf("publish bad payment event: %v", pubErr)
	}

	select {
	case pm := <-poisonSub:
		if pm.Metadata.Get(middleware.ReasonForPoisonedKey) == "" {
			t.Fatal("expected ReasonForPoisonedKey on poisoned message")
		}
		pm.Ack()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for poisoned message on TopicPoison")
	}
}

func TestPassthroughErrorsSurfaceDomainRejectionsToWatermill(t *testing.T) {
	// Configure an ordering bus with WithPassthroughErrors so domain rejections surface to Watermill.
	passthroughBus, err := command.NewBus(
		command.WithPassthroughErrors(),
		command.WithMiddleware(
			command.ObservabilityMiddleware(),
			func(next command.UntypedFunc) command.UntypedFunc {
				return func(ctx context.Context, cmd any) error {
					return classifyOrderingError(next(ctx, cmd))
				}
			},
		),
	)
	if err != nil {
		t.Fatalf("NewBus(WithPassthroughErrors): %v", err)
	}
	store := orderingpersistence.NewOrderStore(false)
	orders, err := orderingpersistence.NewOrderAdapter(
		store,
		persistence.Decider[orderingdomain.Order, any]{
			Initial: orderingdomain.InitialOrder,
			Evolve:  orderingdomain.EvolveOrder,
		},
		func(_ string, _ any) (string, []byte, bool, error) { return "", nil, false, nil },
	)
	if err != nil {
		t.Fatalf("NewOrderAdapter: %v", err)
	}
	if regErr := registerOrderingHandlers(passthroughBus, orders); regErr != nil {
		t.Fatalf("registerOrderingHandlers: %v", regErr)
	}

	err = passthroughBus.Dispatch(context.Background(), &orderingcommands.CancelOrder{
		OrderId: "missing-ord",
		Reason:  "duplicate",
	})
	if !command.IsRejected(err) {
		t.Fatalf("expected command.IsRejected(err), got %v", err)
	}
}

func startTestApp(ctx context.Context, t *testing.T, app *wiredApp) {
	t.Helper()
	go func() {
		if runErr := app.router.Run(ctx); runErr != nil && ctx.Err() == nil {
			t.Errorf("router.Run: %v", runErr)
		}
	}()
	select {
	case <-app.router.Running():
	case <-time.After(2 * time.Second):
		t.Fatal("router did not start")
	}
	go func() {
		if fwdErr := app.orderForwarder.Run(ctx); fwdErr != nil && ctx.Err() == nil {
			t.Errorf("orderForwarder.Run: %v", fwdErr)
		}
	}()
	go func() {
		if fwdErr := app.paymentForwarder.Run(ctx); fwdErr != nil && ctx.Err() == nil {
			t.Errorf("paymentForwarder.Run: %v", fwdErr)
		}
	}()
}
