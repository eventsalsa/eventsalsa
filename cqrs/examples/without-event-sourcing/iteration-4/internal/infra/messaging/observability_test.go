package messaging_test

import (
	"context"
	"testing"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/command"
	"eventsalsa.dev/cqrs/examples/without-event-sourcing/iteration-4/internal/infra/messaging"
)

func TestContextWithMessageObservabilityPreservesCausationThroughMiddleware(t *testing.T) {
	t.Parallel()

	msg := message.NewMessage("evt-99", nil)
	msg.Metadata.Set(messaging.HeaderEventID, "evt-99")
	messaging.InjectObservability(msg, "trace-1", "cmd-origin")

	ctx := messaging.ContextWithMessageObservability(context.Background(), msg)

	var seen cqrs.Observability
	bus, err := command.NewBus(command.WithMiddleware(command.ObservabilityMiddleware()))
	if err != nil {
		t.Fatalf("command.NewBus: %v", err)
	}
	command.MustRegister(bus, command.Func[string](func(c context.Context, _ string) error {
		seen, _ = cqrs.ObservabilityFromContext(c)
		return nil
	}))

	if dErr := bus.Dispatch(ctx, "ok"); dErr != nil {
		t.Fatalf("Dispatch: %v", dErr)
	}
	if seen.TraceID != "trace-1" || seen.CausationID != "evt-99" || seen.CommandID == "" || seen.CommandID == "evt-99" {
		t.Fatalf("unexpected observability lineage: %+v", seen)
	}
}
