package messaging

import (
	"context"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs"
)

// InjectObservability stamps TraceID and CausationID onto msg.Metadata.
func InjectObservability(msg *message.Message, traceID, causationID string) {
	if msg == nil {
		return
	}
	if traceID != "" {
		msg.Metadata.Set(HeaderTraceID, traceID)
	}
	if causationID != "" {
		msg.Metadata.Set(HeaderCausationID, causationID)
	}
}

// ContextWithMessageObservability restores TraceID and CausationID onto ctx from msg.Metadata.
//
// CausationID uses the incoming event's HeaderEventID (falling back to HeaderCausationID) and
// deliberately leaves CommandID empty so downstream command.ObservabilityMiddleware mints a new
// worker CommandID without overwriting the incoming causal reference.
func ContextWithMessageObservability(ctx context.Context, msg *message.Message) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if msg == nil {
		return ctx
	}

	existing, _ := cqrs.ObservabilityFromContext(ctx)
	traceID := existing.TraceID
	if v := msg.Metadata.Get(HeaderTraceID); v != "" {
		traceID = v
	}

	causationID := msg.Metadata.Get(HeaderEventID)
	if causationID == "" {
		causationID = msg.Metadata.Get(HeaderCausationID)
	}

	return cqrs.WithObservability(ctx, cqrs.Observability{
		TraceID:     traceID,
		CausationID: causationID,
	})
}
