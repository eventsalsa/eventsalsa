package subscribers

import (
	"context"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/cqrs/messaging"
)

func contextWithEventObservability(ctx context.Context, msg *message.Message) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if msg == nil {
		return ctx
	}
	causationID := msg.Metadata.Get(messaging.MetaEventID)
	if causationID == "" {
		causationID = msg.Metadata.Get(messaging.MetaCausationID)
	}
	// Leave CommandID empty so ObservabilityMiddleware mints a fresh CommandID without overwriting CausationID.
	return cqrs.WithObservability(ctx, cqrs.Observability{
		TraceID:     msg.Metadata.Get(messaging.MetaTraceID),
		CausationID: causationID,
	})
}
