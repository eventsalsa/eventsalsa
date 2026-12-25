package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/store"

	"eventsalsa.dev/snapshot"
	"eventsalsa.dev/snapshot/internal/pgident"
)

// StoreConfig contains configuration for the PostgreSQL snapshot store.
// Configuration is immutable after construction.
type StoreConfig struct {
	// Logger is an optional logger for observability.
	// If nil, logging is disabled (zero overhead).
	Logger store.Logger

	// SnapshotsTable is the name of the snapshots table.
	SnapshotsTable string
}

// DefaultStoreConfig returns the default configuration.
func DefaultStoreConfig() *StoreConfig {
	return &StoreConfig{
		SnapshotsTable: "snapshots",
		Logger:         nil, // No logging by default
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

// WithSnapshotsTable sets a custom snapshots table name.
func WithSnapshotsTable(tableName string) StoreOption {
	return func(c *StoreConfig) {
		c.SnapshotsTable = tableName
	}
}

// NewStoreConfig creates a new store configuration with functional options.
// It starts with the default configuration and applies the given options.
func NewStoreConfig(opts ...StoreOption) *StoreConfig {
	config := DefaultStoreConfig()
	for _, opt := range opts {
		opt(config)
	}
	return config
}

// Store is a PostgreSQL-backed snapshot store implementation.
type Store struct {
	tableErr       error
	config         StoreConfig
	snapshotsTable string
}

var _ snapshot.Store = (*Store)(nil)

// NewStore creates a new PostgreSQL snapshot store with the given configuration.
// If config is nil, DefaultStoreConfig is used. An empty SnapshotsTable defaults
// to "snapshots"; invalid table identifiers are returned as errors by Get, Put,
// and Delete.
func NewStore(config *StoreConfig) *Store {
	var cfg StoreConfig
	if config == nil {
		cfg = *DefaultStoreConfig()
	} else {
		cfg = *config
	}
	if cfg.SnapshotsTable == "" {
		cfg.SnapshotsTable = DefaultStoreConfig().SnapshotsTable
	}

	table, err := pgident.ParseTable(cfg.SnapshotsTable)
	return &Store{
		config:         cfg,
		snapshotsTable: table.Qualified(),
		tableErr:       err,
	}
}

func (s *Store) resolveTable() (string, error) {
	if s.tableErr != nil {
		return "", s.tableErr
	}
	if s.snapshotsTable == "" {
		return "", fmt.Errorf("snapshots table cannot be empty")
	}
	return s.snapshotsTable, nil
}

// Get implements snapshot.Store.
// It retrieves the snapshot for the given stream with the highest schema version <= maxSchemaVersion.
// maxSchemaVersion must be greater than 0.
// Returns a zero Snapshot and nil if no snapshot exists.
func (s *Store) Get(ctx context.Context, tx pgx.Tx, streamType, streamID string, maxSchemaVersion int) (snapshot.Snapshot, error) {
	if maxSchemaVersion <= 0 {
		return snapshot.Snapshot{}, fmt.Errorf("maxSchemaVersion must be > 0 (got %d)", maxSchemaVersion)
	}
	if tx == nil {
		return snapshot.Snapshot{}, fmt.Errorf("tx cannot be nil")
	}
	table, err := s.resolveTable()
	if err != nil {
		return snapshot.Snapshot{}, err
	}

	if s.config.Logger != nil {
		s.config.Logger.Debug(ctx, "fetching snapshot",
			"stream_type", streamType,
			"stream_id", streamID,
			"max_schema_version", maxSchemaVersion)
	}

	//nolint:gosec // G201: table identifier is parsed and quoted by pgident.ParseTable
	query := fmt.Sprintf(`
		SELECT stream_version, schema_version, payload, created_at
		FROM %s
		WHERE stream_type = $1 AND stream_id = $2 AND schema_version <= $3
		ORDER BY schema_version DESC
		LIMIT 1
	`, table)
	args := []any{streamType, streamID, maxSchemaVersion}

	var snap snapshot.Snapshot
	snap.StreamType = streamType
	snap.StreamID = streamID

	err = tx.QueryRow(ctx, query, args...).Scan(
		&snap.StreamVersion,
		&snap.SchemaVersion,
		&snap.Payload,
		&snap.CreatedAt,
	)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			if s.config.Logger != nil {
				s.config.Logger.Debug(ctx, "snapshot not found",
					"stream_type", streamType,
					"stream_id", streamID)
			}
			return snapshot.Snapshot{}, nil
		}
		return snapshot.Snapshot{}, fmt.Errorf("failed to query snapshot: %w", err)
	}

	if s.config.Logger != nil {
		s.config.Logger.Debug(ctx, "snapshot retrieved successfully",
			"stream_type", streamType,
			"stream_id", streamID,
			"stream_version", snap.StreamVersion,
			"schema_version", snap.SchemaVersion)
	}

	return snap, nil
}

// Put implements snapshot.Store.
// It saves (inserts or updates) a snapshot for the stream and schema version.
// Preserves monotonicity for the (stream_type, stream_id, schema_version) tuple.
// snap and tx must be non-nil, and SchemaVersion and StreamVersion must be > 0.
// A nil Payload is persisted as empty bytes ([]byte{}).
func (s *Store) Put(ctx context.Context, tx pgx.Tx, snap *snapshot.Snapshot) error {
	if snap == nil {
		return fmt.Errorf("snapshot cannot be nil")
	}
	if snap.SchemaVersion <= 0 {
		return fmt.Errorf("schemaVersion must be > 0 (got %d)", snap.SchemaVersion)
	}
	if snap.StreamVersion <= 0 {
		return fmt.Errorf("streamVersion must be > 0 (got %d)", snap.StreamVersion)
	}
	if tx == nil {
		return fmt.Errorf("tx cannot be nil")
	}
	table, err := s.resolveTable()
	if err != nil {
		return err
	}

	payload := snap.Payload
	if payload == nil {
		payload = []byte{}
	}

	if s.config.Logger != nil {
		s.config.Logger.Debug(ctx, "saving snapshot",
			"stream_type", snap.StreamType,
			"stream_id", snap.StreamID,
			"stream_version", snap.StreamVersion,
			"schema_version", snap.SchemaVersion)
	}

	//nolint:gosec // G201: table identifier is parsed and quoted by pgident.ParseTable
	query := fmt.Sprintf(`
		INSERT INTO %s (stream_type, stream_id, schema_version, stream_version, payload, created_at)
		VALUES ($1, $2, $3, $4, $5, NOW())
		ON CONFLICT (stream_type, stream_id, schema_version)
		DO UPDATE SET
			stream_version = EXCLUDED.stream_version,
			payload = EXCLUDED.payload,
			created_at = NOW()
		WHERE EXCLUDED.stream_version >= %s.stream_version
	`, table, table)

	tag, err := tx.Exec(ctx, query,
		snap.StreamType,
		snap.StreamID,
		snap.SchemaVersion,
		snap.StreamVersion,
		payload,
	)
	if err != nil {
		return fmt.Errorf("failed to upsert snapshot: %w", err)
	}

	if s.config.Logger != nil {
		if tag.RowsAffected() == 0 {
			s.config.Logger.Debug(ctx, "snapshot update skipped due to version regression",
				"stream_type", snap.StreamType,
				"stream_id", snap.StreamID,
				"stream_version", snap.StreamVersion,
				"schema_version", snap.SchemaVersion)
		} else {
			s.config.Logger.Debug(ctx, "snapshot saved successfully",
				"stream_type", snap.StreamType,
				"stream_id", snap.StreamID,
				"stream_version", snap.StreamVersion,
				"schema_version", snap.SchemaVersion)
		}
	}

	return nil
}

// Delete implements snapshot.Store.
// It deletes all persisted snapshots for the given stream across all schema versions.
func (s *Store) Delete(ctx context.Context, tx pgx.Tx, streamType, streamID string) error {
	if tx == nil {
		return fmt.Errorf("tx cannot be nil")
	}
	table, err := s.resolveTable()
	if err != nil {
		return err
	}

	if s.config.Logger != nil {
		s.config.Logger.Debug(ctx, "deleting snapshots",
			"stream_type", streamType,
			"stream_id", streamID)
	}

	//nolint:gosec // G201: table identifier is parsed and quoted by pgident.ParseTable
	query := fmt.Sprintf(`
		DELETE FROM %s
		WHERE stream_type = $1 AND stream_id = $2
	`, table)

	tag, err := tx.Exec(ctx, query, streamType, streamID)
	if err != nil {
		return fmt.Errorf("failed to delete snapshots: %w", err)
	}

	if s.config.Logger != nil {
		s.config.Logger.Debug(ctx, "snapshots deleted",
			"stream_type", streamType,
			"stream_id", streamID,
			"rows_affected", tag.RowsAffected())
	}

	return nil
}
