package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"eventsalsa.dev/dlq"
)

const maxRedriveErrorBytes = 16 * 1024

func sanitizeErrorText(err error) string {
	raw := err.Error()
	if len(raw) <= maxRedriveErrorBytes && utf8.ValidString(raw) && !strings.ContainsRune(raw, '\x00') {
		return raw
	}

	capacity := min(len(raw), maxRedriveErrorBytes)
	var b strings.Builder
	b.Grow(capacity)

	const replacement = "\uFFFD"
	prevInvalid := false
	for i := 0; i < len(raw); {
		r, size := utf8.DecodeRuneInString(raw[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			if prevInvalid {
				continue
			}
			prevInvalid = true
			if b.Len()+len(replacement) > maxRedriveErrorBytes {
				break
			}
			b.WriteString(replacement)
			continue
		}
		prevInvalid = false
		if r == '\x00' {
			continue
		}
		if b.Len()+size > maxRedriveErrorBytes {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Redrive replays an entry using a strict two-phase lease protocol:
//
//  1. TX 1 atomically claims the entry (pending or expired redriving lease),
//     sets leased_until, increments redrive_attempts, and commits.
//  2. redriver.Redrive runs with no open database transaction or row lock.
//  3. TX 2 runs with a detached finalize timeout context and verifies the row
//     is still claimed at the same redrive_attempts before archiving (on
//     success) or releasing back to pending (on error).
func (d *DLQ) Redrive(
	ctx context.Context,
	db TxBeginner,
	id uuid.UUID,
	redriver dlq.Redriver,
	opts ...dlq.RedriveOption,
) (dlq.ArchiveEntry, error) {
	if err := d.validateCall(ctx, db); err != nil {
		return dlq.ArchiveEntry{}, err
	}
	if isNilValue(redriver) {
		return dlq.ArchiveEntry{}, dlq.ErrNilRedriver
	}
	ropts, err := dlq.ApplyRedriveOptions(opts...)
	if err != nil {
		return dlq.ArchiveEntry{}, err
	}

	lease := d.leaseDuration
	if ropts.LeaseDuration > 0 {
		lease = ropts.LeaseDuration
	}

	claimed, err := d.claimEntryTx(ctx, db, id, lease)
	if err != nil {
		return dlq.ArchiveEntry{}, err
	}

	redriveErr := redriver.Redrive(ctx, claimed)

	finalizeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), d.finalizeTimeout)
	defer cancel()

	if redriveErr != nil {
		return dlq.ArchiveEntry{}, d.finishRedriveFailure(finalizeCtx, db, &claimed, ropts.Actor, redriveErr)
	}

	archived, err := d.finishRedriveSuccess(finalizeCtx, db, &claimed, &ropts)
	if err != nil {
		return dlq.ArchiveEntry{}, err
	}
	d.observer.OnRedriven(finalizeCtx, buildArchiveStats(&archived))
	return archived, nil
}

// RedriveTx claims the entry, invokes redriver inside the same database
// transaction, and atomically archives the entry on success.
// If redriver fails, the transaction is rolled back and a best-effort detached
// update records redrive_attempts and last_redrive_error on the pending row.
func (d *DLQ) RedriveTx(
	ctx context.Context,
	db TxBeginner,
	id uuid.UUID,
	redriver TxRedriver,
	opts ...dlq.RedriveOption,
) (dlq.ArchiveEntry, error) {
	if err := d.validateCall(ctx, db); err != nil {
		return dlq.ArchiveEntry{}, err
	}
	if redriver == nil {
		return dlq.ArchiveEntry{}, dlq.ErrNilRedriver
	}
	ropts, err := dlq.ApplyRedriveOptions(opts...)
	if err != nil {
		return dlq.ArchiveEntry{}, err
	}

	lease := d.leaseDuration
	if ropts.LeaseDuration > 0 {
		lease = ropts.LeaseDuration
	}

	tx, err := db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return dlq.ArchiveEntry{}, fmt.Errorf("begin redrive tx: %w", err)
	}
	if isNilValue(tx) {
		return dlq.ArchiveEntry{}, dlq.ErrNilTx
	}
	committed := false
	defer func() {
		if !committed {
			d.rollbackDetached(ctx, tx)
		}
	}()

	claimed, err := d.claimEntry(ctx, tx, id, lease)
	if err != nil {
		return dlq.ArchiveEntry{}, err
	}

	if redriveErr := redriver(ctx, tx, claimed); redriveErr != nil {
		d.rollbackDetached(ctx, tx)
		committed = true // Already rolled back explicitly.
		return dlq.ArchiveEntry{}, d.recordRedriveTxFailure(ctx, db, &claimed, ropts.Actor, redriveErr)
	}

	archived, err := d.moveClaimedToArchive(ctx, tx, id, claimed.RedriveAttempts, dlq.OutcomeRedriven, ropts.Actor, ropts.Note, ropts.ScrubPayload, d.clock().UTC())
	if err != nil {
		return dlq.ArchiveEntry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return dlq.ArchiveEntry{}, fmt.Errorf("commit redrive tx: %w", err)
	}
	committed = true
	d.observer.OnRedriven(ctx, buildArchiveStats(&archived))
	return archived, nil
}

// Resolve atomically moves a pending or lease-expired entry to the archive with
// outcome "resolved".
func (d *DLQ) Resolve(ctx context.Context, db TxBeginner, id uuid.UUID, opts dlq.ResolveOptions) (dlq.ArchiveEntry, error) {
	archived, err := d.archiveManual(ctx, db, id, dlq.OutcomeResolved, opts.Actor, opts.Note, opts.ScrubPayload)
	if err != nil {
		return dlq.ArchiveEntry{}, err
	}
	d.observer.OnResolved(ctx, buildArchiveStats(&archived))
	return archived, nil
}

// Discard atomically moves a pending or lease-expired entry to the archive with
// outcome "discarded".
func (d *DLQ) Discard(ctx context.Context, db TxBeginner, id uuid.UUID, opts dlq.DiscardOptions) (dlq.ArchiveEntry, error) {
	archived, err := d.archiveManual(ctx, db, id, dlq.OutcomeDiscarded, opts.Actor, opts.Note, opts.ScrubPayload)
	if err != nil {
		return dlq.ArchiveEntry{}, err
	}
	d.observer.OnDiscarded(ctx, buildArchiveStats(&archived))
	return archived, nil
}

func (d *DLQ) claimEntryTx(ctx context.Context, db TxBeginner, id uuid.UUID, lease time.Duration) (dlq.Entry, error) {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return dlq.Entry{}, fmt.Errorf("begin claim tx: %w", err)
	}
	if isNilValue(tx) {
		return dlq.Entry{}, dlq.ErrNilTx
	}
	committed := false
	defer func() {
		if !committed {
			d.rollbackDetached(ctx, tx)
		}
	}()

	claimed, err := d.claimEntry(ctx, tx, id, lease)
	if err != nil {
		return dlq.Entry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return dlq.Entry{}, fmt.Errorf("commit claim tx: %w", err)
	}
	committed = true
	return claimed, nil
}

func (d *DLQ) claimEntry(ctx context.Context, tx pgx.Tx, id uuid.UUID, lease time.Duration) (dlq.Entry, error) {
	now := d.clock().UTC()
	leasedUntil := now.Add(lease)

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	query := fmt.Sprintf(`
		UPDATE %s
		SET status = 'redriving',
			leased_until = $2,
			redrive_attempts = redrive_attempts + 1,
			updated_at = $3
		WHERE id = $1
		  AND (status = 'pending' OR (status = 'redriving' AND (leased_until IS NULL OR leased_until <= $3)))
		RETURNING %s
	`, d.entriesTable, entryColumns)

	claimed, err := scanEntry(tx.QueryRow(ctx, query, pgtype.UUID{Bytes: id, Valid: true}, leasedUntil, now))
	if err == nil {
		return claimed, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return dlq.Entry{}, fmt.Errorf("claim dlq entry %s: %w", id, err)
	}
	return dlq.Entry{}, d.classifyMissingClaim(ctx, tx, id)
}

func (d *DLQ) classifyMissingClaim(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	query := fmt.Sprintf(`SELECT 1 FROM %s WHERE id = $1`, d.entriesTable)
	var exists int
	err := tx.QueryRow(ctx, query, pgtype.UUID{Bytes: id, Valid: true}).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return dlq.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("check dlq entry existence %s: %w", id, err)
	}
	return dlq.ErrAlreadyClaimed
}

func (d *DLQ) finishRedriveSuccess(
	ctx context.Context,
	db TxBeginner,
	claimed *dlq.Entry,
	opts *dlq.RedriveOptions,
) (dlq.ArchiveEntry, error) {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return dlq.ArchiveEntry{}, fmt.Errorf("begin finalize redrive tx: %w", err)
	}
	if isNilValue(tx) {
		return dlq.ArchiveEntry{}, dlq.ErrNilTx
	}
	committed := false
	defer func() {
		if !committed {
			d.rollbackDetached(ctx, tx)
		}
	}()

	archived, err := d.moveClaimedToArchive(
		ctx,
		tx,
		claimed.ID,
		claimed.RedriveAttempts,
		dlq.OutcomeRedriven,
		opts.Actor,
		opts.Note,
		opts.ScrubPayload,
		d.clock().UTC(),
	)
	if err != nil {
		return dlq.ArchiveEntry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return dlq.ArchiveEntry{}, fmt.Errorf("commit finalize redrive tx: %w", err)
	}
	committed = true
	return archived, nil
}

func (d *DLQ) finishRedriveFailure(
	ctx context.Context,
	db TxBeginner,
	claimed *dlq.Entry,
	actor string,
	redriveErr error,
) error {
	failedAt := d.clock().UTC()

	tx, err := db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return errors.Join(redriveErr, fmt.Errorf("begin release redrive tx: %w", err))
	}
	if isNilValue(tx) {
		return errors.Join(redriveErr, dlq.ErrNilTx)
	}
	committed := false
	defer func() {
		if !committed {
			d.rollbackDetached(ctx, tx)
		}
	}()

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	query := fmt.Sprintf(`
		UPDATE %s
		SET status = 'pending',
			leased_until = NULL,
			last_redrive_error = $3,
			updated_at = $4
		WHERE id = $1
		  AND status = 'redriving'
		  AND redrive_attempts = $2
	`, d.entriesTable)

	tag, err := tx.Exec(ctx, query,
		pgtype.UUID{Bytes: claimed.ID, Valid: true},
		claimed.RedriveAttempts,
		sanitizeErrorText(redriveErr),
		failedAt,
	)
	if err != nil {
		return errors.Join(redriveErr, fmt.Errorf("release dlq entry %s: %w", claimed.ID, err))
	}
	if tag.RowsAffected() == 0 {
		return errors.Join(redriveErr, dlq.ErrAlreadyClaimed)
	}
	if err := tx.Commit(ctx); err != nil {
		return errors.Join(redriveErr, fmt.Errorf("commit release redrive tx: %w", err))
	}
	committed = true

	d.observer.OnRedriveFailed(ctx, dlq.RedriveFailureStats{
		ID:              claimed.ID,
		Queue:           claimed.Queue,
		Source:          claimed.Source,
		OriginalID:      claimed.OriginalID,
		ErrorClass:      claimed.ErrorClass,
		RedriveAttempts: claimed.RedriveAttempts,
		Actor:           actor,
		Error:           redriveErr,
		FailedAt:        failedAt,
	})
	return redriveErr
}

func (d *DLQ) recordRedriveTxFailure(
	ctx context.Context,
	db TxBeginner,
	claimed *dlq.Entry,
	actor string,
	redriveErr error,
) error {
	finalizeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), d.finalizeTimeout)
	defer cancel()

	failedAt := d.clock().UTC()
	var updatedAttempts int

	tx, err := db.BeginTx(finalizeCtx, pgx.TxOptions{})
	if err != nil {
		return errors.Join(redriveErr, fmt.Errorf("begin redrive tx failure update for %s: %w", claimed.ID, err))
	}
	if isNilValue(tx) {
		return errors.Join(redriveErr, dlq.ErrNilTx)
	}
	committed := false
	defer func() {
		if !committed {
			d.rollbackDetached(finalizeCtx, tx)
		}
	}()

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	query := fmt.Sprintf(`
		UPDATE %s
		SET status = 'pending',
			leased_until = NULL,
			redrive_attempts = redrive_attempts + 1,
			last_redrive_error = $2,
			updated_at = $3
		WHERE id = $1
		  AND redrive_attempts = $4
		  AND (status = 'pending' OR (status = 'redriving' AND (leased_until IS NULL OR leased_until <= $3)))
		RETURNING redrive_attempts
	`, d.entriesTable)

	scanErr := tx.QueryRow(
		finalizeCtx,
		query,
		pgtype.UUID{Bytes: claimed.ID, Valid: true},
		sanitizeErrorText(redriveErr),
		failedAt,
		claimed.RedriveAttempts-1,
	).Scan(&updatedAttempts)
	if scanErr != nil {
		if errors.Is(scanErr, pgx.ErrNoRows) {
			return errors.Join(redriveErr, dlq.ErrAlreadyClaimed)
		}
		return errors.Join(redriveErr, fmt.Errorf("record redrive tx failure for %s: %w", claimed.ID, scanErr))
	}
	if commitErr := tx.Commit(finalizeCtx); commitErr != nil {
		return errors.Join(redriveErr, fmt.Errorf("commit redrive tx failure for %s: %w", claimed.ID, commitErr))
	}
	committed = true

	d.observer.OnRedriveFailed(finalizeCtx, dlq.RedriveFailureStats{
		ID:              claimed.ID,
		Queue:           claimed.Queue,
		Source:          claimed.Source,
		OriginalID:      claimed.OriginalID,
		ErrorClass:      claimed.ErrorClass,
		RedriveAttempts: updatedAttempts,
		Actor:           actor,
		Error:           redriveErr,
		FailedAt:        failedAt,
	})
	return redriveErr
}

func (d *DLQ) archiveManual(
	ctx context.Context,
	db TxBeginner,
	id uuid.UUID,
	outcome dlq.Outcome,
	actor string,
	note string,
	scrubPayload bool,
) (dlq.ArchiveEntry, error) {
	if err := d.validateCall(ctx, db); err != nil {
		return dlq.ArchiveEntry{}, err
	}

	tx, err := db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return dlq.ArchiveEntry{}, fmt.Errorf("begin archive tx: %w", err)
	}
	if isNilValue(tx) {
		return dlq.ArchiveEntry{}, dlq.ErrNilTx
	}
	committed := false
	defer func() {
		if !committed {
			d.rollbackDetached(ctx, tx)
		}
	}()

	now := d.clock().UTC()

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	deleteQuery := fmt.Sprintf(`
		DELETE FROM %s
		WHERE id = $1
		  AND (status = 'pending' OR (status = 'redriving' AND (leased_until IS NULL OR leased_until <= $2)))
		RETURNING %s
	`, d.entriesTable, entryColumns)

	entry, err := scanEntry(tx.QueryRow(ctx, deleteQuery, pgtype.UUID{Bytes: id, Valid: true}, now))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return dlq.ArchiveEntry{}, d.classifyMissingClaim(ctx, tx, id)
		}
		return dlq.ArchiveEntry{}, fmt.Errorf("delete dlq entry %s: %w", id, err)
	}

	archived, err := d.insertArchiveEntry(ctx, tx, &entry, outcome, actor, note, scrubPayload, now)
	if err != nil {
		return dlq.ArchiveEntry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return dlq.ArchiveEntry{}, fmt.Errorf("commit archive tx: %w", err)
	}
	committed = true
	return archived, nil
}

func (d *DLQ) moveClaimedToArchive(
	ctx context.Context,
	tx pgx.Tx,
	id uuid.UUID,
	attempt int,
	outcome dlq.Outcome,
	actor string,
	note string,
	scrubPayload bool,
	archivedAt time.Time,
) (dlq.ArchiveEntry, error) {
	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	deleteQuery := fmt.Sprintf(`
		DELETE FROM %s
		WHERE id = $1
		  AND status = 'redriving'
		  AND redrive_attempts = $2
		RETURNING %s
	`, d.entriesTable, entryColumns)

	entry, err := scanEntry(tx.QueryRow(ctx, deleteQuery, pgtype.UUID{Bytes: id, Valid: true}, attempt))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return dlq.ArchiveEntry{}, dlq.ErrAlreadyClaimed
		}
		return dlq.ArchiveEntry{}, fmt.Errorf("delete claimed dlq entry %s: %w", id, err)
	}

	return d.insertArchiveEntry(ctx, tx, &entry, outcome, actor, note, scrubPayload, archivedAt)
}

func (d *DLQ) insertArchiveEntry(
	ctx context.Context,
	tx pgx.Tx,
	entry *dlq.Entry,
	outcome dlq.Outcome,
	actor string,
	note string,
	scrubPayload bool,
	archivedAt time.Time,
) (dlq.ArchiveEntry, error) {
	payload := entry.Payload
	scrubbedAt := entry.PayloadScrubbedAt
	if scrubPayload {
		payload = nil
		if scrubbedAt == nil {
			t := archivedAt
			scrubbedAt = &t
		}
	}

	meta := "{}"
	if len(entry.Metadata) > 0 {
		meta = string(entry.Metadata)
	}

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	insertQuery := fmt.Sprintf(`
		INSERT INTO %s (
			id, queue, source, original_id, parent_id, idempotency_key,
			subject_id, error_class, error_message, attempts,
			redrive_attempts, last_redrive_error, payload, payload_scrubbed_at,
			metadata, outcome, actor, note, archived_at, original_created_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10,
			$11, $12, $13, $14,
			$15::jsonb, $16, $17, $18, $19, $20
		)
		RETURNING %s
	`, d.archiveTable, archiveColumns)

	archived, err := scanArchiveEntry(tx.QueryRow(ctx, insertQuery,
		pgtype.UUID{Bytes: entry.ID, Valid: true},
		entry.Queue,
		entry.Source,
		entry.OriginalID,
		nullableUUID(entry.ParentID),
		nullableText(entry.IdempotencyKey),
		nullableText(entry.SubjectID),
		string(entry.ErrorClass),
		entry.ErrorMessage,
		entry.Attempts,
		entry.RedriveAttempts,
		nullableText(entry.LastRedriveError),
		nullableBytes(payload),
		scrubbedAt,
		meta,
		string(outcome),
		actor,
		note,
		archivedAt,
		entry.CreatedAt,
	))
	if err != nil {
		return dlq.ArchiveEntry{}, fmt.Errorf("insert dlq archive entry %s: %w", entry.ID, err)
	}
	return archived, nil
}
