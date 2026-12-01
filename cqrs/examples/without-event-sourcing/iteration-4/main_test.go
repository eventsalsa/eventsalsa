package main

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/commands"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/acl"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/messaging"
	infrapersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/persistence"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/queries"
	"eventsalsa.dev/cqrs/persistence"
	"eventsalsa.dev/cqrs/query"
)

func startAppForTest(
	t *testing.T,
	app *wiredApp,
) (poisonCh <-chan *message.Message, routerErrCh <-chan error) {
	t.Helper()

	ctx := t.Context()
	poisonCh, err := app.pubsub.Subscribe(ctx, messaging.TopicOrdersPoison)
	if err != nil {
		t.Fatalf("Subscribe poison topic: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- app.router.Run(ctx)
	}()

	select {
	case <-app.router.Running():
	case rErr := <-errCh:
		t.Fatalf("router failed to start: %v", rErr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Watermill router")
	}
	return poisonCh, errCh
}

func readPoisonMessage(t *testing.T, ch <-chan *message.Message) *message.Message {
	t.Helper()

	select {
	case msg := <-ch:
		msg.Ack()
		return msg
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for poison message")
		return nil
	}
}

func TestIteration4AsyncDispatchObservabilityAndPoisonRouting(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	app, err := newApp(watermill.NopLogger{})
	if err != nil {
		t.Fatalf("newApp: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := app.Close(); closeErr != nil {
			t.Errorf("Close: %v", closeErr)
		}
	})

	poisonCh, _ := startAppForTest(t, app)
	reqCtx := cqrs.WithTraceID(ctx, "test-async-trace")

	// Missing view returns persistence.ErrNotFound.
	if _, qErr := query.Execute[*queries.OrderSummary](
		ctx, app.queries, &queries.GetOrderSummary{OrderId: "missing"},
	); !errors.Is(qErr, persistence.ErrNotFound) {
		t.Fatalf("missing GetOrderSummary err = %v, want %v", qErr, persistence.ErrNotFound)
	}

	// Valid PlaceOrder recovers from MemoryDB's initial ErrTransientWrite inside command.RetryMiddleware.
	if dErr := app.edgeCommands.Dispatch(reqCtx, &commands.PlaceOrder{
		OrderId:    "ord-1",
		CustomerId: "cust-42",
		TotalCents: 2500,
	}); dErr != nil {
		t.Fatalf("enqueue PlaceOrder: %v", dErr)
	}

	summary, err := waitUntilStatus(ctx, app.queries, "ord-1", domain.StatusPending)
	if err != nil {
		t.Fatalf("waitUntilStatus PENDING: %v", err)
	}
	if summary.GetDisplayTotal() != "$25.00" || summary.GetCustomerName() != "Ada Lovelace" {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	// Prove TraceID + edge CommandID -> worker CausationID survived GoChannel{PreserveContext: false}.
	obs, ok := app.db.LastObservability("ord-1")
	if !ok {
		t.Fatal("expected recorded observability after Save")
	}
	if obs.TraceID != "test-async-trace" {
		t.Fatalf("worker TraceID = %q, want %q", obs.TraceID, "test-async-trace")
	}
	if obs.CausationID == "" || obs.CommandID == "" || obs.CausationID == obs.CommandID {
		t.Fatalf("expected distinct edge CausationID and worker CommandID, got %+v", obs)
	}

	// Domain rejection reaches PoisonQueue immediately with original TraceID preserved.
	if dErr := app.edgeCommands.Dispatch(reqCtx, &commands.PlaceOrder{
		OrderId:    "ord-invalid",
		CustomerId: "cust-42",
		TotalCents: 0,
	}); dErr != nil {
		t.Fatalf("enqueue invalid PlaceOrder: %v", dErr)
	}
	rejMsg := readPoisonMessage(t, poisonCh)
	if rejMsg.Metadata.Get(messaging.HeaderTraceID) != "test-async-trace" {
		t.Fatalf("poison TraceID = %q, want %q", rejMsg.Metadata.Get(messaging.HeaderTraceID), "test-async-trace")
	}
	if !strings.Contains(rejMsg.Metadata.Get(middleware.ReasonForPoisonedKey), domain.ErrInvalidOrderTotal.Error()) {
		t.Fatalf("poison reason = %q, want substring %q",
			rejMsg.Metadata.Get(middleware.ReasonForPoisonedKey), domain.ErrInvalidOrderTotal.Error())
	}

	// Valid CancelOrder + corrupt Protobuf bytes also quarantine cleanly on PoisonQueue.
	if dErr := app.edgeCommands.Dispatch(reqCtx, &commands.CancelOrder{
		OrderId: "ord-1",
		Reason:  "customer request",
	}); dErr != nil {
		t.Fatalf("enqueue CancelOrder: %v", dErr)
	}
	if _, err = waitUntilStatus(ctx, app.queries, "ord-1", domain.StatusCanceled); err != nil {
		t.Fatalf("waitUntilStatus CANCELED: %v", err)
	}

	corrupt := message.NewMessage("corrupt-1", []byte{0xff, 0x00, 0xfe})
	corrupt.Metadata.Set(messaging.HeaderTraceID, "trace-corrupt")
	if pErr := app.pubsub.Publish(messaging.TopicPlaceOrder, corrupt); pErr != nil {
		t.Fatalf("publish corrupt payload: %v", pErr)
	}
	corruptPoison := readPoisonMessage(t, poisonCh)
	if !strings.Contains(corruptPoison.Metadata.Get(middleware.ReasonForPoisonedKey), messaging.ErrPermanentUnmarshal.Error()) {
		t.Fatalf("corrupt poison reason = %q, want %q",
			corruptPoison.Metadata.Get(middleware.ReasonForPoisonedKey), messaging.ErrPermanentUnmarshal.Error())
	}
}

func TestIteration4RejectionsBypassRetriesWhileOutageExhaustsRetries(t *testing.T) {
	t.Parallel()

	db := infrapersistence.NewMemoryDB()
	db.SetPersistentFailure(true) // force infrastructure outage immediately without waiting on initial transient flake

	var attempts atomic.Int32
	workerBus, err := newWorkerCommandBus(
		db,
		command.WithMiddleware(func(next command.UntypedFunc) command.UntypedFunc {
			return func(ctx context.Context, cmd any) error {
				attempts.Add(1)
				return next(ctx, cmd)
			}
		}),
	)
	if err != nil {
		t.Fatalf("newWorkerCommandBus: %v", err)
	}

	pubsub := gochannel.NewGoChannel(gochannel.Config{OutputChannelBuffer: 32}, watermill.NopLogger{})
	t.Cleanup(func() {
		if closeErr := pubsub.Close(); closeErr != nil {
			t.Errorf("pubsub.Close: %v", closeErr)
		}
	})

	router, err := messaging.NewCommandWorkerRouter(pubsub, pubsub, workerBus, messaging.WorkerConfig{
		Logger:          watermill.NopLogger{},
		MaxRetries:      2,
		InitialInterval: 2 * time.Millisecond,
		MaxInterval:     5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewCommandWorkerRouter: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := router.Close(); closeErr != nil {
			t.Errorf("router.Close: %v", closeErr)
		}
	})

	poisonCh, err := pubsub.Subscribe(t.Context(), messaging.TopicOrdersPoison)
	if err != nil {
		t.Fatalf("Subscribe poison: %v", err)
	}

	go func() {
		if runErr := router.Run(t.Context()); runErr != nil && !errors.Is(runErr, context.Canceled) {
			t.Errorf("router.Run: %v", runErr)
		}
	}()
	select {
	case <-router.Running():
	case <-time.After(3 * time.Second):
		t.Fatal("router start timeout")
	}

	pub, err := messaging.NewCommandPublisher(pubsub)
	if err != nil {
		t.Fatalf("NewCommandPublisher: %v", err)
	}

	// 1. Domain rejection (TotalCents == 0) happens before DB save; Watermill must execute ONCE (no retries).
	if pErr := pub.PlaceOrder(t.Context(), &commands.PlaceOrder{
		OrderId:    "ord-rej",
		CustomerId: "cust-42",
		TotalCents: 0,
	}); pErr != nil {
		t.Fatalf("publish invalid command: %v", pErr)
	}
	rejPoison := readPoisonMessage(t, poisonCh)
	if !strings.Contains(rejPoison.Metadata.Get(middleware.ReasonForPoisonedKey), domain.ErrInvalidOrderTotal.Error()) {
		t.Fatalf("unexpected poison reason: %q", rejPoison.Metadata.Get(middleware.ReasonForPoisonedKey))
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("rejected command dispatch attempts = %d, want 1 (must bypass Watermill Retry)", got)
	}

	// 2. Persistent infra outage MUST trigger Watermill retries (1 initial + 2 retries = 3 dispatches) before DLQ.
	attempts.Store(0)
	if pErr := pub.PlaceOrder(t.Context(), &commands.PlaceOrder{
		OrderId:    "ord-outage",
		CustomerId: "cust-42",
		TotalCents: 1000,
	}); pErr != nil {
		t.Fatalf("publish valid command during outage: %v", pErr)
	}
	outagePoison := readPoisonMessage(t, poisonCh)
	if !strings.Contains(outagePoison.Metadata.Get(middleware.ReasonForPoisonedKey), infrapersistence.ErrPersistentOutage.Error()) {
		t.Fatalf("unexpected outage poison reason: %q", outagePoison.Metadata.Get(middleware.ReasonForPoisonedKey))
	}
	// Each outer Watermill attempt enters worker command bus (1 initial + 2 Watermill retries = 3 bus entries).
	if got := attempts.Load(); got != 3 {
		t.Fatalf("outage dispatch attempts = %d, want 3 (1 initial + 2 Watermill retries)", got)
	}
}

func TestIteration4RunAndBoundaryGuards(t *testing.T) {
	t.Parallel()

	if err := run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}

	pubsub := gochannel.NewGoChannel(gochannel.Config{OutputChannelBuffer: 8}, watermill.NopLogger{})
	t.Cleanup(func() {
		if closeErr := pubsub.Close(); closeErr != nil {
			t.Errorf("Close: %v", closeErr)
		}
	})
	pub, err := messaging.NewCommandPublisher(pubsub)
	if err != nil {
		t.Fatalf("NewCommandPublisher: %v", err)
	}
	if pErr := pub.PlaceOrder(t.Context(), nil); !errors.Is(pErr, acl.ErrEmptyCommand) {
		t.Fatalf("PlaceOrder(nil) = %v, want %v", pErr, acl.ErrEmptyCommand)
	}
	if pErr := pub.CancelOrder(t.Context(), nil); !errors.Is(pErr, acl.ErrEmptyCommand) {
		t.Fatalf("CancelOrder(nil) = %v, want %v", pErr, acl.ErrEmptyCommand)
	}
	if _, ok := infrapersistence.NewMemoryDB().LastObservability("missing"); ok {
		t.Fatal("expected missing order observability lookup to return false")
	}
	if _, _, loadedErr := infrapersistence.NewMemoryDB().Load(t.Context(), "missing"); !errors.Is(
		loadedErr, persistence.ErrNotFound,
	) {
		t.Fatalf("missing Load err = %v, want %v", loadedErr, persistence.ErrNotFound)
	}
}
