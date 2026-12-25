package postgres

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/store"
)

// Compile-time interface compliance checks.
var (
	_ store.EventStore   = (*Store)(nil)
	_ store.EventReader  = (*Store)(nil)
	_ store.HeadReader   = (*Store)(nil)
	_ store.StreamReader = (*Store)(nil)
)

func TestWithNotifyChannel(t *testing.T) {
	t.Parallel()

	config := NewStoreConfig(WithNotifyChannel("my_events"))

	if config.NotifyChannel != "my_events" {
		t.Errorf("NotifyChannel = %q, want %q", config.NotifyChannel, "my_events")
	}
}

func TestDefaultStoreConfig_NotifyChannelEmpty(t *testing.T) {
	t.Parallel()

	config := DefaultStoreConfig()

	if config.NotifyChannel != "" {
		t.Errorf("NotifyChannel = %q, want empty (disabled by default)", config.NotifyChannel)
	}
}

func TestBuildReadEventsQuery(t *testing.T) {
	t.Parallel()

	query, args := buildReadEventsQuery("events", store.Cursor{TransactionID: 400, GlobalPosition: 41}, 25)
	normalized := strings.Join(strings.Fields(query), " ")

	for _, want := range []string{
		"SELECT global_position, transaction_id, stream_type",
		"WHERE transaction_id < pg_snapshot_xmin(pg_current_snapshot())",
		"AND (transaction_id, global_position) > ($1::xid8, $2::bigint)",
		"ORDER BY transaction_id ASC, global_position ASC",
		"LIMIT $3",
	} {
		if !strings.Contains(normalized, want) {
			t.Fatalf("query %q missing %q", normalized, want)
		}
	}

	if len(args) != 3 {
		t.Fatalf("len(args) = %d, want 3", len(args))
	}
	if args[0] != "400" {
		t.Fatalf("args[0] = %#v, want %q", args[0], "400")
	}
	if args[1] != int64(41) {
		t.Fatalf("args[1] = %#v, want %d", args[1], int64(41))
	}
	if args[2] != 25 {
		t.Fatalf("args[2] = %#v, want %d", args[2], 25)
	}
}

func TestBuildGetHeadQuery(t *testing.T) {
	t.Parallel()

	query := buildGetHeadQuery("ordering.events")
	normalized := strings.Join(strings.Fields(query), " ")

	for _, want := range []string{
		"SELECT transaction_id, global_position",
		"FROM ordering.events",
		"WHERE transaction_id < pg_snapshot_xmin(pg_current_snapshot())",
		"ORDER BY transaction_id DESC, global_position DESC",
		"LIMIT 1",
	} {
		if !strings.Contains(normalized, want) {
			t.Fatalf("query %q missing %q", normalized, want)
		}
	}
}

func TestReadEvents_NonPositiveLimitReturnsNilWithoutQuery(t *testing.T) {
	t.Parallel()

	s := NewStore(DefaultStoreConfig())
	for _, limit := range []int{0, -1, -100} {
		events, err := s.ReadEvents(t.Context(), nil, store.Cursor{}, limit)
		if err != nil {
			t.Fatalf("ReadEvents(limit=%d) err = %v, want nil", limit, err)
		}
		if events != nil {
			t.Fatalf("ReadEvents(limit=%d) events = %v, want nil", limit, events)
		}
	}
}

func TestBuildPersistedEvent_NormalizesNullStringsAndMetadata(t *testing.T) {
	t.Parallel()

	eventID := uuid.New()
	createdAt := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		traceID   store.NullString
		causation store.NullString
		metadata  []byte
		wantTrace store.NullString
		wantCaus  store.NullString
		wantMeta  []byte
	}{
		{
			name:      "empty valid null strings normalize to invalid",
			traceID:   store.NullString{String: "", Valid: true},
			causation: store.NullString{String: "", Valid: true},
			metadata:  []byte{},
			wantTrace: store.NullString{},
			wantCaus:  store.NullString{},
			wantMeta:  nil,
		},
		{
			name:      "invalid null strings clear stale string value",
			traceID:   store.NullString{String: "stale-trace", Valid: false},
			causation: store.NullString{String: "stale-cause", Valid: false},
			metadata:  nil,
			wantTrace: store.NullString{},
			wantCaus:  store.NullString{},
			wantMeta:  nil,
		},
		{
			name:      "non-empty valid null strings and metadata are preserved",
			traceID:   store.NullString{String: "trace-1", Valid: true},
			causation: store.NullString{String: "cause-1", Valid: true},
			metadata:  []byte(`{"k":"v"}`),
			wantTrace: store.NullString{String: "trace-1", Valid: true},
			wantCaus:  store.NullString{String: "cause-1", Valid: true},
			wantMeta:  []byte(`{"k":"v"}`),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ev := &store.Event{
				StreamType:   "Order",
				StreamID:     "order-1",
				EventID:      eventID,
				EventType:    "OrderCreated",
				EventVersion: 2,
				Payload:      []byte(`{"ok":true}`),
				TraceID:      tt.traceID,
				CausationID:  tt.causation,
				Metadata:     tt.metadata,
				CreatedAt:    createdAt,
			}

			got := buildPersistedEvent(ev, 42, 99, 3)

			if got.GlobalPosition != 42 || got.TransactionID != 99 || got.StreamVersion != 3 {
				t.Fatalf("positions = (%d, %d, %d), want (42, 99, 3)",
					got.GlobalPosition, got.TransactionID, got.StreamVersion)
			}
			if got.StreamType != ev.StreamType || got.StreamID != ev.StreamID ||
				got.EventID != ev.EventID || got.EventType != ev.EventType ||
				got.EventVersion != ev.EventVersion || !bytes.Equal(got.Payload, ev.Payload) ||
				!got.CreatedAt.Equal(ev.CreatedAt) {
				t.Fatalf("unexpected persisted event fields: %+v", got)
			}
			if got.TraceID != tt.wantTrace {
				t.Errorf("TraceID = %+v, want %+v", got.TraceID, tt.wantTrace)
			}
			if got.CausationID != tt.wantCaus {
				t.Errorf("CausationID = %+v, want %+v", got.CausationID, tt.wantCaus)
			}
			if (got.Metadata == nil) != (tt.wantMeta == nil) || !bytes.Equal(got.Metadata, tt.wantMeta) {
				t.Errorf("Metadata = %#v, want %#v", got.Metadata, tt.wantMeta)
			}
		})
	}
}

func TestIsEventIDUniqueViolation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
		{
			name: "non-pg error",
			err:  errors.New("boom"),
			want: false,
		},
		{
			name: "non-unique sqlstate with event_id constraint",
			err:  &pgconn.PgError{Code: "23503", ConstraintName: "events_event_id_key"},
			want: false,
		},
		{
			name: "default events table constraint",
			err:  &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_key"},
			want: true,
		},
		{
			name: "custom event_id_log table event_id constraint",
			err:  &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "event_id_log_event_id_key"},
			want: true,
		},
		{
			name: "quoted hyphenated table constraint",
			err:  &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events-v1_event_id_key"},
			want: true,
		},
		{
			name: "quoted dotted table constraint",
			err:  &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "my.events_event_id_key"},
			want: true,
		},
		{
			name: "postgres-truncated long table constraint",
			err:  &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: strings.Repeat("a", 50) + "_event_id_key"},
			want: true,
		},
		{
			name: "exact event_id_key constraint",
			err:  &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "event_id_key"},
			want: true,
		},
		{
			name: "wrapped pg error",
			err:  fmt.Errorf("insert: %w", &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_key"}),
			want: true,
		},
		{
			name: "event_id_log occ constraint does not match",
			err: &pgconn.PgError{
				Code:           uniqueViolationSQLState,
				ConstraintName: "event_id_log_stream_type_stream_id_stream_version_key",
			},
			want: false,
		},
		{
			name: "default occ constraint does not match",
			err: &pgconn.PgError{
				Code:           uniqueViolationSQLState,
				ConstraintName: "events_stream_type_stream_id_stream_version_key",
			},
			want: false,
		},
		{
			name: "event_id_log primary key constraint does not match",
			err:  &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "event_id_log_pkey"},
			want: false,
		},
		{
			name: "constraint with suffix after event_id_key does not match",
			err:  &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_key_extra"},
			want: false,
		},
		{
			name: "unrelated event_id constraint name does not match",
			err:  &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_other_key"},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := isEventIDUniqueViolation(tt.err); got != tt.want {
				t.Errorf("isEventIDUniqueViolation(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}
