package messaging_test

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
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/commands"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/acl"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/messaging"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/upstream/payments"
)

func TestRouterRetriesTransientAndShortCircuitsPermanentErrorsToPoison(t *testing.T) {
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

	poisonCh, err := pubsub.Subscribe(t.Context(), messaging.TopicOrdersPoison)
	if err != nil {
		t.Fatalf("Subscribe poison: %v", err)
	}

	var attempts atomic.Int32
	cmdBus, err := command.NewBus(command.WithPassthroughErrors())
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	errTransient := errors.New("db unavailable")
	errDomain := errors.New("cannot cancel already shipped order")

	command.MustRegister(cmdBus, command.Func[*commands.CancelOrder](
		func(_ context.Context, cmd *commands.CancelOrder) error {
			attempts.Add(1)
			if cmd.GetOrderId() == "ord-rejected" {
				return command.Reject(errDomain)
			}
			return errTransient
		},
	))

	router, err := messaging.NewRouter(
		pubsub,
		pubsub,
		cmdBus,
		messaging.NewDomainAuditStore(),
		messaging.RouterConfig{
			MaxRetries:      2,
			InitialInterval: 2 * time.Millisecond,
			MaxInterval:     5 * time.Millisecond,
		},
	)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	t.Cleanup(func() {
		if cErr := router.Close(); cErr != nil {
			t.Errorf("router.Close: %v", cErr)
		}
	})

	go func() {
		if rErr := router.Run(t.Context()); rErr != nil && !errors.Is(rErr, context.Canceled) {
			t.Errorf("router.Run: %v", rErr)
		}
	}()
	select {
	case <-router.Running():
	case <-time.After(3 * time.Second):
		t.Fatal("router start timeout")
	}

	// 1. Corrupt bytes skip Watermill Retry immediately via ErrPermanentDecode.
	corrupt := message.NewMessage("bad-1", []byte{0xff, 0x00, 0xfe})
	if pErr := pubsub.Publish(messaging.TopicPaymentsInbound, corrupt); pErr != nil {
		t.Fatalf("Publish corrupt: %v", pErr)
	}
	msg1 := <-poisonCh
	msg1.Ack()
	if !strings.Contains(msg1.Metadata.Get(middleware.ReasonForPoisonedKey), messaging.ErrPermanentDecode.Error()) {
		t.Fatalf("corrupt reason = %q", msg1.Metadata.Get(middleware.ReasonForPoisonedKey))
	}

	// 2. Domain rejection executes ONCE without Watermill Retry.
	rejPayload, err := proto.Marshal(&payments.PaymentFailed{OrderId: "ord-rejected", Reason: "card"})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if pErr := pubsub.Publish(messaging.TopicPaymentsInbound, message.NewMessage("rej-1", rejPayload)); pErr != nil {
		t.Fatalf("Publish rejected: %v", pErr)
	}
	msg2 := <-poisonCh
	msg2.Ack()
	if got := attempts.Load(); got != 1 {
		t.Fatalf("rejected attempts = %d, want 1", got)
	}
	if !strings.Contains(msg2.Metadata.Get(middleware.ReasonForPoisonedKey), errDomain.Error()) {
		t.Fatalf("rejection reason = %q", msg2.Metadata.Get(middleware.ReasonForPoisonedKey))
	}

	// 3. Invalid external contract (empty order_id) skips retries via acl.ErrInvalidIntegrationEvent.
	invPayload, err := proto.Marshal(&payments.PaymentFailed{OrderId: ""})
	if err != nil {
		t.Fatalf("Marshal invalid: %v", err)
	}
	if pErr := pubsub.Publish(messaging.TopicPaymentsInbound, message.NewMessage("inv-1", invPayload)); pErr != nil {
		t.Fatalf("Publish invalid: %v", pErr)
	}
	msg3 := <-poisonCh
	msg3.Ack()
	if !strings.Contains(msg3.Metadata.Get(middleware.ReasonForPoisonedKey), acl.ErrInvalidIntegrationEvent.Error()) {
		t.Fatalf("invalid reason = %q", msg3.Metadata.Get(middleware.ReasonForPoisonedKey))
	}

	// 4. Transient DB error retries (1 initial + 2 retries = 3) before reaching PoisonQueue.
	attempts.Store(0)
	txPayload, err := proto.Marshal(&payments.PaymentFailed{OrderId: "ord-transient", Reason: "card"})
	if err != nil {
		t.Fatalf("Marshal transient: %v", err)
	}
	if pErr := pubsub.Publish(messaging.TopicPaymentsInbound, message.NewMessage("tx-1", txPayload)); pErr != nil {
		t.Fatalf("Publish transient: %v", pErr)
	}
	msg4 := <-poisonCh
	msg4.Ack()
	if got := attempts.Load(); got != 3 {
		t.Fatalf("transient attempts = %d, want 3 (1 + MaxRetries=2)", got)
	}
}
