package messaging

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/ThreeDotsLabs/watermill/message"

	"eventsalsa.dev/cqrs"
	"eventsalsa.dev/store"
)

// ErrMalformedPersistedEvent indicates a persisted event lacks required identity or type metadata.
var ErrMalformedPersistedEvent = errors.New("messaging: persisted event requires non-nil event_id and event_type")

// MessageFromPersistedEvent wraps ev as a Watermill message carrying lineage & partition metadata.
//
//nolint:gocritic // hugeParam: matches store.PersistedEvent value contract
func MessageFromPersistedEvent(ev store.PersistedEvent) (*message.Message, error) {
	if ev.EventID == uuid.Nil() || strings.TrimSpace(ev.EventType) == "" {
		return nil, ErrMalformedPersistedEvent
	}

	msg := message.NewMessage(ev.EventID.String(), slices.Clone(ev.Payload))
	SetPersistedEventMetadata(msg, ev)
	return msg, nil
}

// SetPersistedEventMetadata copies store.PersistedEvent headers onto msg.Metadata.
//
//nolint:gocritic // hugeParam: shares store.PersistedEvent value contract
func SetPersistedEventMetadata(msg *message.Message, ev store.PersistedEvent) {
	if msg == nil {
		return
	}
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

// PersistedEventFromMessage reconstructs event envelope fields from a Watermill message so
// eventmap-gen decoders (persistence.FromESEvent) can unmarshal the internal domain event.
func PersistedEventFromMessage(msg *message.Message) (store.PersistedEvent, error) {
	if msg == nil {
		return store.PersistedEvent{}, ErrMalformedPersistedEvent
	}
	evVer, err := parseOptionalInt(msg.Metadata.Get(HeaderEventVersion))
	if err != nil {
		return store.PersistedEvent{}, fmt.Errorf("%w: event_version: %w", ErrMalformedPersistedEvent, err)
	}
	streamVer, err := parseOptionalInt64(msg.Metadata.Get(HeaderStreamVersion))
	if err != nil {
		return store.PersistedEvent{}, fmt.Errorf("%w: stream_version: %w", ErrMalformedPersistedEvent, err)
	}
	globalPos, err := parseOptionalInt64(msg.Metadata.Get(HeaderGlobalPosition))
	if err != nil {
		return store.PersistedEvent{}, fmt.Errorf("%w: global_position: %w", ErrMalformedPersistedEvent, err)
	}
	txID, err := parseOptionalUint64(msg.Metadata.Get(HeaderTransactionID))
	if err != nil {
		return store.PersistedEvent{}, fmt.Errorf("%w: transaction_id: %w", ErrMalformedPersistedEvent, err)
	}
	parsedID, err := uuid.Parse(msg.Metadata.Get(HeaderEventID))
	if err != nil {
		return store.PersistedEvent{}, fmt.Errorf("%w: event_id: %w", ErrMalformedPersistedEvent, err)
	}

	return store.PersistedEvent{
		EventID:        parsedID,
		StreamType:     msg.Metadata.Get(HeaderStreamType),
		StreamID:       msg.Metadata.Get(HeaderStreamID),
		StreamVersion:  streamVer,
		GlobalPosition: globalPos,
		TransactionID:  txID,
		EventType:      msg.Metadata.Get(HeaderEventType),
		EventVersion:   evVer,
		Payload:        slices.Clone(msg.Payload),
		TraceID: store.NullString{
			String: msg.Metadata.Get(HeaderTraceID),
			Valid:  msg.Metadata.Get(HeaderTraceID) != "",
		},
		CausationID: store.NullString{
			String: msg.Metadata.Get(HeaderCausationID),
			Valid:  msg.Metadata.Get(HeaderCausationID) != "",
		},
	}, nil
}

func parseOptionalInt(raw string) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return 0, nil
	}
	return strconv.Atoi(raw)
}

func parseOptionalInt64(raw string) (int64, error) {
	if strings.TrimSpace(raw) == "" {
		return 0, nil
	}
	return strconv.ParseInt(raw, 10, 64)
}

func parseOptionalUint64(raw string) (uint64, error) {
	if strings.TrimSpace(raw) == "" {
		return 0, nil
	}
	return strconv.ParseUint(raw, 10, 64)
}

// ContextWithMessageEventCausation restores cqrs.Observability from Watermill event headers.
//
// Mirrors postgres.ContextWithEventCausation across transport boundaries: sets TraceID from
// HeaderTraceID, sets CausationID from HeaderEventID (falling back to HeaderCausationID), and leaves
// CommandID empty so downstream command.ObservabilityMiddleware stamps a fresh CommandID without
// overwriting EventID as the command's CausationID.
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
