package messaging_test

import (
	"context"
	"testing"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/messaging"
)

func TestContextWithMessageObservability(t *testing.T) {
	msg := message.NewMessage("evt-99", nil)
	messaging.InjectObservability(msg, "trace-123", "cmd-01")
	msg.Metadata.Set(messaging.HeaderEventID, "evt-99")

	restoredCtx := messaging.ContextWithMessageObservability(context.Background(), msg)
	obs, ok := cqrs.ObservabilityFromContext(restoredCtx)
	if !ok {
		t.Fatal("expected observability on restored context")
	}
	if obs.TraceID != "trace-123" {
		t.Fatalf("TraceID = %q, want trace-123", obs.TraceID)
	}
	if obs.CausationID != "evt-99" {
		t.Fatalf("CausationID = %q, want evt-99", obs.CausationID)
	}
	if obs.CommandID != "" {
		t.Fatalf("CommandID = %q, want empty so downstream middleware mints fresh ID", obs.CommandID)
	}
}
