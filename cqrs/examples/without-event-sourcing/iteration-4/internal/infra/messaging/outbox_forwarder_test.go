package messaging_test

import (
	"errors"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/domain"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/messaging"
	infrapersistence "eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/persistence"
)

func TestOutboxForwarderRelaysBothTopicsAndMarksPublished(t *testing.T) {
	t.Parallel()

	db := infrapersistence.NewMemoryDB()
	warmup := domain.Order{ID: "ord-warmup"}
	if err := db.Save(t.Context(), "ord-warmup", 0, warmup); !errors.Is(
		err, infrapersistence.ErrTransientWrite,
	) {
		t.Fatalf("warmup Save err = %v, want %v", err, infrapersistence.ErrTransientWrite)
	}

	pubsub := gochannel.NewGoChannel(gochannel.Config{OutputChannelBuffer: 16}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := pubsub.Close(); err != nil {
			t.Errorf("pubsub.Close: %v", err)
		}
	})

	domainCh, err := pubsub.Subscribe(t.Context(), messaging.TopicDomainEvents)
	if err != nil {
		t.Fatalf("Subscribe domain: %v", err)
	}
	intCh, err := pubsub.Subscribe(t.Context(), messaging.TopicIntegrationEvents)
	if err != nil {
		t.Fatalf("Subscribe integration: %v", err)
	}

	if err := db.SaveWithOutbox(t.Context(), "ord-7", 0, domain.Order{ID: "ord-7"}, []infrapersistence.OutboxRecord{
		{
			ID:          "out-dom-1",
			Topic:       messaging.TopicDomainEvents,
			EventName:   "OrderPlaced",
			OrderID:     "ord-7",
			TraceID:     "trace-fwd",
			CausationID: "cmd-1",
			Payload:     []byte(`{"OrderID":"ord-7"}`),
		},
		{
			ID:          "out-int-1",
			Topic:       messaging.TopicIntegrationEvents,
			EventName:   "OrderPlaced",
			OrderID:     "ord-7",
			TraceID:     "trace-fwd",
			CausationID: "cmd-1",
			Payload:     []byte("proto-bytes"),
		},
	}); err != nil {
		t.Fatalf("SaveWithOutbox: %v", err)
	}

	fwd, err := messaging.NewOutboxForwarder(db, pubsub, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("NewOutboxForwarder: %v", err)
	}
	n, err := fwd.RelayOnce(t.Context())
	if err != nil || n != 2 {
		t.Fatalf("RelayOnce = (%d, %v), want (2, nil)", n, err)
	}
	if rem := db.PendingOutbox(0); len(rem) != 0 {
		t.Fatalf("expected 0 pending rows after RelayOnce, got %d", len(rem))
	}

	domMsg := <-domainCh
	domMsg.Ack()
	intMsg := <-intCh
	intMsg.Ack()

	if domMsg.Metadata.Get(messaging.HeaderTraceID) != "trace-fwd" ||
		domMsg.Metadata.Get(messaging.HeaderPartitionKey) != "ord-7" {
		t.Fatalf("unexpected domain metadata: %+v", domMsg.Metadata)
	}
	if intMsg.Metadata.Get(messaging.HeaderEventName) != "OrderPlaced" {
		t.Fatalf("unexpected integration metadata: %+v", intMsg.Metadata)
	}
}
