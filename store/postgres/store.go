// Package postgres provides a PostgreSQL implementation for the event store.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"eventsalsa.dev/store"
)

// StoreConfig contains configuration for the PostgreSQL event store.
// Configuration is immutable after construction.
type StoreConfig struct {
	// Logger is an optional logger for observability.
	// If nil, logging is disabled (zero overhead).
	Logger store.Logger

	// EventsTable is the name of the events table
	EventsTable string

	// StreamHeadsTable is the name of the stream version tracking table
	StreamHeadsTable string

	// NotifyChannel is the Postgres NOTIFY channel name for event append notifications.
	// When set, Append() executes pg_notify within the same transaction, so the
	// notification fires only when the transaction commits.
	// Leave empty to disable notifications.
	NotifyChannel string
}

// DefaultStoreConfig returns the default configuration.
func DefaultStoreConfig() *StoreConfig {
	return &StoreConfig{
		EventsTable:      "events",
		StreamHeadsTable: "stream_heads",
		Logger:           nil, // No logging by default
	}
}

// StoreOption is a functional option for configuring a Store.
type StoreOption func(*StoreConfig)

// WithLogger sets a logger for the store.
func WithLogger(logger store.Logger) StoreOption {
	return func(c *StoreConfig) {
		c.Logger = logger
	}
}

// WithEventsTable sets a custom events table name.
func WithEventsTable(tableName string) StoreOption {
	return func(c *StoreConfig) {
		c.EventsTable = tableName
	}
}

// WithStreamHeadsTable sets a custom stream heads table name.
func WithStreamHeadsTable(tableName string) StoreOption {
	return func(c *StoreConfig) {
		c.StreamHeadsTable = tableName
	}
}

// WithNotifyChannel sets the Postgres NOTIFY channel for event append notifications.
// When configured, each Append() call issues pg_notify within the same transaction,
// so the notification fires only when the transaction commits.
func WithNotifyChannel(channel string) StoreOption {
	return func(c *StoreConfig) {
		c.NotifyChannel = channel
	}
}

// NewStoreConfig creates a new store configuration with functional options.
// It starts with the default configuration and applies the given options.
//
// Example:
//
//	config := postgres.NewStoreConfig(
//	    postgres.WithLogger(myLogger),
//	    postgres.WithEventsTable("custom_events"),
//	)
func NewStoreConfig(opts ...StoreOption) *StoreConfig {
	config := DefaultStoreConfig()
	for _, opt := range opts {
		opt(config)
	}
	return config
}

// Store is a PostgreSQL-backed event store implementation.
type Store struct {
	config StoreConfig
}

// NewStore creates a new PostgreSQL event store with the given configuration.
func NewStore(config *StoreConfig) *Store {
	return &Store{
		config: *config,
	}
}

// Append implements store.EventStore.
// It atomically reserves stream versions using the stream_heads table before inserting events.
// The expectedVersion parameter controls optimistic concurrency validation directly in SQL:
// - NoStream() / Exact(0): attempts to insert the initial stream head row; fails if already present
// - Exact(N): conditionally updates the stream head matching expected version; fails if mismatch
// - Any(): atomically increments or creates the stream head returning the reserved version range
//
// Returns store.ErrOptimisticConcurrency if expectedVersion validation fails.
// Returns store.ErrDuplicateEventID if an append attempts to reuse an existing event_id.
// Returns store.ErrNoEvents if events slice is empty.
func (s *Store) Append(ctx context.Context, tx pgx.Tx, expectedVersion store.ExpectedVersion, events []store.Event) (store.AppendResult, error) {
	if len(events) == 0 {
		return store.AppendResult{}, store.ErrNoEvents
	}

	if s.config.Logger != nil {
		s.config.Logger.Debug(ctx, "append starting",
			"event_count", len(events),
			"expected_version", expectedVersion.String())
	}

	if err := validateHomogeneousStream(events); err != nil {
		return store.AppendResult{}, err
	}

	if err := validateEventMetadata(events); err != nil {
		return store.AppendResult{}, err
	}

	firstEvent := events[0]

	// Reserve stream version range atomically on stream_heads table
	vRange, err := s.reserveStreamVersion(ctx, tx, firstEvent.StreamType, firstEvent.StreamID, expectedVersion, len(events))
	if err != nil {
		return store.AppendResult{}, err
	}

	if s.config.Logger != nil {
		s.config.Logger.Debug(ctx, "version range reserved",
			"stream_type", firstEvent.StreamType,
			"stream_id", firstEvent.StreamID,
			"first_version", vRange.firstVersion,
			"final_version", vRange.finalVersion)
	}

	// Insert events with auto-assigned versions and collect global positions and persisted events
	globalPositions := make([]int64, len(events))
	persistedEvents := make([]store.PersistedEvent, len(events))
	//nolint:gosec // G201: table name from trusted config, not user input
	insertQuery := fmt.Sprintf(`
		INSERT INTO %s (
			stream_type, stream_id, stream_version,
			event_id, event_type, event_version,
			payload, trace_id, causation_id,
			metadata, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING global_position, transaction_id
	`, s.config.EventsTable)

	for i := range events {
		event := &events[i]
		streamVersion := vRange.firstVersion + int64(i)

		// Convert metadata []byte to string or nil to ensure compatibility with
		// pgx's simple protocol mode (useful for pg_bouncer transaction mode).
		var metadata any
		if len(event.Metadata) > 0 {
			metadata = string(event.Metadata)
		}

		var globalPos int64
		var txID uint64
		err = tx.QueryRow(ctx, insertQuery,
			event.StreamType,
			event.StreamID,
			streamVersion,
			pgtype.UUID{Bytes: event.EventID, Valid: true},
			event.EventType,
			event.EventVersion,
			event.Payload,
			event.TraceID,
			event.CausationID,
			metadata,
			event.CreatedAt,
		).Scan(&globalPos, &txID)

		if err != nil {
			return store.AppendResult{}, s.classifyInsertError(ctx, event, streamVersion, i, err)
		}
		globalPositions[i] = globalPos
		persistedEvents[i] = buildPersistedEvent(event, globalPos, txID, streamVersion)
	}

	// Send transactional NOTIFY — fires only when the caller commits the TX
	if err := s.sendNotification(ctx, tx, globalPositions[len(globalPositions)-1]); err != nil {
		return store.AppendResult{}, err
	}

	if s.config.Logger != nil {
		s.config.Logger.Info(ctx, "events appended",
			"stream_type", firstEvent.StreamType,
			"stream_id", firstEvent.StreamID,
			"event_count", len(events),
			"version_range", fmt.Sprintf("%d-%d", vRange.firstVersion, vRange.finalVersion),
			"positions", globalPositions)
	}

	return store.AppendResult{
		Events:          persistedEvents,
		GlobalPositions: globalPositions,
	}, nil
}

func (s *Store) classifyInsertError(
	ctx context.Context,
	event *store.Event,
	streamVersion int64,
	idx int,
	err error,
) error {
	if s.isEventIDUniqueViolation(err) {
		if s.config.Logger != nil {
			s.config.Logger.Error(ctx, "duplicate event id conflict",
				"stream_type", event.StreamType,
				"stream_id", event.StreamID,
				"event_id", event.EventID)
		}
		return store.ErrDuplicateEventID
	}
	if IsUniqueViolation(err) {
		if s.config.Logger != nil {
			s.config.Logger.Error(ctx, "optimistic concurrency conflict",
				"stream_type", event.StreamType,
				"stream_id", event.StreamID,
				"stream_version", streamVersion)
		}
		return store.ErrOptimisticConcurrency
	}
	return fmt.Errorf("failed to insert event %d: %w", idx, err)
}

func normalizeNullString(ns store.NullString) store.NullString {
	if !ns.Valid {
		return store.NullString{}
	}
	return ns
}

func buildPersistedEvent(
	event *store.Event,
	globalPos int64,
	txID uint64,
	streamVersion int64,
) store.PersistedEvent {
	var storedMeta []byte
	if len(event.Metadata) > 0 {
		storedMeta = event.Metadata
	}

	return store.PersistedEvent{
		GlobalPosition: globalPos,
		TransactionID:  txID,
		StreamType:     event.StreamType,
		StreamID:       event.StreamID,
		StreamVersion:  streamVersion,
		EventID:        event.EventID,
		EventType:      event.EventType,
		EventVersion:   event.EventVersion,
		Payload:        event.Payload,
		TraceID:        normalizeNullString(event.TraceID),
		CausationID:    normalizeNullString(event.CausationID),
		Metadata:       storedMeta,
		CreatedAt:      event.CreatedAt,
	}
}

type versionRange struct {
	firstVersion int64
	finalVersion int64
}

func (s *Store) reserveStreamVersion(
	ctx context.Context,
	tx pgx.Tx,
	streamType, streamID string,
	expectedVersion store.ExpectedVersion,
	count int,
) (versionRange, error) {
	numEvents := int64(count)

	if expectedVersion.IsNoStream() || (expectedVersion.IsExact() && expectedVersion.Value() == 0) {
		//nolint:gosec // G201: table name from trusted config, not user input
		query := fmt.Sprintf(`
			INSERT INTO %s (stream_type, stream_id, stream_version, updated_at)
			VALUES ($1, $2, $3, NOW())
			ON CONFLICT (stream_type, stream_id) DO NOTHING
		`, s.config.StreamHeadsTable)

		tag, err := tx.Exec(ctx, query, streamType, streamID, numEvents)
		if err != nil {
			return versionRange{}, fmt.Errorf("failed to insert stream head: %w", err)
		}
		if tag.RowsAffected() == 0 {
			if s.config.Logger != nil {
				s.config.Logger.Error(ctx, "expected version validation failed: stream already exists",
					"stream_type", streamType,
					"stream_id", streamID,
					"expected_version", expectedVersion.String())
			}
			return versionRange{}, store.ErrOptimisticConcurrency
		}

		return versionRange{
			firstVersion: 1,
			finalVersion: numEvents,
		}, nil
	}

	if expectedVersion.IsExact() {
		expected := expectedVersion.Value()
		//nolint:gosec // G201: table name from trusted config, not user input
		query := fmt.Sprintf(`
			UPDATE %s
			SET stream_version = stream_version + $3, updated_at = NOW()
			WHERE stream_type = $1 AND stream_id = $2 AND stream_version = $4
		`, s.config.StreamHeadsTable)

		tag, err := tx.Exec(ctx, query, streamType, streamID, numEvents, expected)
		if err != nil {
			return versionRange{}, fmt.Errorf("failed to update stream head: %w", err)
		}

		if tag.RowsAffected() == 0 {
			if s.config.Logger != nil {
				s.config.Logger.Error(ctx, "expected version validation failed: version mismatch or stream does not exist",
					"stream_type", streamType,
					"stream_id", streamID,
					"expected_version", expectedVersion.String())
			}
			return versionRange{}, store.ErrOptimisticConcurrency
		}

		return versionRange{
			firstVersion: expected + 1,
			finalVersion: expected + numEvents,
		}, nil
	}

	// Any() expected version - atomic UPSERT with increment
	//nolint:gosec // G201: table name from trusted config, not user input
	query := fmt.Sprintf(`
		INSERT INTO %s (stream_type, stream_id, stream_version, updated_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (stream_type, stream_id)
		DO UPDATE SET 
			stream_version = %s.stream_version + EXCLUDED.stream_version,
			updated_at = NOW()
		RETURNING stream_version
	`, s.config.StreamHeadsTable, s.config.StreamHeadsTable)

	var finalVersion int64
	err := tx.QueryRow(ctx, query, streamType, streamID, numEvents).Scan(&finalVersion)
	if err != nil {
		return versionRange{}, fmt.Errorf("failed to reserve stream version range: %w", err)
	}

	return versionRange{
		firstVersion: finalVersion - numEvents + 1,
		finalVersion: finalVersion,
	}, nil
}

func validateHomogeneousStream(events []store.Event) error {
	first := events[0]
	for i := range events {
		e := &events[i]
		if e.StreamType != first.StreamType {
			return fmt.Errorf("event %d: stream type mismatch", i)
		}
		if e.StreamID != first.StreamID {
			return fmt.Errorf("event %d: stream ID mismatch", i)
		}
	}
	return nil
}

func validateEventMetadata(events []store.Event) error {
	for i := range events {
		e := &events[i]
		if e.TraceID.Valid && strings.TrimSpace(e.TraceID.String) == "" {
			return fmt.Errorf("event %d: %w", i, store.ErrEmptyTraceID)
		}
		if e.CausationID.Valid && strings.TrimSpace(e.CausationID.String) == "" {
			return fmt.Errorf("event %d: %w", i, store.ErrEmptyCausationID)
		}
	}
	return nil
}

func (s *Store) sendNotification(ctx context.Context, tx pgx.Tx, lastPos int64) error {
	if s.config.NotifyChannel == "" {
		return nil
	}
	_, err := tx.Exec(ctx, "SELECT pg_notify($1, $2)", s.config.NotifyChannel, fmt.Sprintf("%d", lastPos))
	if err != nil {
		return fmt.Errorf("failed to send notify: %w", err)
	}
	return nil
}

const (
	uniqueViolationSQLState = "23505"
	eventIDConstraintSuffix = "_event_id_key"
	maxPGIdentifierBytes    = 63
)

// IsUniqueViolation checks if an error is a PostgreSQL unique constraint violation.
// This is exported for testing purposes.
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == uniqueViolationSQLState
	}
	return false
}

func (s *Store) isEventIDUniqueViolation(err error) bool {
	if s == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != uniqueViolationSQLState {
		return false
	}
	constraintName, err := expectedEventIDConstraintName(s.config.EventsTable)
	if err != nil {
		return false
	}
	return pgErr.ConstraintName == constraintName
}

func expectedEventIDConstraintName(eventsTable string) (string, error) {
	if strings.TrimSpace(eventsTable) == "" {
		return "", fmt.Errorf("events table must not be empty")
	}
	parts, err := splitQualifiedTableIdent(eventsTable)
	if err != nil {
		return "", err
	}
	if len(parts) > 2 {
		return "", fmt.Errorf("invalid table identifier %q: expected [schema.]table", eventsTable)
	}
	var tablePart string
	if len(parts) == 1 {
		tablePart = parts[0]
	} else {
		if _, sErr := unquotePGIdent(parts[0]); sErr != nil {
			return "", fmt.Errorf("invalid schema identifier in %q: %w", eventsTable, sErr)
		}
		tablePart = parts[1]
	}
	tableName, err := unquotePGIdent(tablePart)
	if err != nil {
		return "", fmt.Errorf("invalid table identifier in %q: %w", eventsTable, err)
	}
	return truncateUTF8(tableName, maxPGIdentifierBytes-len(eventIDConstraintSuffix)) + eventIDConstraintSuffix, nil
}

func splitQualifiedTableIdent(raw string) ([]string, error) {
	var parts []string
	var cur strings.Builder
	inQuotes := false

	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if inQuotes {
			cur.WriteByte(ch)
			if ch == '"' {
				if i+1 < len(raw) && raw[i+1] == '"' {
					cur.WriteByte(raw[i+1])
					i++
				} else {
					inQuotes = false
				}
			}
			continue
		}

		switch ch {
		case '"':
			inQuotes = true
			cur.WriteByte(ch)
		case '.':
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(ch)
		}
	}

	if inQuotes {
		return nil, fmt.Errorf("invalid table identifier %q: unterminated double quote", raw)
	}
	parts = append(parts, strings.TrimSpace(cur.String()))
	return parts, nil
}

func unquotePGIdent(ident string) (string, error) {
	if ident == "" {
		return "", fmt.Errorf("empty identifier")
	}
	if ident[0] != '"' {
		if strings.ContainsRune(ident, '"') {
			return "", fmt.Errorf("unexpected quote in unquoted identifier %q", ident)
		}
		return foldASCII(ident), nil
	}
	if len(ident) < 2 || ident[len(ident)-1] != '"' {
		return "", fmt.Errorf("unterminated quoted identifier %q", ident)
	}

	var sb strings.Builder
	for i := 1; i < len(ident)-1; i++ {
		if ident[i] == '"' {
			if i+1 >= len(ident)-1 || ident[i+1] != '"' {
				return "", fmt.Errorf("unescaped quote in identifier %q", ident)
			}
			sb.WriteByte('"')
			i++
			continue
		}
		sb.WriteByte(ident[i])
	}
	if sb.Len() == 0 {
		return "", fmt.Errorf("empty quoted identifier")
	}
	return sb.String(), nil
}

func foldASCII(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		sb.WriteByte(b)
	}
	return sb.String()
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for n < len(s) {
		_, size := utf8.DecodeRuneInString(s[n:])
		if n+size > maxBytes {
			break
		}
		n += size
	}
	return s[:n]
}

// ReadEvents implements store.EventReader.
func (s *Store) ReadEvents(ctx context.Context, tx pgx.Tx, after store.Cursor, limit int) ([]store.PersistedEvent, error) {
	return s.readEvents(ctx, tx, after, limit)
}

const eventSelectColumns = `global_position, transaction_id, stream_type, stream_id, stream_version,
			event_id, event_type, event_version,
			payload, trace_id, causation_id,
			metadata, created_at`

func scanPersistedEvent(rows pgx.Rows) (store.PersistedEvent, error) {
	var e store.PersistedEvent
	err := rows.Scan(
		&e.GlobalPosition,
		&e.TransactionID,
		&e.StreamType,
		&e.StreamID,
		&e.StreamVersion,
		&e.EventID,
		&e.EventType,
		&e.EventVersion,
		&e.Payload,
		&e.TraceID,
		&e.CausationID,
		&e.Metadata,
		&e.CreatedAt,
	)
	return e, err
}

func (s *Store) readEvents(ctx context.Context, tx pgx.Tx, after store.Cursor, limit int) ([]store.PersistedEvent, error) {
	if s.config.Logger != nil {
		s.config.Logger.Debug(ctx, "reading events",
			"after_transaction_id", after.TransactionID,
			"after_global_position", after.GlobalPosition,
			"limit", limit)
	}

	if limit <= 0 {
		return nil, fmt.Errorf("read events limit must be > 0, got %d", limit)
	}

	query, args := buildReadEventsQuery(s.config.EventsTable, after, limit)
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query events: %w", err)
	}
	defer rows.Close()

	var events []store.PersistedEvent
	for rows.Next() {
		e, scanErr := scanPersistedEvent(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("failed to scan event: %w", scanErr)
		}
		events = append(events, e)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows error: %w", err)
	}

	if s.config.Logger != nil {
		s.config.Logger.Debug(ctx, "events read", "count", len(events))
	}

	return events, nil
}

func buildReadEventsQuery(
	eventsTable string,
	after store.Cursor,
	limit int,
) (query string, args []any) {
	//nolint:gosec // G201: table name from trusted config, not user input
	query = fmt.Sprintf(`
		SELECT
			%s
		FROM %s
		WHERE transaction_id < pg_snapshot_xmin(pg_current_snapshot())
		  AND (transaction_id, global_position) > ($1::xid8, $2::bigint)
		ORDER BY transaction_id ASC, global_position ASC
		LIMIT $3
	`, eventSelectColumns, eventsTable)

	args = []any{strconv.FormatUint(after.TransactionID, 10), after.GlobalPosition, limit}
	return query, args
}

func buildGetHeadQuery(eventsTable string) string {
	//nolint:gosec // G201: table name from trusted config, not user input
	return fmt.Sprintf(`
		SELECT transaction_id, global_position
		FROM %s
		WHERE transaction_id < pg_snapshot_xmin(pg_current_snapshot())
		ORDER BY transaction_id DESC, global_position DESC
		LIMIT 1
	`, eventsTable)
}

// GetHead implements store.HeadReader.
func (s *Store) GetHead(ctx context.Context, tx pgx.Tx) (store.Cursor, error) {
	query := buildGetHeadQuery(s.config.EventsTable)

	var cursor store.Cursor
	err := tx.QueryRow(ctx, query).Scan(&cursor.TransactionID, &cursor.GlobalPosition)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return store.Cursor{}, nil
		}
		return store.Cursor{}, err
	}

	return cursor, nil
}

// ReadStream implements store.StreamReader.
func (s *Store) ReadStream(ctx context.Context, tx pgx.Tx, streamType, streamID string, fromVersion, toVersion *int64) (store.Stream, error) {
	if s.config.Logger != nil {
		s.config.Logger.Debug(ctx, "reading stream",
			"stream_type", streamType,
			"stream_id", streamID,
			"from_version", fromVersion,
			"to_version", toVersion)
	}

	//nolint:gosec // G201: table name from trusted config, not user input
	baseQuery := fmt.Sprintf(`
		SELECT 
			%s
		FROM %s
		WHERE stream_type = $1 AND stream_id = $2
	`, eventSelectColumns, s.config.EventsTable)

	var args []any
	args = append(args, streamType, streamID)
	paramIndex := 3

	if fromVersion != nil {
		baseQuery += fmt.Sprintf(" AND stream_version >= $%d", paramIndex)
		args = append(args, *fromVersion)
		paramIndex++
	}

	if toVersion != nil {
		baseQuery += fmt.Sprintf(" AND stream_version <= $%d", paramIndex)
		args = append(args, *toVersion)
	}

	baseQuery += " ORDER BY stream_version ASC"

	rows, err := tx.Query(ctx, baseQuery, args...)
	if err != nil {
		return store.Stream{}, fmt.Errorf("failed to query stream: %w", err)
	}
	defer rows.Close()

	var events []store.PersistedEvent
	for rows.Next() {
		e, scanErr := scanPersistedEvent(rows)
		if scanErr != nil {
			return store.Stream{}, fmt.Errorf("failed to scan event: %w", scanErr)
		}
		events = append(events, e)
	}

	if err := rows.Err(); err != nil {
		return store.Stream{}, fmt.Errorf("rows error: %w", err)
	}

	if s.config.Logger != nil {
		s.config.Logger.Debug(ctx, "stream read",
			"stream_type", streamType,
			"stream_id", streamID,
			"event_count", len(events))
	}

	return store.Stream{
		StreamType: streamType,
		StreamID:   streamID,
		Events:     events,
	}, nil
}
