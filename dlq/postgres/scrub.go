package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"eventsalsa.dev/dlq"
)

// ScrubBySubject clears payload bytes and stamps payload_scrubbed_at for all
// active and archived entries belonging to subjectID.
// When db is a pgx.Tx, both updates run inside that transaction and OnScrubbed
// is suppressed because the caller owns commit/rollback. Otherwise, if db
// implements TxBeginner, both updates run inside a single atomic transaction
// and OnScrubbed fires only after commit.
func (s *Store) ScrubBySubject(ctx context.Context, db DBTX, subjectID string) (dlq.ScrubResult, error) {
	if err := s.validateCall(ctx, db); err != nil {
		return dlq.ScrubResult{}, err
	}
	if strings.TrimSpace(subjectID) == "" {
		return dlq.ScrubResult{}, fmt.Errorf("%w: subject_id cannot be empty", dlq.ErrInvalidFilter)
	}

	now := s.clock().UTC()

	var (
		result dlq.ScrubResult
		err    error
	)
	_, isTx := db.(pgx.Tx)
	switch h := db.(type) {
	case pgx.Tx:
		result, err = s.scrubExec(ctx, h, subjectID, now)
	case TxBeginner:
		result, err = s.scrubTx(ctx, h, subjectID, now)
	default:
		result, err = s.scrubExec(ctx, db, subjectID, now)
	}
	if err != nil {
		return dlq.ScrubResult{}, err
	}

	if !isTx {
		s.observer.OnScrubbed(ctx, dlq.ScrubStats{
			SubjectID:       subjectID,
			EntriesScrubbed: result.EntriesScrubbed,
			ArchiveScrubbed: result.ArchiveScrubbed,
			ScrubbedAt:      now,
		})
	}
	return result, nil
}

func (s *Store) scrubTx(ctx context.Context, beginner TxBeginner, subjectID string, now time.Time) (dlq.ScrubResult, error) {
	tx, err := beginner.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return dlq.ScrubResult{}, fmt.Errorf("begin scrub tx: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			s.rollbackDetached(ctx, tx)
		}
	}()

	result, err := s.scrubExec(ctx, tx, subjectID, now)
	if err != nil {
		return dlq.ScrubResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return dlq.ScrubResult{}, fmt.Errorf("commit scrub tx: %w", err)
	}
	committed = true
	return result, nil
}

func (s *Store) scrubExec(ctx context.Context, db DBTX, subjectID string, now time.Time) (dlq.ScrubResult, error) {
	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	entriesQuery := fmt.Sprintf(`
		UPDATE %s
		SET payload = NULL,
			payload_scrubbed_at = $2,
			updated_at = $2
		WHERE subject_id = $1
		  AND payload IS NOT NULL
	`, s.entriesTable)

	entriesTag, err := db.Exec(ctx, entriesQuery, subjectID, now)
	if err != nil {
		return dlq.ScrubResult{}, fmt.Errorf("scrub dlq entries for subject: %w", err)
	}

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	archiveQuery := fmt.Sprintf(`
		UPDATE %s
		SET payload = NULL,
			payload_scrubbed_at = $2
		WHERE subject_id = $1
		  AND payload IS NOT NULL
	`, s.archiveTable)

	archiveTag, err := db.Exec(ctx, archiveQuery, subjectID, now)
	if err != nil {
		return dlq.ScrubResult{}, fmt.Errorf("scrub dlq archive for subject: %w", err)
	}

	return dlq.ScrubResult{
		EntriesScrubbed: entriesTag.RowsAffected(),
		ArchiveScrubbed: archiveTag.RowsAffected(),
	}, nil
}

// PurgeArchive deletes at most batchLimit archived entries whose archived_at is
// strictly before olderThan, oldest first. Uses (id, archived_at) matching so
// it works identically on unpartitioned and range-partitioned archive tables.
// When db is a caller-supplied pgx.Tx, OnPurged is suppressed because the
// caller owns commit/rollback.
func (s *Store) PurgeArchive(ctx context.Context, db DBTX, olderThan time.Time, batchLimit int) (int64, error) {
	if err := s.validateCall(ctx, db); err != nil {
		return 0, err
	}
	if batchLimit <= 0 {
		return 0, fmt.Errorf("%w: batchLimit must be > 0 (got %d)", dlq.ErrInvalidOption, batchLimit)
	}

	cutoff := olderThan.UTC()

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	query := fmt.Sprintf(`
		DELETE FROM %s AS target
		USING (
			SELECT id, archived_at
			FROM %s
			WHERE archived_at < $1
			ORDER BY archived_at ASC, id ASC
			LIMIT $2
		) AS batch
		WHERE target.id = batch.id
		  AND target.archived_at = batch.archived_at
	`, s.archiveTable, s.archiveTable)

	tag, err := db.Exec(ctx, query, cutoff, batchLimit)
	if err != nil {
		return 0, fmt.Errorf("purge dlq archive: %w", err)
	}

	purged := tag.RowsAffected()
	if _, isTx := db.(pgx.Tx); !isTx {
		s.observer.OnPurged(ctx, dlq.PurgeStats{
			OlderThan: cutoff,
			PurgedAt:  s.clock().UTC(),
			Purged:    purged,
		})
	}
	return purged, nil
}
