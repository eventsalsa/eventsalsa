package messaging_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/messaging"
	"eventsalsa.dev/store"
)

type failingPublisher struct {
	err error
}

func (f failingPublisher) Publish(string, ...*message.Message) error { return f.err }
func (failingPublisher) Close() error                                { return nil }

func TestDomainRelayReactorPublishesAndClassifiesFailures(t *testing.T) {
	t.Parallel()

	ps := gochannel.NewGoChannel(gochannel.Config{OutputChannelBuffer: 4}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := ps.Close(); err != nil {
			t.Errorf("ps.Close: %v", err)
		}
	})

	ch, err := ps.Subscribe(context.Background(), messaging.TopicOrderingDomainEvents)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	relay, err := messaging.NewDomainRelayReactor("order_domain_relay", ps, messaging.TopicOrderingDomainEvents)
	if err != nil {
		t.Fatalf("NewDomainRelayReactor: %v", err)
	}

	if relay.Name() != "order_domain_relay" {
		t.Fatalf("Name = %q, want order_domain_relay", relay.Name())
	}

	ev := store.PersistedEvent{
		EventID:   uuid.New(),
		StreamID:  "ord-9",
		EventType: "OrderPlaced",
		Payload:   []byte(`{}`),
	}
	if reactErr := relay.React(context.Background(), ev); reactErr != nil {
		t.Fatalf("React: %v", reactErr)
	}

	select {
	case m := <-ch:
		m.Ack()
		if m.Metadata.Get(messaging.HeaderPartitionKey) != "ord-9" {
			t.Fatalf("PartitionKey = %q, want ord-9", m.Metadata.Get(messaging.HeaderPartitionKey))
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for relayed message")
	}

	brokenRelay, err := messaging.NewDomainRelayReactor("broken", failingPublisher{err: errors.New("net down")}, "t")
	if err != nil {
		t.Fatalf("broken relay: %v", err)
	}
	if rErr := brokenRelay.React(context.Background(), ev); !failure.IsRetryable(rErr) {
		t.Fatalf("err = %v, want failure.IsRetryable", rErr)
	}
	if pErr := relay.React(context.Background(), store.PersistedEvent{}); !failure.IsPermanent(pErr) {
		t.Fatalf("malformed event err = %v, want failure.IsPermanent", pErr)
	}
}
