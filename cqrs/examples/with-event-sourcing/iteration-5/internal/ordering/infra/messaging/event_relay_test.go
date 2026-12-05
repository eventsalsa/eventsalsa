package messaging_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/domain/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/messaging"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/infra/persistence"
	orderingevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/ordering/public/events"
	"eventsalsa.dev/store"
)

type errPublisher struct {
	err error
}

func (p errPublisher) Publish(string, ...*message.Message) error { return p.err }
func (errPublisher) Close() error                                { return nil }

func TestEventRelayPublishesAndClassifiesFailures(t *testing.T) {
	t.Parallel()

	ps := gochannel.NewGoChannel(gochannel.Config{OutputChannelBuffer: 8}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := ps.Close(); err != nil {
			t.Errorf("close pubsub: %v", err)
		}
	})

	intCh, err := ps.Subscribe(context.Background(), persistence.InternalOrderConfirmedTopic)
	if err != nil {
		t.Fatalf("subscribe internal: %v", err)
	}
	pubCh, err := ps.Subscribe(context.Background(), orderingevents.OrderConfirmedTopic)
	if err != nil {
		t.Fatalf("subscribe integration: %v", err)
	}

	relay, err := messaging.NewEventRelay(ps)
	if err != nil {
		t.Fatalf("NewEventRelay: %v", err)
	}
	payload, err := json.Marshal(events.OrderConfirmed{PaidAmountCents: 14900})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	pe := store.PersistedEvent{
		StreamType:   persistence.StreamType,
		StreamID:     "ord-55",
		EventID:      uuid.New(),
		EventType:    "OrderConfirmed",
		EventVersion: 1,
		Payload:      payload,
	}
	if rErr := relay.React(context.Background(), pe); rErr != nil {
		t.Fatalf("React(OrderConfirmed): %v", rErr)
	}

	select {
	case msg := <-intCh:
		msg.Ack()
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for internal OrderConfirmed message")
	}
	select {
	case msg := <-pubCh:
		msg.Ack()
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for integration OrderConfirmed message")
	}

	permErr := relay.React(context.Background(), store.PersistedEvent{
		EventID:      uuid.New(),
		EventType:    "UnknownEvent",
		EventVersion: 1,
		Payload:      []byte(`{}`),
	})
	if !failure.IsPermanent(permErr) {
		t.Fatalf("unknown event err = %v, want failure.Permanent", permErr)
	}

	retryRelay, err := messaging.NewEventRelay(errPublisher{err: errors.New("broker down")})
	if err != nil {
		t.Fatalf("NewEventRelay(errPublisher): %v", err)
	}
	retErr := retryRelay.React(context.Background(), pe)
	if !failure.IsRetryable(retErr) {
		t.Fatalf("publish err = %v, want failure.Retryable", retErr)
	}
}

func TestPoisonHandlerPublishesRawPersistedEvent(t *testing.T) {
	t.Parallel()

	ps := gochannel.NewGoChannel(gochannel.Config{OutputChannelBuffer: 4}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := ps.Close(); err != nil {
			t.Errorf("close pubsub: %v", err)
		}
	})
	poisonCh, err := ps.Subscribe(context.Background(), "eventsalsa.poison")
	if err != nil {
		t.Fatalf("subscribe poison: %v", err)
	}

	handler := messaging.NewPoisonHandler(ps, "eventsalsa.poison")
	ev := store.PersistedEvent{
		StreamType: persistence.StreamType,
		StreamID:   "ord-99",
		EventID:    uuid.New(),
		EventType:  "BrokenEvent",
	}
	if pErr := handler(context.Background(), "ordering_event_relay", []store.PersistedEvent{ev}, errors.New("bad schema")); pErr != nil {
		t.Fatalf("PoisonHandler: %v", pErr)
	}

	select {
	case msg := <-poisonCh:
		if msg.Metadata.Get(middleware.PoisonedHandlerKey) != "ordering_event_relay" ||
			msg.Metadata.Get("eventsalsa_poison_source") != "consumer_reactor" {
			t.Fatalf("unexpected poison metadata: %+v", msg.Metadata)
		}
		msg.Ack()
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for poison message")
	}
}
