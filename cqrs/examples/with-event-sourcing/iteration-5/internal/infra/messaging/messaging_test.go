package messaging_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/commands"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/domain"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/messaging"
	"eventsalsa.dev/store"
)

type failingPublisher struct {
	err error
}

func (p failingPublisher) Publish(_ string, _ ...*message.Message) error {
	return p.err
}

func (p failingPublisher) Close() error {
	return nil
}

func startRouterForTest(t *testing.T, router *message.Router) {
	t.Helper()

	go func() {
		if err := router.Run(t.Context()); err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("router.Run: %v", err)
		}
	}()
	select {
	case <-router.Running():
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Watermill router")
	}
}

func TestRelayToPolicyWorkerPreservesEventCausation(t *testing.T) {
	t.Parallel()

	pubsub := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 16,
		PreserveContext:     false,
	}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := pubsub.Close(); err != nil {
			t.Errorf("pubsub.Close: %v", err)
		}
	})

	var mu sync.Mutex
	var dispatched []struct {
		obs cqrs.Observability
		cmd *commands.RequestOrderFulfillment
	}
	doneCh := make(chan struct{}, 1)

	policyBus, err := command.NewBus(
		command.WithMiddleware(command.ObservabilityMiddleware()),
		command.WithPassthroughErrors(),
	)
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	command.MustRegister(policyBus, command.Func[*commands.RequestOrderFulfillment](
		func(ctx context.Context, cmd *commands.RequestOrderFulfillment) error {
			obs, _ := cqrs.ObservabilityFromContext(ctx)
			mu.Lock()
			dispatched = append(dispatched, struct {
				obs cqrs.Observability
				cmd *commands.RequestOrderFulfillment
			}{obs: obs, cmd: cmd})
			mu.Unlock()
			doneCh <- struct{}{}
			return nil
		},
	))

	router, err := messaging.NewFulfillmentPolicyRouter(
		pubsub,
		pubsub,
		policyBus,
		messaging.FulfillmentPolicyConfig{
			EventsTopic:    "events.orders",
			PoisonTopic:    "events.orders.poison",
			DefaultCarrier: "fast-freight",
		},
	)
	if err != nil {
		t.Fatalf("NewFulfillmentPolicyRouter: %v", err)
	}
	t.Cleanup(func() {
		if err := router.Close(); err != nil {
			t.Errorf("router.Close: %v", err)
		}
	})
	startRouterForTest(t, router)

	relay, err := messaging.NewOrderEventRelayReactor(pubsub, "events.orders")
	if err != nil {
		t.Fatalf("NewOrderEventRelayReactor: %v", err)
	}
	if relay.Name() != "order_event_relay" {
		t.Fatalf("Name = %q, want order_event_relay", relay.Name())
	}

	// Non-OrderConfirmed events are ignored cleanly by the fulfillment policy.
	placedID := uuid.New()
	if err := relay.React(t.Context(), store.PersistedEvent{
		EventID:       placedID,
		StreamType:    "Order",
		StreamID:      "ord-77",
		StreamVersion: 1,
		EventType:     "OrderPlaced",
		EventVersion:  1,
		Payload:       []byte(`{"customer_id":"cust-1","total_cents":5000}`),
		TraceID:       store.NullString{String: "trace-root", Valid: true},
	}); err != nil {
		t.Fatalf("React OrderPlaced: %v", err)
	}

	// OrderConfirmed triggers RequestOrderFulfillment with CausationID = confirmedID.
	confirmedID := uuid.New()
	if err := relay.React(t.Context(), store.PersistedEvent{
		EventID:        confirmedID,
		StreamType:     "Order",
		StreamID:       "ord-77",
		StreamVersion:  2,
		GlobalPosition: 42,
		TransactionID:  99,
		EventType:      "OrderConfirmed",
		EventVersion:   1,
		Payload:        []byte(`{}`),
		Metadata:       []byte(`{"source":"api"}`),
		TraceID:        store.NullString{String: "trace-root", Valid: true},
		CausationID:    store.NullString{String: "cmd-confirm-1", Valid: true},
		CreatedAt:      time.Now(),
	}); err != nil {
		t.Fatalf("React OrderConfirmed: %v", err)
	}

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for fulfillment policy command")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(dispatched) != 1 {
		t.Fatalf("dispatched len = %d, want 1", len(dispatched))
	}
	got := dispatched[0]
	if got.cmd.GetOrderId() != "ord-77" || got.cmd.GetCarrier() != "fast-freight" {
		t.Fatalf("unexpected fulfillment command: %+v", got.cmd)
	}
	if got.obs.TraceID != "trace-root" {
		t.Fatalf("TraceID = %q, want trace-root", got.obs.TraceID)
	}
	if got.obs.CausationID != confirmedID.String() {
		t.Fatalf("CausationID = %q, want OrderConfirmed EventID %q", got.obs.CausationID, confirmedID.String())
	}
	if got.obs.CommandID == "" || got.obs.CommandID == confirmedID.String() {
		t.Fatalf("expected fresh worker CommandID distinct from event ID, got %q", got.obs.CommandID)
	}
}

func TestRelayPoisonAndWatermillPoisonShareTopic(t *testing.T) {
	t.Parallel()

	pubsub := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 16,
		PreserveContext:     false,
	}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := pubsub.Close(); err != nil {
			t.Errorf("pubsub.Close: %v", err)
		}
	})

	poisonCh, err := pubsub.Subscribe(t.Context(), "events.orders.poison")
	if err != nil {
		t.Fatalf("Subscribe poison: %v", err)
	}

	// 1. Reactor marks malformed events Permanent and PoisonHandler sends them to events.orders.poison.
	relay, err := messaging.NewOrderEventRelayReactor(pubsub, "events.orders")
	if err != nil {
		t.Fatalf("NewOrderEventRelayReactor: %v", err)
	}
	malformedErr := relay.React(t.Context(), store.PersistedEvent{})
	if !failure.IsPermanent(malformedErr) {
		t.Fatalf("React malformed err = %v, want failure.Permanent", malformedErr)
	}

	transientRelay, err := messaging.NewOrderEventRelayReactor(failingPublisher{err: errors.New("broker down")}, "events.orders")
	if err != nil {
		t.Fatalf("NewOrderEventRelayReactor failing: %v", err)
	}
	if rErr := transientRelay.React(t.Context(), store.PersistedEvent{
		EventID:   uuid.New(),
		EventType: "OrderConfirmed",
	}); !failure.IsRetryable(rErr) {
		t.Fatalf("React publish error = %v, want failure.Retryable", rErr)
	}

	poisonHandler, err := messaging.NewWatermillPoisonHandler(pubsub, "events.orders.poison")
	if err != nil {
		t.Fatalf("NewWatermillPoisonHandler: %v", err)
	}
	confirmedID := uuid.New()
	if pErr := poisonHandler(t.Context(), relay.Name(), []store.PersistedEvent{{
		EventID:    confirmedID,
		StreamType: "Order",
		StreamID:   "ord-poison",
		EventType:  "OrderConfirmed",
		TraceID:    store.NullString{String: "trace-relay-poison", Valid: true},
	}}, errors.New("broker quota exceeded")); pErr != nil {
		t.Fatalf("poisonHandler: %v", pErr)
	}

	select {
	case msg := <-poisonCh:
		msg.Ack()
		if msg.Metadata.Get(messaging.HeaderPoisonSource) != "consumer_reactor" {
			t.Fatalf("poison source = %q, want consumer_reactor", msg.Metadata.Get(messaging.HeaderPoisonSource))
		}
		if msg.Metadata.Get(middleware.ReasonForPoisonedKey) != "broker quota exceeded" {
			t.Fatalf("poison reason = %q", msg.Metadata.Get(middleware.ReasonForPoisonedKey))
		}
		if msg.Metadata.Get(messaging.HeaderTraceID) != "trace-relay-poison" {
			t.Fatalf("poison trace = %q", msg.Metadata.Get(messaging.HeaderTraceID))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for consumer reactor poison message")
	}

	// 2. Watermill router skips Retry on domain.ErrNotConfirmed (wrapped via command.Reject) -> same DLQ topic.
	var dispatchCalls atomic.Int32
	policyBus, err := command.NewBus(command.WithPassthroughErrors())
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	command.MustRegister(policyBus, command.Func[*commands.RequestOrderFulfillment](
		func(context.Context, *commands.RequestOrderFulfillment) error {
			dispatchCalls.Add(1)
			return command.Reject(domain.ErrNotConfirmed)
		},
	))

	router, err := messaging.NewFulfillmentPolicyRouter(
		pubsub,
		pubsub,
		policyBus,
		messaging.FulfillmentPolicyConfig{
			EventsTopic:     "events.orders",
			PoisonTopic:     "events.orders.poison",
			DefaultCarrier:  "fast-freight",
			MaxRetries:      2,
			InitialInterval: 2 * time.Millisecond,
			MaxInterval:     5 * time.Millisecond,
		},
	)
	if err != nil {
		t.Fatalf("NewFulfillmentPolicyRouter: %v", err)
	}
	t.Cleanup(func() {
		if cErr := router.Close(); cErr != nil {
			t.Errorf("router.Close: %v", cErr)
		}
	})
	startRouterForTest(t, router)

	if pErr := relay.React(t.Context(), store.PersistedEvent{
		EventID:   uuid.New(),
		StreamID:  "ord-unconfirmed",
		EventType: "OrderConfirmed",
		TraceID:   store.NullString{String: "trace-policy-rej", Valid: true},
	}); pErr != nil {
		t.Fatalf("relay.React: %v", pErr)
	}

	select {
	case msg := <-poisonCh:
		msg.Ack()
		if !strings.Contains(msg.Metadata.Get(middleware.ReasonForPoisonedKey), domain.ErrNotConfirmed.Error()) {
			t.Fatalf("router poison reason = %q", msg.Metadata.Get(middleware.ReasonForPoisonedKey))
		}
		if msg.Metadata.Get(messaging.HeaderTraceID) != "trace-policy-rej" {
			t.Fatalf("router poison trace = %q", msg.Metadata.Get(messaging.HeaderTraceID))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Watermill router poison message")
	}

	if got := dispatchCalls.Load(); got != 1 {
		t.Fatalf("rejected policy calls = %d, want 1 (must bypass Watermill Retry)", got)
	}
}
