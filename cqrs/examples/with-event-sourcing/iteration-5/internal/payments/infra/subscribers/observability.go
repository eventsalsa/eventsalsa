package subscribers

import (
	"context"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs"
)

func contextWithEventObservability(ctx context.Context, msg *message.Message) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if msg == nil {
		return ctx
	}
	causationID := msg.Metadata.Get("event_id")
	if causationID == "" {
		causationID = msg.Metadata.Get("causation_id")
	}
	// Leave CommandID empty so ObservabilityMiddleware mints a fresh CommandID without overwriting CausationID.
	return cqrs.WithObservability(ctx, cqrs.Observability{
		TraceID:     msg.Metadata.Get("trace_id"),
		CausationID: causationID,
	})
}
