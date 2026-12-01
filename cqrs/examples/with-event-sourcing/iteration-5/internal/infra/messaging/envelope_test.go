package messaging_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/with-event-sourcing/iteration-5/internal/infra/messaging"
	"eventsalsa.dev/store"
)

func TestEnvelopeRoundTripAndObservability(t *testing.T) {
	t.Parallel()

	eventID := uuid.New()
	ev := store.PersistedEvent{
		EventID:        eventID,
		StreamType:     "Order",
		StreamID:       "ord-7",
		StreamVersion:  4,
		GlobalPosition: 101,
		TransactionID:  55,
		EventType:      "OrderConfirmed",
		EventVersion:   1,
		Payload:        []byte(`{}`),
		Metadata:       []byte(`{"origin":"api"}`),
		TraceID:        store.NullString{String: "trace-root", Valid: true},
		CausationID:    store.NullString{String: "cmd-confirm", Valid: true},
		CreatedAt:      time.Unix(1700000000, 0).UTC(),
	}

	msg, err := messaging.MessageFromPersistedEvent(ev)
	if err != nil {
		t.Fatalf("MessageFromPersistedEvent: %v", err)
	}
	if msg.Metadata.Get(messaging.HeaderPartitionKey) != "ord-7" {
		t.Fatalf("partition key = %q, want ord-7", msg.Metadata.Get(messaging.HeaderPartitionKey))
	}

	decoded, err := messaging.PersistedEventFromMessage(msg)
	if err != nil || decoded.EventID != eventID || decoded.StreamID != "ord-7" || decoded.EventVersion != 1 {
		t.Fatalf("unexpected decoded persisted event (%+v, %v)", decoded, err)
	}

	// Verify ContextWithMessageEventCausation leaves CommandID empty across command.ObservabilityMiddleware.
	var seen cqrs.Observability
	bus, err := command.NewBus(command.WithMiddleware(command.ObservabilityMiddleware()))
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	command.MustRegister(bus, command.Func[string](func(c context.Context, _ string) error {
		seen, _ = cqrs.ObservabilityFromContext(c)
		return nil
	}))
	if dErr := bus.Dispatch(messaging.ContextWithMessageEventCausation(t.Context(), msg), "ok"); dErr != nil {
		t.Fatalf("Dispatch: %v", dErr)
	}
	if seen.TraceID != "trace-root" || seen.CausationID != eventID.String() || seen.CommandID == eventID.String() {
		t.Fatalf("unexpected causation lineage: %+v", seen)
	}

	if _, badErr := messaging.MessageFromPersistedEvent(store.PersistedEvent{}); !errors.Is(
		badErr, messaging.ErrMalformedPersistedEvent,
	) {
		t.Fatalf("empty event err = %v, want %v", badErr, messaging.ErrMalformedPersistedEvent)
	}
}
