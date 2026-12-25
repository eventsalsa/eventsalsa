package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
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

type stubReadEventsTx struct {
	pgx.Tx
	queryCalled bool
	lastArgs    []any
	rows        pgx.Rows
	queryErr    error
}

func (t *stubReadEventsTx) Query(_ context.Context, _ string, args ...any) (pgx.Rows, error) {
	t.queryCalled = true
	t.lastArgs = args
	if t.queryErr != nil {
		return nil, t.queryErr
	}
	return t.rows, nil
}

type stubEventRows struct {
	pgx.Rows
	events []store.PersistedEvent
	idx    int
	closed bool
}

func (r *stubEventRows) Next() bool {
	if r.idx >= len(r.events) {
		return false
	}
	r.idx++
	return true
}

func assignScan[T any](dest any, val T) error {
	ptr, ok := dest.(*T)
	if !ok {
		return fmt.Errorf("scan dest has type %T, want *%T", dest, val)
	}
	*ptr = val
	return nil
}

func (r *stubEventRows) Scan(dest ...any) error {
	e := r.events[r.idx-1]
	values := []error{
		assignScan(dest[0], e.GlobalPosition),
		assignScan(dest[1], e.TransactionID),
		assignScan(dest[2], e.StreamType),
		assignScan(dest[3], e.StreamID),
		assignScan(dest[4], e.StreamVersion),
		assignScan(dest[5], e.EventID),
		assignScan(dest[6], e.EventType),
		assignScan(dest[7], e.EventVersion),
		assignScan(dest[8], e.Payload),
		assignScan(dest[9], e.TraceID),
		assignScan(dest[10], e.CausationID),
		assignScan(dest[11], e.Metadata),
		assignScan(dest[12], e.CreatedAt),
	}
	return errors.Join(values...)
}

func (r *stubEventRows) Err() error { return nil }
func (r *stubEventRows) Close()     { r.closed = true }

func TestReadEvents_NonPositiveLimitReturnsError(t *testing.T) {
	t.Parallel()

	s := NewStore(DefaultStoreConfig())
	for _, limit := range []int{0, -1, -100} {
		tx := &stubReadEventsTx{}
		events, err := s.ReadEvents(t.Context(), tx, store.Cursor{}, limit)
		if err == nil {
			t.Fatalf("ReadEvents(limit=%d) err = nil, want non-nil error", limit)
		}
		wantMsg := fmt.Sprintf("read events limit must be > 0, got %d", limit)
		if !strings.Contains(err.Error(), wantMsg) {
			t.Fatalf("ReadEvents(limit=%d) err = %q, want substring %q", limit, err.Error(), wantMsg)
		}
		if events != nil {
			t.Fatalf("ReadEvents(limit=%d) events = %v, want nil", limit, events)
		}
		if tx.queryCalled {
			t.Fatalf("ReadEvents(limit=%d) unexpectedly queried database", limit)
		}
	}
}

func TestReadEvents_PositiveLimitQueriesAndReturnsEvents(t *testing.T) {
	t.Parallel()

	want := store.PersistedEvent{
		GlobalPosition: 7,
		TransactionID:  42,
		StreamType:     "Order",
		StreamID:       "order-1",
		StreamVersion:  1,
		EventID:        uuid.New(),
		EventType:      "OrderCreated",
		EventVersion:   1,
		Payload:        []byte(`{"ok":true}`),
		Metadata:       []byte(`{}`),
		CreatedAt:      time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
	}
	rows := &stubEventRows{events: []store.PersistedEvent{want}}
	tx := &stubReadEventsTx{rows: rows}
	s := NewStore(DefaultStoreConfig())

	got, err := s.ReadEvents(t.Context(), tx, store.Cursor{TransactionID: 10, GlobalPosition: 3}, 1)
	if err != nil {
		t.Fatalf("ReadEvents(limit=1) unexpected error: %v", err)
	}
	if !tx.queryCalled {
		t.Fatal("ReadEvents(limit=1) did not query database")
	}
	if !rows.closed {
		t.Fatal("ReadEvents(limit=1) did not close rows")
	}
	if len(tx.lastArgs) != 3 || tx.lastArgs[2] != 1 {
		t.Fatalf("query args = %#v, want limit 1 as args[2]", tx.lastArgs)
	}
	if len(got) != 1 || got[0].GlobalPosition != want.GlobalPosition || got[0].TransactionID != want.TransactionID || got[0].EventID != want.EventID {
		t.Fatalf("ReadEvents(limit=1) = %+v, want [%+v]", got, want)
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
			name:      "empty valid null strings are preserved",
			traceID:   store.NullString{String: "", Valid: true},
			causation: store.NullString{String: "", Valid: true},
			metadata:  []byte{},
			wantTrace: store.NullString{String: "", Valid: true},
			wantCaus:  store.NullString{String: "", Valid: true},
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

type forbidDBTx struct {
	pgx.Tx
	called bool
}

func (t *forbidDBTx) Exec(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
	t.called = true
	return pgconn.CommandTag{}, errors.New("unexpected Exec call")
}

func (t *forbidDBTx) QueryRow(_ context.Context, _ string, _ ...any) pgx.Row {
	t.called = true
	return nil
}

func TestAppend_RejectsEmptyValidTraceAndCausationID(t *testing.T) {
	t.Parallel()

	es := NewStore(DefaultStoreConfig())
	ctx := context.Background()

	tests := []struct {
		name      string
		traceID   store.NullString
		causation store.NullString
		wantErr   error
	}{
		{
			name:    "empty valid trace_id",
			traceID: store.NullString{String: "", Valid: true},
			wantErr: store.ErrEmptyTraceID,
		},
		{
			name:    "whitespace-only valid trace_id",
			traceID: store.NullString{String: " \t\n ", Valid: true},
			wantErr: store.ErrEmptyTraceID,
		},
		{
			name:      "empty valid causation_id",
			causation: store.NullString{String: "", Valid: true},
			wantErr:   store.ErrEmptyCausationID,
		},
		{
			name:      "whitespace-only valid causation_id",
			causation: store.NullString{String: "  \t  ", Valid: true},
			wantErr:   store.ErrEmptyCausationID,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tx := &forbidDBTx{}
			ev := store.Event{
				StreamType:   "Order",
				StreamID:     "order-1",
				EventID:      uuid.New(),
				EventType:    "OrderCreated",
				EventVersion: 1,
				Payload:      []byte(`{}`),
				TraceID:      tt.traceID,
				CausationID:  tt.causation,
				CreatedAt:    time.Now().UTC(),
			}

			_, err := es.Append(ctx, tx, store.NoStream(), []store.Event{ev})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Append() error = %v, want %v", err, tt.wantErr)
			}
			if tx.called {
				t.Fatal("Append() touched database before rejecting invalid metadata")
			}
		})
	}
}

func TestIsEventIDUniqueViolation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		eventsTable string
		nilStore    bool
		err         error
		want        bool
	}{
		{
			name:     "nil store fails closed",
			nilStore: true,
			err:      &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_key"},
			want:     false,
		},
		{
			name:        "nil error",
			eventsTable: "events",
			err:         nil,
			want:        false,
		},
		{
			name:        "non-pg error",
			eventsTable: "events",
			err:         errors.New("boom"),
			want:        false,
		},
		{
			name:        "non-unique sqlstate with event_id constraint",
			eventsTable: "events",
			err:         &pgconn.PgError{Code: "23503", ConstraintName: "events_event_id_key"},
			want:        false,
		},
		{
			name:        "default events table constraint",
			eventsTable: "events",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_key"},
			want:        true,
		},
		{
			name:        "schema-qualified events table constraint",
			eventsTable: "ordering.events",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_key"},
			want:        true,
		},
		{
			name:        "uppercase unquoted events table folds to lowercase",
			eventsTable: "PUBLIC.EVENTS",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_key"},
			want:        true,
		},
		{
			name:        "custom event_id_log table event_id constraint",
			eventsTable: "event_id_log",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "event_id_log_event_id_key"},
			want:        true,
		},
		{
			name:        "quoted hyphenated table constraint",
			eventsTable: `"events-v1"`,
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events-v1_event_id_key"},
			want:        true,
		},
		{
			name:        "quoted dotted table constraint",
			eventsTable: `"my.events"`,
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "my.events_event_id_key"},
			want:        true,
		},
		{
			name:        "quoted escaped double quote table constraint",
			eventsTable: `public."ev""ents"`,
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: `ev"ents_event_id_key`},
			want:        true,
		},
		{
			name:        "quoted mixed case table matches exact case",
			eventsTable: `"MyEvents"`,
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "MyEvents_event_id_key"},
			want:        true,
		},
		{
			name:        "quoted mixed case table rejects lowercased constraint",
			eventsTable: `"MyEvents"`,
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "myevents_event_id_key"},
			want:        false,
		},
		{
			name:        "postgres-truncated long table constraint",
			eventsTable: strings.Repeat("a", 60),
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: strings.Repeat("a", 50) + "_event_id_key"},
			want:        true,
		},
		{
			name:        "postgres-truncated multibyte utf8 table constraint",
			eventsTable: strings.Repeat("a", 49) + "é",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: strings.Repeat("a", 49) + "_event_id_key"},
			want:        true,
		},
		{
			name:        "wrapped pg error",
			eventsTable: "events",
			err:         fmt.Errorf("insert: %w", &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_key"}),
			want:        true,
		},
		{
			name:        "bare event_id_key constraint does not match",
			eventsTable: "events",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "event_id_key"},
			want:        false,
		},
		{
			name:        "cross-table suffix match does not match",
			eventsTable: "events",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "other_events_event_id_key"},
			want:        false,
		},
		{
			name:        "different table event_id constraint does not match",
			eventsTable: "events",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "orders_event_id_key"},
			want:        false,
		},
		{
			name:        "other column suffix match does not match",
			eventsTable: "events",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_other_event_id_key"},
			want:        false,
		},
		{
			name:        "empty EventsTable fails closed",
			eventsTable: "",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_key"},
			want:        false,
		},
		{
			name:        "unparseable EventsTable fails closed",
			eventsTable: `public."events`,
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_key"},
			want:        false,
		},
		{
			name:        "too many segments EventsTable fails closed",
			eventsTable: "a.b.c",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "c_event_id_key"},
			want:        false,
		},
		{
			name:        "event_id_log occ constraint does not match",
			eventsTable: "event_id_log",
			err: &pgconn.PgError{
				Code:           uniqueViolationSQLState,
				ConstraintName: "event_id_log_stream_type_stream_id_stream_version_key",
			},
			want: false,
		},
		{
			name:        "default occ constraint does not match",
			eventsTable: "events",
			err: &pgconn.PgError{
				Code:           uniqueViolationSQLState,
				ConstraintName: "events_stream_type_stream_id_stream_version_key",
			},
			want: false,
		},
		{
			name:        "event_id_log primary key constraint does not match",
			eventsTable: "event_id_log",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "event_id_log_pkey"},
			want:        false,
		},
		{
			name:        "constraint with suffix after event_id_key does not match",
			eventsTable: "events",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_key_extra"},
			want:        false,
		},
		{
			name:        "unrelated event_id constraint name does not match",
			eventsTable: "events",
			err:         &pgconn.PgError{Code: uniqueViolationSQLState, ConstraintName: "events_event_id_other_key"},
			want:        false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var s *Store
			if !tt.nilStore {
				s = NewStore(&StoreConfig{EventsTable: tt.eventsTable})
			}
			if got := s.isEventIDUniqueViolation(tt.err); got != tt.want {
				t.Errorf("isEventIDUniqueViolation(%q, %v) = %v, want %v", tt.eventsTable, tt.err, got, tt.want)
			}
		})
	}
}
