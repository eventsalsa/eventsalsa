// Package messaging bridges Protobuf CQRS commands and cqrs.Observability over Watermill.
package messaging

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"github.com/ThreeDotsLabs/watermill/message"
	"google.golang.org/protobuf/proto"

	"eventsalsa.dev/cqrs"
)

// Metadata header keys carrying causal lineage and partition hints across Watermill transports.
const (
	HeaderTraceID      = "eventsalsa_trace_id"
	HeaderCausationID  = "eventsalsa_causation_id"
	HeaderCommandType  = "eventsalsa_command_type"
	HeaderPartitionKey = "eventsalsa_partition_key"
)

// ErrNilMessage indicates a nil Watermill message or empty command was supplied.
var ErrNilMessage = errors.New("messaging: command payload cannot be nil")

// CommandToMessage serializes cmd with Protobuf and stamps causal lineage onto msg.Metadata.
//
// When the caller context comes from inside an active command handler (obs.CommandID != ""),
// that parent CommandID becomes HeaderCausationID for the queued async command; otherwise
// any existing obs.CausationID is preserved.
func CommandToMessage(
	ctx context.Context,
	cmdType string,
	cmd proto.Message,
	partitionKey string,
) (*message.Message, error) {
	if cmd == nil {
		return nil, ErrNilMessage
	}
	payload, err := proto.Marshal(cmd)
	if err != nil {
		return nil, fmt.Errorf("marshal command %s: %w", cmdType, err)
	}

	msg := message.NewMessage(uuid.New().String(), payload)
	obs, _ := cqrs.ObservabilityFromContext(ctx)
	traceID := obs.TraceID
	if traceID == "" {
		traceID = uuid.New().String()
	}
	causationID := obs.CausationID
	if obs.CommandID != "" {
		causationID = obs.CommandID
	}

	msg.Metadata.Set(HeaderCommandType, cmdType)
	msg.Metadata.Set(HeaderTraceID, traceID)
	if causationID != "" {
		msg.Metadata.Set(HeaderCausationID, causationID)
	}
	if partitionKey != "" {
		msg.Metadata.Set(HeaderPartitionKey, partitionKey)
	}
	return msg, nil
}

// ContextWithMessageObservability rebuilds cqrs.Observability on ctx from Watermill metadata.
//
// CommandID is intentionally left empty so command.ObservabilityMiddleware on the worker
// mints one fresh CommandID per worker execution while leaving CausationID untouched.
func ContextWithMessageObservability(ctx context.Context, msg *message.Message) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if msg == nil {
		return ctx
	}

	return cqrs.WithObservability(ctx, cqrs.Observability{
		TraceID:     msg.Metadata.Get(HeaderTraceID),
		CausationID: msg.Metadata.Get(HeaderCausationID),
	})
}
