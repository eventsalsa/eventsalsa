package messaging_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
)

type sampleCmd struct{}

func TestRouterRoutesRejectedAndPermanentErrorsToPoisonImmediately(t *testing.T) {
	ps := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 8,
		PreserveContext:     false,
	}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := ps.Close(); err != nil {
			t.Errorf("close pubsub: %v", err)
		}
	})

	poisonCh, err := ps.Subscribe(context.Background(), messaging.TopicPoison)
	if err != nil {
		t.Fatalf("subscribe poison: %v", err)
	}

	bus, err := command.NewBus(command.WithPassthroughErrors())
	if err != nil {
		t.Fatalf("NewBus: %v", err)
	}

	var attempts atomic.Int32
	if regErr := command.Register(bus, command.Func[sampleCmd](func(context.Context, sampleCmd) error {
		attempts.Add(1)
		return command.Reject(errors.New("order already confirmed"))
	})); regErr != nil {
		t.Fatalf("Register: %v", regErr)
	}

	router, err := messaging.NewRouter(ps, messaging.RouterConfig{
		MaxRetries:      3,
		InitialInterval: 2 * time.Millisecond,
		MaxInterval:     5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	handler, err := messaging.NewCommandDispatchHandler(bus, func(eventType string, _ []byte) (any, error) {
		if eventType == "BadPayload" {
			return nil, messaging.Permanent(errors.New("bad proto"))
		}
		return sampleCmd{}, nil
	})
	if err != nil {
		t.Fatalf("NewCommandDispatchHandler: %v", err)
	}
	router.AddConsumerHandler("test_handler", "test.topic", ps, handler)

	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		if runErr := router.Run(runCtx); runErr != nil && runCtx.Err() == nil {
			t.Errorf("router.Run: %v", runErr)
		}
	}()
	select {
	case <-router.Running():
	case <-time.After(2 * time.Second):
		t.Fatal("router did not start")
	}

	// 1. Rejected command skips retries (attempt count stays 1) and enters TopicPoison.
	msg1 := message.NewMessage("m-1", nil)
	msg1.Metadata.Set(messaging.HeaderEventType, "Captured")
	if pubErr := ps.Publish("test.topic", msg1); pubErr != nil {
		t.Fatalf("publish m-1: %v", pubErr)
	}

	// 2. Permanent decode error also skips retries and enters TopicPoison.
	msg2 := message.NewMessage("m-2", nil)
	msg2.Metadata.Set(messaging.HeaderEventType, "BadPayload")
	if pubErr := ps.Publish("test.topic", msg2); pubErr != nil {
		t.Fatalf("publish m-2: %v", pubErr)
	}

	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case pm := <-poisonCh:
			seen[pm.UUID] = true
			if pm.Metadata.Get(middleware.ReasonForPoisonedKey) == "" {
				t.Fatalf("missing ReasonForPoisonedKey on %s", pm.UUID)
			}
			pm.Ack()
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for poison messages; got %v", seen)
		}
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempts = %d, want 1 (no retries for rejected command)", attempts.Load())
	}
}
