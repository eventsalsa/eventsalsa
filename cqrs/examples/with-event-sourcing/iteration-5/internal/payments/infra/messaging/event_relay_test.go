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
	"github.com/ThreeDotsLabs/watermill/pubsub/gochannel"

	"eventsalsa.dev/consumer/failure"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/domain/events"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/messaging"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/infra/persistence"
	paymentsevents "eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/payments/public/events"
	"eventsalsa.dev/store"
)

type errPublisher struct {
	err error
}

func (p errPublisher) Publish(string, ...*message.Message) error { return p.err }
func (errPublisher) Close() error                                { return nil }

func TestPaymentRelayPublishesAndClassifiesFailures(t *testing.T) {
	t.Parallel()

	ps := gochannel.NewGoChannel(gochannel.Config{OutputChannelBuffer: 4}, watermill.NopLogger{})
	t.Cleanup(func() {
		if err := ps.Close(); err != nil {
			t.Errorf("close pubsub: %v", err)
		}
	})

	ch, err := ps.Subscribe(context.Background(), paymentsevents.PaymentCapturedTopic)
	if err != nil {
		t.Fatalf("subscribe captured: %v", err)
	}

	relay, err := messaging.NewEventRelay(ps)
	if err != nil {
		t.Fatalf("NewEventRelay: %v", err)
	}
	payload, err := json.Marshal(events.PaymentCaptured{
		PaymentID:   "pay-1",
		CustomerID:  "cust-42",
		AmountCents: 14900,
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	pe := store.PersistedEvent{
		StreamType:   persistence.StreamType,
		StreamID:     "ord-100",
		EventID:      uuid.New(),
		EventType:    "PaymentCaptured",
		EventVersion: 1,
		Payload:      payload,
	}
	if rErr := relay.React(context.Background(), pe); rErr != nil {
		t.Fatalf("React(PaymentCaptured): %v", rErr)
	}

	select {
	case msg := <-ch:
		msg.Ack()
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for PaymentCaptured message")
	}

	permErr := relay.React(context.Background(), store.PersistedEvent{
		EventID:      uuid.New(),
		EventType:    "Unknown",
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
	if retErr := retryRelay.React(context.Background(), pe); !failure.IsRetryable(retErr) {
		t.Fatalf("publish err = %v, want failure.Retryable", retErr)
	}
}
