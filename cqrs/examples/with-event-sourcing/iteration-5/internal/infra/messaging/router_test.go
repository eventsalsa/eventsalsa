package messaging_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/commands"
	intevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/acl"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/messaging"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/upstream/payments"
	"eventsalsa.dev/store"
)

func startTestRouter(t *testing.T, router *message.Router) {
	t.Helper()

	go func() {
		if err := router.Run(t.Context()); err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("router.Run: %v", err)
		}
	}()
	select {
	case <-router.Running():
	case <-time.After(3 * time.Second):
		t.Fatal("router start timeout")
	}
}

func TestSharedRouterRoutesInboundReactionOutboundAndPoison(t *testing.T) {
	t.Parallel()

	pubsub := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 32,
		PreserveContext:     false,
	}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := pubsub.Close(); err != nil {
			t.Errorf("pubsub.Close: %v", err)
		}
	})

	intCh, err := pubsub.Subscribe(t.Context(), messaging.TopicIntegrationEvents)
	if err != nil {
		t.Fatalf("Subscribe integration: %v", err)
	}
	poisonCh, err := pubsub.Subscribe(t.Context(), messaging.TopicOrdersPoison)
	if err != nil {
		t.Fatalf("Subscribe poison: %v", err)
	}

	confirmedCh := make(chan cqrs.Observability, 1)
	fulfilledCh := make(chan cqrs.Observability, 1)

	cmdBus, err := command.NewBus(
		command.WithMiddleware(command.ObservabilityMiddleware()),
		command.WithPassthroughErrors(),
	)
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	command.MustRegister(cmdBus, command.Func[*commands.ConfirmOrder](
		func(ctx context.Context, cmd *commands.ConfirmOrder) error {
			if cmd.GetOrderId() == "ord-rejected" {
				return command.Reject(errors.New("order cannot confirm"))
			}
			obs, _ := cqrs.ObservabilityFromContext(ctx)
			confirmedCh <- obs
			return nil
		},
	))
	command.MustRegister(cmdBus, command.Func[*commands.RequestOrderFulfillment](
		func(ctx context.Context, _ *commands.RequestOrderFulfillment) error {
			obs, _ := cqrs.ObservabilityFromContext(ctx)
			fulfilledCh <- obs
			return nil
		},
	))

	router, err := messaging.NewRouter(pubsub, pubsub, cmdBus, messaging.RouterConfig{
		DefaultCarrier:  "fast-freight",
		MaxRetries:      2,
		InitialInterval: 2 * time.Millisecond,
		MaxInterval:     5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	t.Cleanup(func() {
		if cErr := router.Close(); cErr != nil {
			t.Errorf("router.Close: %v", cErr)
		}
	})
	startTestRouter(t, router)

	// 1. Inbound foreign PaymentCaptured -> Inbound ACL -> ConfirmOrder with preserved trace/causation.
	capBytes, err := proto.Marshal(&payments.PaymentCaptured{
		PaymentId:   "pay-1",
		OrderId:     "ord-77",
		AmountCents: 16900,
	})
	if err != nil {
		t.Fatalf("Marshal PaymentCaptured: %v", err)
	}
	inMsg := message.NewMessage("pay-evt-1", capBytes)
	inMsg.Metadata.Set(messaging.HeaderEventID, "pay-evt-1")
	inMsg.Metadata.Set(messaging.HeaderTraceID, "trace-77")
	if pErr := pubsub.Publish(messaging.TopicPaymentsInbound, inMsg); pErr != nil {
		t.Fatalf("Publish PaymentCaptured: %v", pErr)
	}
	confObs := <-confirmedCh
	if confObs.TraceID != "trace-77" || confObs.CausationID != "pay-evt-1" {
		t.Fatalf("unexpected ConfirmOrder observability: %+v", confObs)
	}

	// 2. Relayed OrderConfirmed on domain topic fans out to fulfillment reaction AND outbound integration Proto.
	relay, err := messaging.NewOrderDomainRelayReactor(pubsub, messaging.TopicDomainEvents)
	if err != nil {
		t.Fatalf("NewOrderDomainRelayReactor: %v", err)
	}
	confirmedID := uuid.New()
	if rErr := relay.React(t.Context(), store.PersistedEvent{
		EventID:      confirmedID,
		StreamType:   "Order",
		StreamID:     "ord-77",
		EventType:    "OrderConfirmed",
		EventVersion: 1,
		Payload:      []byte(`{}`),
		TraceID:      store.NullString{String: "trace-77", Valid: true},
	}); rErr != nil {
		t.Fatalf("relay.React: %v", rErr)
	}
	fulObs := <-fulfilledCh
	if fulObs.TraceID != "trace-77" || fulObs.CausationID != confirmedID.String() {
		t.Fatalf("unexpected RequestOrderFulfillment observability: %+v", fulObs)
	}

	intMsg := <-intCh
	intMsg.Ack()
	var intConfirmed intevents.OrderConfirmed
	if uErr := proto.Unmarshal(intMsg.Payload, &intConfirmed); uErr != nil {
		t.Fatalf("Unmarshal outbound OrderConfirmed: %v", uErr)
	}
	if intConfirmed.GetOrderId() != "ord-77" {
		t.Fatalf("outbound OrderId = %q, want ord-77", intConfirmed.GetOrderId())
	}

	// 3. Domain rejection bypasses Watermill Retry cleanly and lands on PoisonQueue.
	rejBytes, err := proto.Marshal(&payments.PaymentCaptured{OrderId: "ord-rejected"})
	if err != nil {
		t.Fatalf("Marshal rejected: %v", err)
	}
	if pErr := pubsub.Publish(messaging.TopicPaymentsInbound, message.NewMessage("pay-rej", rejBytes)); pErr != nil {
		t.Fatalf("Publish rejected: %v", pErr)
	}
	pMsg := <-poisonCh
	pMsg.Ack()
	if !strings.Contains(pMsg.Metadata.Get(middleware.ReasonForPoisonedKey), "order cannot confirm") {
		t.Fatalf("unexpected poison reason: %q", pMsg.Metadata.Get(middleware.ReasonForPoisonedKey))
	}
}

func TestSharedRouterRetriesTransientAndSkipsInvalidContract(t *testing.T) {
	t.Parallel()

	pubsub := gochannel.NewGoChannel(gochannel.Config{OutputChannelBuffer: 16}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := pubsub.Close(); err != nil {
			t.Errorf("pubsub.Close: %v", err)
		}
	})

	poisonCh, err := pubsub.Subscribe(t.Context(), messaging.TopicOrdersPoison)
	if err != nil {
		t.Fatalf("Subscribe poison: %v", err)
	}

	var attempts atomic.Int32
	cmdBus, err := command.NewBus(command.WithPassthroughErrors())
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	command.MustRegister(cmdBus, command.Func[*commands.ConfirmOrder](
		func(context.Context, *commands.ConfirmOrder) error {
			attempts.Add(1)
			return errors.New("temporary postgres outage")
		},
	))

	router, err := messaging.NewRouter(pubsub, pubsub, cmdBus, messaging.RouterConfig{
		DefaultCarrier:  "fast-freight",
		MaxRetries:      2,
		InitialInterval: 2 * time.Millisecond,
		MaxInterval:     5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	t.Cleanup(func() {
		if cErr := router.Close(); cErr != nil {
			t.Errorf("router.Close: %v", cErr)
		}
	})
	startTestRouter(t, router)

	// Invalid contract executes 0 times in command bus.
	badContract, err := proto.Marshal(&payments.PaymentCaptured{OrderId: ""})
	if err != nil {
		t.Fatalf("Marshal bad: %v", err)
	}
	if pErr := pubsub.Publish(messaging.TopicPaymentsInbound, message.NewMessage("bad", badContract)); pErr != nil {
		t.Fatalf("Publish bad: %v", pErr)
	}
	p1 := <-poisonCh
	p1.Ack()
	if !strings.Contains(p1.Metadata.Get(middleware.ReasonForPoisonedKey), acl.ErrInvalidIntegrationEvent.Error()) {
		t.Fatalf("bad contract reason = %q", p1.Metadata.Get(middleware.ReasonForPoisonedKey))
	}

	// Transient outage retries MaxRetries=2 (total 3 attempts).
	goodContract, err := proto.Marshal(&payments.PaymentCaptured{OrderId: "ord-outage"})
	if err != nil {
		t.Fatalf("Marshal good: %v", err)
	}
	if pErr := pubsub.Publish(messaging.TopicPaymentsInbound, message.NewMessage("good", goodContract)); pErr != nil {
		t.Fatalf("Publish good: %v", pErr)
	}
	p2 := <-poisonCh
	p2.Ack()
	if got := attempts.Load(); got != 3 {
		t.Fatalf("outage attempts = %d, want 3", got)
	}
}
