package messaging_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
)

type stubOutboxStore struct {
	table *messaging.OutboxTable
	mu    sync.Mutex
}

func (s *stubOutboxStore) PendingOutbox(limit int) []messaging.OutboxRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.table.Pending(limit)
}

func (s *stubOutboxStore) MarkOutboxPublished(ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.table.MarkPublished(ids...)
}

type failOncePublisher struct {
	next      message.Publisher
	remaining int
}

func (p *failOncePublisher) Publish(topic string, msgs ...*message.Message) error {
	if p.remaining > 0 {
		p.remaining--
		return errors.New("broker temporarily unavailable")
	}
	return p.next.Publish(topic, msgs...)
}

func (p *failOncePublisher) Close() error {
	return p.next.Close()
}

func TestOutboxForwarderRetriesUnpublishedAndAcksOnSuccess(t *testing.T) {
	ps := gochannel.NewGoChannel(gochannel.Config{
		OutputChannelBuffer: 8,
		PreserveContext:     false,
	}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := ps.Close(); err != nil {
			t.Errorf("close pubsub: %v", err)
		}
	})

	sub, err := ps.Subscribe(context.Background(), messaging.TopicOrderingEvents)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	table := &messaging.OutboxTable{}
	table.Append([]messaging.OutboxRecord{
		{
			ID:          "out-1",
			Topic:       messaging.TopicOrderingEvents,
			EventType:   "OrderPlaced",
			AggregateID: "ord-1",
			TraceID:     "tr-1",
			CausationID: "cmd-1",
			Payload:     []byte("ok"),
		},
	})
	store := &stubOutboxStore{table: table}

	pub := &failOncePublisher{next: ps, remaining: 1}
	fwd, err := messaging.NewOutboxForwarder(store, pub, 5*time.Millisecond)
	if err != nil {
		t.Fatalf("NewOutboxForwarder: %v", err)
	}

	if _, relayErr := fwd.RelayOnce(context.Background()); relayErr == nil {
		t.Fatal("expected transient publish error on attempt 1")
	}
	if _, pending := table.Stats(); pending != 1 {
		t.Fatalf("pending = %d, want 1 after failed relay", pending)
	}

	n, err := fwd.RelayOnce(context.Background())
	if err != nil {
		t.Fatalf("RelayOnce retry: %v", err)
	}
	if n != 1 {
		t.Fatalf("published = %d, want 1", n)
	}
	if _, pending := table.Stats(); pending != 0 {
		t.Fatalf("pending = %d, want 0 after successful relay", pending)
	}

	select {
	case msg := <-sub:
		if msg.Metadata.Get(messaging.HeaderEventType) != "OrderPlaced" {
			t.Fatalf("HeaderEventType = %q, want OrderPlaced", msg.Metadata.Get(messaging.HeaderEventType))
		}
		if msg.Metadata.Get(messaging.HeaderPartitionKey) != "ord-1" {
			t.Fatalf("HeaderPartitionKey = %q, want ord-1", msg.Metadata.Get(messaging.HeaderPartitionKey))
		}
		msg.Ack()
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for relayed message")
	}
}
