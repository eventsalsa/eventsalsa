// Package main demonstrates core usage patterns of the eventsalsa event store.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/store"
	"eventsalsa.dev/store/migrations"
	"eventsalsa.dev/store/postgres"
)

const (
	// #nosec G101 -- local development example default DSN
	defaultDatabaseURL = "host=localhost port=5432 user=postgres password=postgres dbname=eventsalsa_example sslmode=disable" //nolint:gosec // G101: local development example default DSN
	streamTypeUser     = "User"
	notifyChannelName  = "eventsalsa_events"
	shortStreamID      = "u-1"
)

// UserCreated is a sample event payload.
type UserCreated struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

// UserEmailChanged is a sample event payload.
type UserEmailChanged struct {
	OldEmail string `json:"old_email"`
	NewEmail string `json:"new_email"`
}

type slogStoreLogger struct {
	logger *slog.Logger
}

func (l slogStoreLogger) Debug(ctx context.Context, msg string, keyvals ...any) {
	l.logger.DebugContext(ctx, msg, keyvals...)
}

func (l slogStoreLogger) Info(ctx context.Context, msg string, keyvals ...any) {
	l.logger.InfoContext(ctx, msg, keyvals...)
}

func (l slogStoreLogger) Error(ctx context.Context, msg string, keyvals ...any) {
	l.logger.ErrorContext(ctx, msg, keyvals...)
}

// Summary reports key outcomes from a complete example run.
type Summary struct {
	StreamVersion    int64
	PartialRangeLen  int
	PaginatedEvents  int
	PaginationPages  int
	HeadCursor       store.Cursor
	SawConflictError bool
	SawDuplicateErr  bool
}

func main() {
	if err := runMain(); err != nil {
		log.Fatal(err)
	}
}

func runMain() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	_, err := run(ctx, databaseURL(os.Getenv), os.Stdout)
	return err
}

func databaseURL(getenv func(string) string) string {
	if raw := getenv("DATABASE_URL"); raw != "" {
		return raw
	}
	return defaultDatabaseURL
}

func shortID(id string) string {
	const maxPrefix = 8
	if len(id) <= maxPrefix {
		return id
	}
	return id[:maxPrefix]
}

func run(ctx context.Context, connStr string, out io.Writer) (Summary, error) {
	db, err := pgxpool.New(ctx, connStr)
	if err != nil {
		return Summary{}, fmt.Errorf("connect to database: %w", err)
	}
	defer db.Close()

	if pingErr := db.Ping(ctx); pingErr != nil {
		return Summary{}, fmt.Errorf("ping database: %w", pingErr)
	}

	if bootErr := bootstrapSchema(ctx, db); bootErr != nil {
		return Summary{}, bootErr
	}

	logger := slogStoreLogger{
		logger: slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelInfo})),
	}
	eventStore := postgres.NewStore(postgres.NewStoreConfig(
		postgres.WithEventsTable("events"),
		postgres.WithStreamHeadsTable("stream_heads"),
		postgres.WithNotifyChannel(notifyChannelName),
		postgres.WithLogger(logger),
	))

	userID := uuid.New().String()
	traceID := "trace-" + shortID(uuid.New().String())

	createdRes, err := appendUserCreated(ctx, db, eventStore, userID, traceID, out)
	if err != nil {
		return Summary{}, err
	}

	if conflictErr := demonstrateOptimisticConflict(ctx, db, eventStore, userID, traceID, out); conflictErr != nil {
		return Summary{}, conflictErr
	}

	if dupErr := demonstrateDuplicateEventID(ctx, db, eventStore, userID, createdRes.Events[0].EventID, out); dupErr != nil {
		return Summary{}, dupErr
	}

	updatedVersion, err := appendEmailChanges(ctx, db, eventStore, userID, createdRes.ToVersion(), traceID, out)
	if err != nil {
		return Summary{}, err
	}

	if shortErr := appendShortStream(ctx, db, eventStore, shortStreamID, traceID, out); shortErr != nil {
		return Summary{}, shortErr
	}

	partialLen, err := readStreamRanges(ctx, db, eventStore, userID, out)
	if err != nil {
		return Summary{}, err
	}

	head, totalEvents, pages, err := readGlobalLogWithCursor(ctx, db, eventStore, out)
	if err != nil {
		return Summary{}, err
	}

	return Summary{
		StreamVersion:    updatedVersion,
		PartialRangeLen:  partialLen,
		PaginatedEvents:  totalEvents,
		PaginationPages:  pages,
		HeadCursor:       head,
		SawConflictError: true,
		SawDuplicateErr:  true,
	}, nil
}

func bootstrapSchema(ctx context.Context, db *pgxpool.Pool) error {
	ddl, err := migrations.SQL(&migrations.Config{})
	if err != nil {
		return fmt.Errorf("generate schema DDL: %w", err)
	}
	if _, execErr := db.Exec(ctx, ddl); execErr != nil {
		return fmt.Errorf("bootstrap schema: %w", execErr)
	}
	return nil
}

func appendUserCreated(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *postgres.Store,
	userID string,
	traceID string,
	out io.Writer,
) (store.AppendResult, error) {
	_, _ = fmt.Fprintln(out, "--- 1. Create New Stream (store.NoStream + TraceID/CausationID) ---")

	payload, err := json.Marshal(UserCreated{
		Email: "alice@example.com",
		Name:  "Alice Smith",
	})
	if err != nil {
		return store.AppendResult{}, fmt.Errorf("marshal UserCreated: %w", err)
	}

	events := []store.Event{
		{
			StreamType:   streamTypeUser,
			StreamID:     userID,
			EventID:      uuid.New(),
			EventType:    "UserCreated",
			EventVersion: 1,
			Payload:      payload,
			Metadata:     []byte(`{"source":"basic-example"}`),
			TraceID:      store.NullString{String: traceID, Valid: true},
			CausationID:  store.NullString{String: "cmd-create-user", Valid: true},
			CreatedAt:    time.Now(),
		},
	}

	result, err := appendInTx(ctx, db, eventStore, store.NoStream(), events)
	if err != nil {
		return store.AppendResult{}, fmt.Errorf("append UserCreated: %w", err)
	}

	_, _ = fmt.Fprintf(out, "Appended stream %s at positions %v (version %d)\n",
		shortID(userID), result.GlobalPositions, result.ToVersion())
	return result, nil
}

func demonstrateOptimisticConflict(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *postgres.Store,
	userID string,
	traceID string,
	out io.Writer,
) error {
	_, _ = fmt.Fprintln(out, "\n--- 2. Optimistic Concurrency Conflict (store.ErrOptimisticConcurrency) ---")

	payload, err := json.Marshal(UserEmailChanged{
		OldEmail: "alice@example.com",
		NewEmail: "stale@example.com",
	})
	if err != nil {
		return fmt.Errorf("marshal stale UserEmailChanged: %w", err)
	}

	staleEvent := []store.Event{
		{
			StreamType:   streamTypeUser,
			StreamID:     userID,
			EventID:      uuid.New(),
			EventType:    "UserEmailChanged",
			EventVersion: 1,
			Payload:      payload,
			Metadata:     []byte(`{}`),
			TraceID:      store.NullString{String: traceID, Valid: true},
			CausationID:  store.NullString{String: "cmd-stale-write", Valid: true},
			CreatedAt:    time.Now(),
		},
	}

	_, err = appendInTx(ctx, db, eventStore, store.NoStream(), staleEvent)
	if !errors.Is(err, store.ErrOptimisticConcurrency) {
		return fmt.Errorf("expected store.ErrOptimisticConcurrency, got: %w", err)
	}

	_, _ = fmt.Fprintf(out, "Detected expected conflict: %v\n", err)
	return nil
}

func demonstrateDuplicateEventID(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *postgres.Store,
	userID string,
	existingEventID uuid.UUID,
	out io.Writer,
) error {
	_, _ = fmt.Fprintln(out, "\n--- 3. Duplicate Event ID Detection (store.ErrDuplicateEventID) ---")

	payload, err := json.Marshal(UserEmailChanged{
		OldEmail: "alice@example.com",
		NewEmail: "duplicate@example.com",
	})
	if err != nil {
		return fmt.Errorf("marshal duplicate UserEmailChanged: %w", err)
	}

	dupEvent := []store.Event{
		{
			StreamType:   streamTypeUser,
			StreamID:     userID,
			EventID:      existingEventID,
			EventType:    "UserEmailChanged",
			EventVersion: 1,
			Payload:      payload,
			Metadata:     []byte(`{}`),
			CreatedAt:    time.Now(),
		},
	}

	_, err = appendInTx(ctx, db, eventStore, store.Exact(1), dupEvent)
	if !errors.Is(err, store.ErrDuplicateEventID) {
		return fmt.Errorf("expected store.ErrDuplicateEventID, got: %w", err)
	}

	_, _ = fmt.Fprintf(out, "Detected expected duplicate event ID: %v\n", err)
	return nil
}

func appendEmailChanges(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *postgres.Store,
	userID string,
	prevVersion int64,
	traceID string,
	out io.Writer,
) (int64, error) {
	_, _ = fmt.Fprintln(out, "\n--- 4. Append Batch with store.Exact(prevVersion) ---")

	changes := []UserEmailChanged{
		{OldEmail: "alice@example.com", NewEmail: "alice.smith@example.com"},
		{OldEmail: "alice.smith@example.com", NewEmail: "a.smith@example.com"},
		{OldEmail: "a.smith@example.com", NewEmail: "asmith@example.com"},
	}

	events := make([]store.Event, 0, len(changes))
	for i, change := range changes {
		payload, err := json.Marshal(change)
		if err != nil {
			return 0, fmt.Errorf("marshal UserEmailChanged[%d]: %w", i, err)
		}
		events = append(events, store.Event{
			StreamType:   streamTypeUser,
			StreamID:     userID,
			EventID:      uuid.New(),
			EventType:    "UserEmailChanged",
			EventVersion: 1,
			Payload:      payload,
			Metadata:     []byte(`{}`),
			TraceID:      store.NullString{String: traceID, Valid: true},
			CausationID:  store.NullString{String: fmt.Sprintf("cmd-email-change-%d", i+1), Valid: true},
			CreatedAt:    time.Now(),
		})
	}

	result, err := appendInTx(ctx, db, eventStore, store.Exact(prevVersion), events)
	if err != nil {
		return 0, fmt.Errorf("append email changes: %w", err)
	}

	_, _ = fmt.Fprintf(out, "Appended %d events. Version: %d -> %d\n", len(events), prevVersion, result.ToVersion())
	return result.ToVersion(), nil
}

func appendShortStream(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *postgres.Store,
	streamID string,
	traceID string,
	out io.Writer,
) error {
	_, _ = fmt.Fprintln(out, "\n--- 5. Short Stream ID Safety ---")

	payload, err := json.Marshal(UserCreated{
		Email: "short@example.com",
		Name:  "Short ID User",
	})
	if err != nil {
		return fmt.Errorf("marshal short-stream UserCreated: %w", err)
	}

	event := []store.Event{
		{
			StreamType:   streamTypeUser,
			StreamID:     streamID,
			EventID:      uuid.New(),
			EventType:    "UserCreated",
			EventVersion: 1,
			Payload:      payload,
			Metadata:     []byte(`{}`),
			TraceID:      store.NullString{String: traceID, Valid: true},
			CausationID:  store.NullString{String: "cmd-create-short-stream", Valid: true},
			CreatedAt:    time.Now(),
		},
	}

	result, err := appendInTx(ctx, db, eventStore, store.Any(), event)
	if err != nil {
		return fmt.Errorf("append short stream: %w", err)
	}

	_, _ = fmt.Fprintf(out, "Appended short stream %q at version %d\n", shortID(streamID), result.ToVersion())
	return nil
}

func readStreamRanges(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *postgres.Store,
	userID string,
	out io.Writer,
) (int, error) {
	_, _ = fmt.Fprintln(out, "\n--- 6. Full and Partial ReadStream Ranges ---")

	tx, err := db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin read stream transaction: %w", err)
	}
	defer func() {
		//nolint:errcheck // Rollback error ignored: expected to fail if commit succeeds
		_ = tx.Rollback(ctx)
	}()

	fullStream, err := eventStore.ReadStream(ctx, tx, streamTypeUser, userID, nil, nil)
	if err != nil {
		return 0, fmt.Errorf("read full stream: %w", err)
	}

	from := int64(2)
	to := int64(3)
	partialStream, err := eventStore.ReadStream(ctx, tx, streamTypeUser, userID, &from, &to)
	if err != nil {
		return 0, fmt.Errorf("read partial stream: %w", err)
	}

	tailStream, err := eventStore.ReadStream(ctx, tx, streamTypeUser, userID, &from, nil)
	if err != nil {
		return 0, fmt.Errorf("read stream from version 2: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit read stream transaction: %w", err)
	}

	_, _ = fmt.Fprintf(out, "Full stream: %d events (version %d)\n", fullStream.Len(), fullStream.Version())
	_, _ = fmt.Fprintf(out, "Partial range [v2..v3]: %d events\n", partialStream.Len())
	_, _ = fmt.Fprintf(out, "Open-ended range [v2..]: %d events\n", tailStream.Len())
	for i := range partialStream.Events {
		event := &partialStream.Events[i]
		_, _ = fmt.Fprintf(out, "  v%d %s pos=%d trace=%q cause=%q\n",
			event.StreamVersion, event.EventType, event.GlobalPosition,
			event.TraceID.String, event.CausationID.String)
	}
	return partialStream.Len(), nil
}

func readGlobalLogWithCursor(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *postgres.Store,
	out io.Writer,
) (head store.Cursor, total, pages int, err error) {
	_, _ = fmt.Fprintln(out, "\n--- 7. GetHead and Composite store.Cursor Pagination ---")

	headTx, err := db.Begin(ctx)
	if err != nil {
		return store.Cursor{}, 0, 0, fmt.Errorf("begin head transaction: %w", err)
	}
	defer func() {
		//nolint:errcheck // Rollback error ignored: expected to fail if commit succeeds
		_ = headTx.Rollback(ctx)
	}()

	head, err = eventStore.GetHead(ctx, headTx)
	if err != nil {
		return store.Cursor{}, 0, 0, fmt.Errorf("get head: %w", err)
	}
	if commitErr := headTx.Commit(ctx); commitErr != nil {
		return store.Cursor{}, 0, 0, fmt.Errorf("commit head transaction: %w", commitErr)
	}

	_, _ = fmt.Fprintf(out, "Visible head cursor: tx=%d pos=%d\n", head.TransactionID, head.GlobalPosition)

	const pageSize = 2
	cursor := store.Cursor{}
	for {
		tx, beginErr := db.Begin(ctx)
		if beginErr != nil {
			return store.Cursor{}, 0, 0, fmt.Errorf("begin page transaction: %w", beginErr)
		}

		batch, readErr := eventStore.ReadEvents(ctx, tx, cursor, pageSize)
		if readErr != nil {
			//nolint:errcheck // Rollback error ignored on read failure
			_ = tx.Rollback(ctx)
			return store.Cursor{}, 0, 0, fmt.Errorf("read events page: %w", readErr)
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return store.Cursor{}, 0, 0, fmt.Errorf("commit page transaction: %w", commitErr)
		}
		if len(batch) == 0 {
			break
		}

		pages++
		_, _ = fmt.Fprintf(out, "Page %d (%d events):\n", pages, len(batch))
		for i := range batch {
			ev := &batch[i]
			_, _ = fmt.Fprintf(out, "  tx=%d pos=%d %s/%s.%s (v%d)\n",
				ev.TransactionID, ev.GlobalPosition, ev.StreamType, shortID(ev.StreamID), ev.EventType, ev.StreamVersion)
		}

		last := batch[len(batch)-1]
		cursor = store.Cursor{
			TransactionID:  last.TransactionID,
			GlobalPosition: last.GlobalPosition,
		}
		total += len(batch)
	}

	return head, total, pages, nil
}

func appendInTx(
	ctx context.Context,
	db *pgxpool.Pool,
	eventStore *postgres.Store,
	expected store.ExpectedVersion,
	events []store.Event,
) (store.AppendResult, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return store.AppendResult{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() {
		//nolint:errcheck // Rollback error ignored: expected to fail if commit succeeds
		_ = tx.Rollback(ctx)
	}()

	result, err := eventStore.Append(ctx, tx, expected, events)
	if err != nil {
		return store.AppendResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return store.AppendResult{}, fmt.Errorf("commit transaction: %w", err)
	}
	return result, nil
}
