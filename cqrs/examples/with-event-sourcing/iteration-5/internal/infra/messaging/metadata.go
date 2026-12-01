// Package messaging bridges consumer.Reactor event streams with Watermill routers and DLQs.
package messaging

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/store"
)

// Metadata headers preserving store.PersistedEvent lineage and partition identity across Watermill.
const (
	HeaderEventID        = "eventsalsa_event_id"
	HeaderStreamType     = "eventsalsa_stream_type"
	HeaderStreamID       = "eventsalsa_stream_id"
	HeaderStreamVersion  = "eventsalsa_stream_version"
	HeaderGlobalPosition = "eventsalsa_global_position"
	HeaderEventType      = "eventsalsa_event_type"
	HeaderEventVersion   = "eventsalsa_event_version"
	HeaderTransactionID  = "eventsalsa_transaction_id"
	HeaderCreatedAt      = "eventsalsa_created_at"
	HeaderTraceID        = "eventsalsa_trace_id"
	HeaderCausationID    = "eventsalsa_causation_id"
	HeaderPartitionKey   = "eventsalsa_partition_key"
	HeaderMetadata       = "eventsalsa_metadata"
)

// ErrMalformedPersistedEvent indicates a persisted event lacks required identity or type metadata.
var ErrMalformedPersistedEvent = errors.New("messaging: persisted event requires non-nil event_id and event_type")

// MessageFromPersistedEvent translates ev into a Watermill message carrying store metadata.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func MessageFromPersistedEvent(ev store.PersistedEvent) (*message.Message, error) {
	if ev.EventID == uuid.Nil() || strings.TrimSpace(ev.EventType) == "" {
		return nil, ErrMalformedPersistedEvent
	}

	msg := message.NewMessage(ev.EventID.String(), slices.Clone(ev.Payload))
	setEventMetadata(msg, ev)
	return msg, nil
}

//nolint:gocritic // hugeParam: shares store.PersistedEvent value contract with callers
func setEventMetadata(msg *message.Message, ev store.PersistedEvent) {
	if ev.EventID != uuid.Nil() {
		msg.Metadata.Set(HeaderEventID, ev.EventID.String())
	}
	msg.Metadata.Set(HeaderStreamType, ev.StreamType)
	msg.Metadata.Set(HeaderStreamID, ev.StreamID)
	msg.Metadata.Set(HeaderStreamVersion, strconv.FormatInt(ev.StreamVersion, 10))
	msg.Metadata.Set(HeaderGlobalPosition, strconv.FormatInt(ev.GlobalPosition, 10))
	msg.Metadata.Set(HeaderEventType, ev.EventType)
	msg.Metadata.Set(HeaderEventVersion, strconv.Itoa(ev.EventVersion))
	msg.Metadata.Set(HeaderTransactionID, strconv.FormatUint(ev.TransactionID, 10))
	if !ev.CreatedAt.IsZero() {
		msg.Metadata.Set(HeaderCreatedAt, ev.CreatedAt.UTC().Format(time.RFC3339Nano))
	}
	if ev.StreamID != "" {
		msg.Metadata.Set(HeaderPartitionKey, ev.StreamID)
	}
	if ev.TraceID.Valid && ev.TraceID.String != "" {
		msg.Metadata.Set(HeaderTraceID, ev.TraceID.String)
	}
	if ev.CausationID.Valid && ev.CausationID.String != "" {
		msg.Metadata.Set(HeaderCausationID, ev.CausationID.String)
	}
	if len(ev.Metadata) > 0 && string(ev.Metadata) != "{}" {
		msg.Metadata.Set(HeaderMetadata, string(ev.Metadata))
	}
}

// ContextWithMessageEventCausation restores cqrs.Observability from Watermill event headers.
//
// Mirrors postgres.ContextWithEventCausation across async transport boundaries: sets TraceID from
// HeaderTraceID, sets CausationID from HeaderEventID (falling back to HeaderCausationID), and leaves
// CommandID empty so downstream command.ObservabilityMiddleware keeps EventID as CausationID.
func ContextWithMessageEventCausation(ctx context.Context, msg *message.Message) context.Context {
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
