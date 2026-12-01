package messaging_test

import (
	"errors"
	"testing"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/messaging"
	"eventsalsa.dev/store"
)

type stubFailingPublisher struct {
	err error
}

func (p stubFailingPublisher) Publish(_ string, _ ...*message.Message) error { return p.err }
func (p stubFailingPublisher) Close() error                                  { return nil }

func TestOrderDomainRelayReactorErrorClassification(t *testing.T) {
	t.Parallel()

	pubsub := gochannel.NewGoChannel(gochannel.Config{OutputChannelBuffer: 8}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := pubsub.Close(); err != nil {
			t.Errorf("pubsub.Close: %v", err)
		}
	})

	domainCh, err := pubsub.Subscribe(t.Context(), messaging.TopicDomainEvents)
	if err != nil {
		t.Fatalf("Subscribe domain: %v", err)
	}

	relay, err := messaging.NewOrderDomainRelayReactor(pubsub, messaging.TopicDomainEvents)
	if err != nil {
		t.Fatalf("NewOrderDomainRelayReactor: %v", err)
	}
	if relay.Name() != "order_domain_relay" {
		t.Fatalf("Name = %q, want order_domain_relay", relay.Name())
	}

	if rErr := relay.React(t.Context(), store.PersistedEvent{}); !failure.IsPermanent(rErr) {
		t.Fatalf("empty event err = %v, want failure.Permanent", rErr)
	}

	eventID := uuid.New()
	if rErr := relay.React(t.Context(), store.PersistedEvent{
		EventID:   eventID,
		StreamID:  "ord-5",
		EventType: "OrderConfirmed",
	}); rErr != nil {
		t.Fatalf("React valid event: %v", rErr)
	}
	msg := <-domainCh
	msg.Ack()
	if msg.UUID != eventID.String() {
		t.Fatalf("UUID = %q, want %q", msg.UUID, eventID.String())
	}

	failingRelay, err := messaging.NewOrderDomainRelayReactor(
		stubFailingPublisher{err: errors.New("broker timeout")},
		messaging.TopicDomainEvents,
	)
	if err != nil {
		t.Fatalf("NewOrderDomainRelayReactor failing: %v", err)
	}
	if rErr := failingRelay.React(t.Context(), store.PersistedEvent{
		EventID:   uuid.New(),
		EventType: "OrderConfirmed",
	}); !failure.IsRetryable(rErr) {
		t.Fatalf("publish err = %v, want failure.Retryable", rErr)
	}
}
