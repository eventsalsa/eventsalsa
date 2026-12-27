package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"eventsalsa.dev/dlq"
)

const (
	maxIdempotencyRetries = 3

	entryColumns = `id, queue, source, original_id, parent_id, idempotency_key,
		subject_id, status, error_class, error_message, attempts,
		redrive_attempts, last_redrive_error, payload, payload_scrubbed_at,
		metadata, leased_until, created_at, updated_at`

	archiveColumns = `id, queue, source, original_id, parent_id, idempotency_key,
		subject_id, error_class, error_message, attempts,
		redrive_attempts, last_redrive_error, payload, payload_scrubbed_at,
		metadata, outcome, actor, note, archived_at, original_created_at`
)

// Record inserts entry into the active dead-letter table.
// When IdempotencyKey is non-empty and an active entry already exists for the
// same (queue, idempotency_key), Record returns the existing entry without
// emitting OnEnqueued. When db is a caller-supplied pgx.Tx, OnEnqueued is
// suppressed because the caller owns commit/rollback.
func (d *DLQ) Record(ctx context.Context, db DBTX, entry dlq.NewEntry) (dlq.Entry, error) { //nolint:gocritic // hugeParam: API value parameter
	if err := d.validateCall(ctx, db); err != nil {
		return dlq.Entry{}, err
	}
	if err := entry.Validate(); err != nil {
		return dlq.Entry{}, err
	}

	stored, inserted, err := d.recordOne(ctx, db, &entry)
	if err != nil {
		return dlq.Entry{}, err
	}
	if _, isTx := db.(pgx.Tx); !isTx && inserted {
		d.observer.OnEnqueued(ctx, buildEntryStats(&stored))
	}
	return stored, nil
}

// RecordBatch validates all entries upfront and inserts them.
// Empty slices fail with dlq.ErrEmptyBatch. When db is a pgx.Tx, all inserts
// execute inside that transaction and OnEnqueued is suppressed because the
// caller owns commit/rollback; otherwise, if db implements TxBeginner, all
// inserts execute inside a single atomic transaction and OnEnqueued fires only
// after commit.
func (d *DLQ) RecordBatch(ctx context.Context, db DBTX, entries []dlq.NewEntry) ([]dlq.Entry, error) {
	if err := d.validateCall(ctx, db); err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, dlq.ErrEmptyBatch
	}
	for i := range entries {
		if err := entries[i].Validate(); err != nil {
			return nil, fmt.Errorf("entry %d: %w", i, err)
		}
	}

	if tx, ok := db.(pgx.Tx); ok {
		results, _, err := d.recordBatchExec(ctx, tx, entries)
		if err != nil {
			return nil, err
		}
		return results, nil
	}

	if beginner, ok := db.(TxBeginner); ok {
		tx, err := beginner.BeginTx(ctx, pgx.TxOptions{})
		if err != nil {
			return nil, fmt.Errorf("begin record batch tx: %w", err)
		}
		if isNilValue(tx) {
			return nil, dlq.ErrNilTx
		}
		committed := false
		defer func() {
			if !committed {
				d.rollbackDetached(ctx, tx)
			}
		}()

		results, inserted, err := d.recordBatchExec(ctx, tx, entries)
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("commit record batch tx: %w", err)
		}
		committed = true
		d.emitEnqueued(ctx, inserted)
		return results, nil
	}

	results, inserted, err := d.recordBatchExec(ctx, db, entries)
	if err != nil {
		return nil, err
	}
	d.emitEnqueued(ctx, inserted)
	return results, nil
}

func (d *DLQ) recordBatchExec(ctx context.Context, db DBTX, entries []dlq.NewEntry) (results, inserted []dlq.Entry, err error) {
	results = make([]dlq.Entry, len(entries))
	inserted = make([]dlq.Entry, 0, len(entries))

	for i := range entries {
		stored, wasInserted, err := d.recordOne(ctx, db, &entries[i])
		if err != nil {
			return nil, nil, fmt.Errorf("record entry %d: %w", i, err)
		}
		results[i] = stored
		if wasInserted {
			inserted = append(inserted, stored)
		}
	}
	return results, inserted, nil
}

func (d *DLQ) recordOne(ctx context.Context, db DBTX, entry *dlq.NewEntry) (dlq.Entry, bool, error) {
	id := d.idGen()
	if id == uuid.Nil() {
		return dlq.Entry{}, false, fmt.Errorf("%w: id generator returned nil UUID", dlq.ErrInvalidOption)
	}
	now := d.clock().UTC()
	createdAt := now
	if !entry.CreatedAt.IsZero() {
		createdAt = entry.CreatedAt.UTC()
	}

	if entry.IdempotencyKey == "" {
		stored, err := d.insertEntry(ctx, db, id, entry, createdAt, now, false)
		if err != nil {
			return dlq.Entry{}, false, err
		}
		return stored, true, nil
	}

	for range maxIdempotencyRetries {
		stored, err := d.insertEntry(ctx, db, id, entry, createdAt, now, true)
		if err == nil {
			return stored, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return dlq.Entry{}, false, err
		}

		existing, selErr := d.getByIdempotencyKey(ctx, db, entry.Queue, entry.IdempotencyKey)
		if selErr == nil {
			return existing, false, nil
		}
		if !errors.Is(selErr, pgx.ErrNoRows) {
			return dlq.Entry{}, false, selErr
		}
	}

	return dlq.Entry{}, false, fmt.Errorf("idempotency conflict on queue %q could not be resolved: %w", entry.Queue, dlq.ErrNotFound)
}

func (d *DLQ) insertEntry(
	ctx context.Context,
	db DBTX,
	id uuid.UUID,
	entry *dlq.NewEntry,
	createdAt time.Time,
	updatedAt time.Time,
	onConflictDoNothing bool,
) (dlq.Entry, error) {
	conflictClause := ""
	if onConflictDoNothing {
		conflictClause = "ON CONFLICT (queue, idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING"
	}

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	query := fmt.Sprintf(`
		INSERT INTO %s (
			id, queue, source, original_id, parent_id, idempotency_key,
			subject_id, status, error_class, error_message, attempts,
			redrive_attempts, payload, metadata, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, 'pending', $8, $9, $10,
			0, $11, $12::jsonb, $13, $14
		)
		%s
		RETURNING %s
	`, d.entriesTable, conflictClause, entryColumns)

	meta := "{}"
	if len(entry.Metadata) > 0 {
		meta = string(entry.Metadata)
	}

	row := db.QueryRow(ctx, query,
		pgtype.UUID{Bytes: id, Valid: true},
		entry.Queue,
		entry.Source,
		entry.OriginalID,
		nullableUUID(entry.ParentID),
		nullableText(entry.IdempotencyKey),
		nullableText(entry.SubjectID),
		string(entry.ErrorClass),
		entry.ErrorMessage,
		entry.Attempts,
		nullableBytes(entry.Payload),
		meta,
		createdAt,
		updatedAt,
	)

	stored, err := scanEntry(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return dlq.Entry{}, pgx.ErrNoRows
		}
		return dlq.Entry{}, fmt.Errorf("insert dlq entry: %w", err)
	}
	return stored, nil
}

func (d *DLQ) getByIdempotencyKey(ctx context.Context, db DBTX, queue, key string) (dlq.Entry, error) {
	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	query := fmt.Sprintf(`
		SELECT %s
		FROM %s
		WHERE queue = $1 AND idempotency_key = $2
	`, entryColumns, d.entriesTable)

	entry, err := scanEntry(db.QueryRow(ctx, query, queue, key))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return dlq.Entry{}, pgx.ErrNoRows
		}
		return dlq.Entry{}, fmt.Errorf("select existing idempotent dlq entry: %w", err)
	}
	return entry, nil
}

func (d *DLQ) emitEnqueued(ctx context.Context, entries []dlq.Entry) {
	for i := range entries {
		d.observer.OnEnqueued(ctx, buildEntryStats(&entries[i]))
	}
}

func (d *DLQ) rollbackDetached(ctx context.Context, tx pgx.Tx) {
	rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), d.finalizeTimeout)
	defer cancel()
	_ = tx.Rollback(rbCtx) //nolint:errcheck // best-effort rollback on error path
}

func (d *DLQ) validateCall(ctx context.Context, db any) error {
	if d == nil || d.entriesTable == "" || d.archiveTable == "" ||
		d.clock == nil || d.idGen == nil || d.observer == nil ||
		d.leaseDuration <= 0 || d.finalizeTimeout <= 0 {
		return fmt.Errorf("%w: dlq is not initialized; use postgres.New", dlq.ErrInvalidOption)
	}
	if ctx == nil {
		return dlq.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if isNilValue(db) {
		return dlq.ErrNilDB
	}
	return nil
}

func nullableUUID(id *uuid.UUID) pgtype.UUID {
	if id == nil {
		return pgtype.UUID{}
	}
	return pgtype.UUID{Bytes: *id, Valid: true}
}

func nullableText(v string) pgtype.Text {
	if v == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: v, Valid: true}
}

func nullableBytes(b []byte) any {
	if b == nil {
		return nil
	}
	return b
}

func scanEntry(row pgx.Row) (dlq.Entry, error) {
	var (
		e                dlq.Entry
		id               pgtype.UUID
		parentID         pgtype.UUID
		idempotencyKey   pgtype.Text
		subjectID        pgtype.Text
		lastRedriveError pgtype.Text
		status           string
		errorClass       string
		meta             string
	)

	err := row.Scan(
		&id,
		&e.Queue,
		&e.Source,
		&e.OriginalID,
		&parentID,
		&idempotencyKey,
		&subjectID,
		&status,
		&errorClass,
		&e.ErrorMessage,
		&e.Attempts,
		&e.RedriveAttempts,
		&lastRedriveError,
		&e.Payload,
		&e.PayloadScrubbedAt,
		&meta,
		&e.LeasedUntil,
		&e.CreatedAt,
		&e.UpdatedAt,
	)
	if err != nil {
		return dlq.Entry{}, err
	}

	e.ID = uuid.UUID(id.Bytes)
	if parentID.Valid {
		p := uuid.UUID(parentID.Bytes)
		e.ParentID = &p
	}
	if idempotencyKey.Valid {
		e.IdempotencyKey = idempotencyKey.String
	}
	if subjectID.Valid {
		e.SubjectID = subjectID.String
	}
	if lastRedriveError.Valid {
		e.LastRedriveError = lastRedriveError.String
	}
	e.Status = dlq.Status(status)
	e.ErrorClass = dlq.ErrorClass(errorClass)
	e.Metadata = json.RawMessage(meta)
	return e, nil
}

func scanArchiveEntry(row pgx.Row) (dlq.ArchiveEntry, error) {
	var (
		e                dlq.ArchiveEntry
		id               pgtype.UUID
		parentID         pgtype.UUID
		idempotencyKey   pgtype.Text
		subjectID        pgtype.Text
		lastRedriveError pgtype.Text
		outcome          string
		errorClass       string
		meta             string
	)

	err := row.Scan(
		&id,
		&e.Queue,
		&e.Source,
		&e.OriginalID,
		&parentID,
		&idempotencyKey,
		&subjectID,
		&errorClass,
		&e.ErrorMessage,
		&e.Attempts,
		&e.RedriveAttempts,
		&lastRedriveError,
		&e.Payload,
		&e.PayloadScrubbedAt,
		&meta,
		&outcome,
		&e.Actor,
		&e.Note,
		&e.ArchivedAt,
		&e.OriginalCreatedAt,
	)
	if err != nil {
		return dlq.ArchiveEntry{}, err
	}

	e.ID = uuid.UUID(id.Bytes)
	if parentID.Valid {
		p := uuid.UUID(parentID.Bytes)
		e.ParentID = &p
	}
	if idempotencyKey.Valid {
		e.IdempotencyKey = idempotencyKey.String
	}
	if subjectID.Valid {
		e.SubjectID = subjectID.String
	}
	if lastRedriveError.Valid {
		e.LastRedriveError = lastRedriveError.String
	}
	e.Outcome = dlq.Outcome(outcome)
	e.ErrorClass = dlq.ErrorClass(errorClass)
	e.Metadata = json.RawMessage(meta)
	return e, nil
}

func buildEntryStats(e *dlq.Entry) dlq.EntryStats {
	var parentID *uuid.UUID
	if e.ParentID != nil {
		p := *e.ParentID
		parentID = &p
	}
	return dlq.EntryStats{
		ID:          e.ID,
		Queue:       e.Queue,
		Source:      e.Source,
		OriginalID:  e.OriginalID,
		ParentID:    parentID,
		SubjectID:   e.SubjectID,
		ErrorClass:  e.ErrorClass,
		Attempts:    e.Attempts,
		HasPayload:  e.Payload != nil,
		PayloadSize: len(e.Payload),
		CreatedAt:   e.CreatedAt,
	}
}

func buildArchiveStats(e *dlq.ArchiveEntry) dlq.ArchiveStats {
	var parentID *uuid.UUID
	if e.ParentID != nil {
		p := *e.ParentID
		parentID = &p
	}
	return dlq.ArchiveStats{
		ID:                e.ID,
		Queue:             e.Queue,
		Source:            e.Source,
		OriginalID:        e.OriginalID,
		ParentID:          parentID,
		SubjectID:         e.SubjectID,
		ErrorClass:        e.ErrorClass,
		Attempts:          e.Attempts,
		RedriveAttempts:   e.RedriveAttempts,
		Outcome:           e.Outcome,
		Actor:             e.Actor,
		PayloadScrubbed:   e.PayloadScrubbedAt != nil,
		ArchivedAt:        e.ArchivedAt,
		OriginalCreatedAt: e.OriginalCreatedAt,
	}
}
