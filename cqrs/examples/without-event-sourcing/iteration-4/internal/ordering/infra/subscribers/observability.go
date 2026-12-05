package subscribers

import (
	"context"
	"fmt"
	"strings"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
)

type orderScopedProto interface {
	proto.Message
	GetOrderId() string
}

func decodeOrderScopedProto(msg *message.Message, dst orderScopedProto) (context.Context, error) {
	if err := proto.Unmarshal(msg.Payload, dst); err != nil {
		return nil, markPermanent(fmt.Errorf("%w: %w", ErrInvalidEvent, err))
	}
	if strings.TrimSpace(dst.GetOrderId()) == "" {
		return nil, markPermanent(ErrInvalidEvent)
	}
	return contextWithEventObservability(msg.Context(), msg), nil
}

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
