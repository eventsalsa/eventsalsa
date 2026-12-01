package messaging_test

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message/router/middleware"
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/messaging"
	"eventsalsa.dev/store"
)

func TestWatermillPoisonHandlerPublishesIsolatedEventToSharedDLQ(t *testing.T) {
	t.Parallel()

	pubsub := gochannel.NewGoChannel(gochannel.Config{OutputChannelBuffer: 8}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := pubsub.Close(); err != nil {
			t.Errorf("pubsub.Close: %v", err)
		}
	})

	poisonCh, err := pubsub.Subscribe(t.Context(), messaging.TopicOrdersPoison)
	if err != nil {
		t.Fatalf("Subscribe poison: %v", err)
	}

	handler, err := messaging.NewWatermillPoisonHandler(pubsub, messaging.TopicOrdersPoison)
	if err != nil {
		t.Fatalf("NewWatermillPoisonHandler: %v", err)
	}

	eventID := uuid.New()
	if hErr := handler(t.Context(), "order_domain_relay", []store.PersistedEvent{{
		EventID:   eventID,
		StreamID:  "ord-bad",
		EventType: "OrderConfirmed",
		TraceID:   store.NullString{String: "trace-poison", Valid: true},
	}}, errors.New("broker unavailable")); hErr != nil {
		t.Fatalf("PoisonHandler: %v", hErr)
	}

	select {
	case msg := <-poisonCh:
		msg.Ack()
		if msg.Metadata.Get(messaging.HeaderPoisonSource) != "consumer_reactor" ||
			msg.Metadata.Get(middleware.ReasonForPoisonedKey) != "broker unavailable" ||
			msg.Metadata.Get(middleware.PoisonedHandlerKey) != "order_domain_relay" ||
			msg.Metadata.Get(messaging.HeaderTraceID) != "trace-poison" {
			t.Fatalf("unexpected poison metadata: %+v", msg.Metadata)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for poison DLQ message")
	}
}
