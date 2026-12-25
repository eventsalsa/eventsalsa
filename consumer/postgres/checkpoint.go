package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/store"
)

// ErrCheckpointNotFound indicates that no checkpoint row exists for the requested handler.
var ErrCheckpointNotFound = errors.New("checkpoint not found")

// GetCheckpoint returns the last processed event cursor for a handler.
// It returns ErrCheckpointNotFound if no checkpoint row exists.
func GetCheckpoint(ctx context.Context, db DB, table, handlerName string) (store.Cursor, error) {
	table = resolveTableName(table, DefaultCheckpointsTable)

	//nolint:gosec // G201: table name comes from trusted configuration.
	query := fmt.Sprintf(`
		SELECT last_transaction_id, last_position
		FROM %s
		WHERE handler_name = $1
	`, table)

	var cursor store.Cursor
	err := db.QueryRow(ctx, query, handlerName).Scan(&cursor.TransactionID, &cursor.GlobalPosition)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return store.Cursor{}, fmt.Errorf("get checkpoint for handler %s: %w", handlerName, ErrCheckpointNotFound)
		}
		return store.Cursor{}, fmt.Errorf("get checkpoint for handler %s: %w", handlerName, err)
	}

	return cursor, nil
}

// GetCheckpointForUpdate returns the last processed event cursor for a
// handler while locking the checkpoint row for update.
// It returns ErrCheckpointNotFound if no checkpoint row exists.
func GetCheckpointForUpdate(ctx context.Context, tx pgx.Tx, table, handlerName string) (store.Cursor, error) {
	table = resolveTableName(table, DefaultCheckpointsTable)

	//nolint:gosec // G201: table name comes from trusted configuration.
	query := fmt.Sprintf(`
		SELECT last_transaction_id, last_position
		FROM %s
		WHERE handler_name = $1
		FOR UPDATE
	`, table)

	var cursor store.Cursor
	err := tx.QueryRow(ctx, query, handlerName).Scan(&cursor.TransactionID, &cursor.GlobalPosition)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return store.Cursor{}, fmt.Errorf("lock checkpoint for handler %s: %w", handlerName, ErrCheckpointNotFound)
		}
		return store.Cursor{}, fmt.Errorf("lock checkpoint for handler %s: %w", handlerName, err)
	}

	return cursor, nil
}

// SaveCheckpoint upserts the checkpoint cursor monotonically for a handler within the given transaction.
func SaveCheckpoint(ctx context.Context, tx pgx.Tx, table, handlerName string, cursor store.Cursor) error {
	table = resolveTableName(table, DefaultCheckpointsTable)

	//nolint:gosec // G201: table name comes from trusted configuration.
	query := fmt.Sprintf(`
		INSERT INTO %[1]s (handler_name, last_transaction_id, last_position, created_at, updated_at)
		VALUES ($1, $2::xid8, $3::bigint, NOW(), NOW())
		ON CONFLICT (handler_name)
		DO UPDATE SET
			last_transaction_id = CASE
				WHEN (EXCLUDED.last_transaction_id, EXCLUDED.last_position) > (%[1]s.last_transaction_id, %[1]s.last_position)
				THEN EXCLUDED.last_transaction_id
				ELSE %[1]s.last_transaction_id
			END,
			last_position = CASE
				WHEN (EXCLUDED.last_transaction_id, EXCLUDED.last_position) > (%[1]s.last_transaction_id, %[1]s.last_position)
				THEN EXCLUDED.last_position
				ELSE %[1]s.last_position
			END,
			updated_at = NOW()
	`, table)

	if _, err := tx.Exec(
		ctx,
		query,
		handlerName,
		strconv.FormatUint(cursor.TransactionID, 10),
		cursor.GlobalPosition,
	); err != nil {
		return fmt.Errorf("save checkpoint for handler %s: %w", handlerName, err)
	}

	return nil
}

// EnsureCheckpointExists creates a checkpoint row if it does not exist (zero cursor).
func EnsureCheckpointExists(ctx context.Context, db DB, table, handlerName string) error {
	return EnsureCheckpointExistsAt(ctx, db, table, handlerName, store.Cursor{})
}

// EnsureCheckpointExistsAt creates a checkpoint row initialized at cursor if it
// does not already exist. Existing checkpoint rows are left untouched.
func EnsureCheckpointExistsAt(ctx context.Context, db DB, table, handlerName string, cursor store.Cursor) error {
	if db == nil {
		return errors.New("ensure checkpoint: db is nil")
	}
	if strings.TrimSpace(handlerName) == "" {
		return errors.New("ensure checkpoint: handler name is empty")
	}
	if cursor.GlobalPosition < 0 {
		return fmt.Errorf("ensure checkpoint for handler %s: global position must be non-negative (got %d)", handlerName, cursor.GlobalPosition)
	}
	if cursor.TransactionID == 0 && cursor.GlobalPosition > 0 {
		return fmt.Errorf("ensure checkpoint for handler %s: non-zero global position %d requires non-zero transaction ID", handlerName, cursor.GlobalPosition)
	}

	table = resolveTableName(table, DefaultCheckpointsTable)

	//nolint:gosec // G201: table name comes from trusted configuration.
	query := fmt.Sprintf(`
		INSERT INTO %s (handler_name, last_transaction_id, last_position, created_at, updated_at)
		VALUES ($1, $2::xid8, $3::bigint, NOW(), NOW())
		ON CONFLICT (handler_name) DO NOTHING
	`, table)

	if _, err := db.Exec(ctx, query, handlerName, strconv.FormatUint(cursor.TransactionID, 10), cursor.GlobalPosition); err != nil {
		return fmt.Errorf("ensure checkpoint for handler %s: %w", handlerName, err)
	}

	return nil
}
