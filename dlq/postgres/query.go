package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"eventsalsa.dev/dlq"
)

// Get retrieves an active dead-letter entry by ID.
// Returns dlq.ErrNotFound when no matching entry exists.
func (d *DLQ) Get(ctx context.Context, db DBTX, id uuid.UUID) (dlq.Entry, error) {
	if err := d.validateCall(ctx, db); err != nil {
		return dlq.Entry{}, err
	}

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	query := fmt.Sprintf(`
		SELECT %s
		FROM %s
		WHERE id = $1
	`, entryColumns, d.entriesTable)

	entry, err := scanEntry(db.QueryRow(ctx, query, pgtype.UUID{Bytes: id, Valid: true}))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return dlq.Entry{}, dlq.ErrNotFound
		}
		return dlq.Entry{}, fmt.Errorf("get dlq entry %s: %w", id, err)
	}
	return entry, nil
}

// GetArchive retrieves a terminal archive entry by ID.
// Returns dlq.ErrNotFound when no matching archived entry exists.
func (d *DLQ) GetArchive(ctx context.Context, db DBTX, id uuid.UUID) (dlq.ArchiveEntry, error) {
	if err := d.validateCall(ctx, db); err != nil {
		return dlq.ArchiveEntry{}, err
	}

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	query := fmt.Sprintf(`
		SELECT %s
		FROM %s
		WHERE id = $1
		ORDER BY archived_at DESC
		LIMIT 1
	`, archiveColumns, d.archiveTable)

	entry, err := scanArchiveEntry(db.QueryRow(ctx, query, pgtype.UUID{Bytes: id, Valid: true}))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return dlq.ArchiveEntry{}, dlq.ErrNotFound
		}
		return dlq.ArchiveEntry{}, fmt.Errorf("get dlq archive entry %s: %w", id, err)
	}
	return entry, nil
}

// List returns active entries matching filter ordered by (created_at ASC, id ASC).
func (d *DLQ) List(ctx context.Context, db DBTX, filter dlq.ListFilter) ([]dlq.Entry, error) { //nolint:gocritic // hugeParam: API value parameter
	if err := d.validateCall(ctx, db); err != nil {
		return nil, err
	}
	if err := filter.Validate(); err != nil {
		return nil, err
	}

	limit := filter.Limit
	if limit == 0 {
		limit = dlq.DefaultListLimit
	}

	whereClause, args := buildListWhere(&filter)
	args = append(args, limit, filter.Offset)
	limitIdx := len(args) - 1
	offsetIdx := len(args)

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable; WHERE clauses use static placeholders
	query := fmt.Sprintf(`
		SELECT %s
		FROM %s
		%s
		ORDER BY created_at ASC, id ASC
		LIMIT $%d OFFSET $%d
	`, entryColumns, d.entriesTable, whereClause, limitIdx, offsetIdx)

	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list dlq entries: %w", err)
	}
	defer rows.Close()

	entries := make([]dlq.Entry, 0)
	for rows.Next() {
		entry, scanErr := scanEntry(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan dlq entry: %w", scanErr)
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate dlq entries: %w", err)
	}
	return entries, nil
}

// ListArchive returns archived entries matching filter ordered by (archived_at DESC, id DESC).
func (d *DLQ) ListArchive(ctx context.Context, db DBTX, filter dlq.ArchiveFilter) ([]dlq.ArchiveEntry, error) { //nolint:gocritic // hugeParam: API value parameter
	if err := d.validateCall(ctx, db); err != nil {
		return nil, err
	}
	if err := filter.Validate(); err != nil {
		return nil, err
	}

	limit := filter.Limit
	if limit == 0 {
		limit = dlq.DefaultListLimit
	}

	whereClause, args := buildArchiveWhere(&filter)
	args = append(args, limit, filter.Offset)
	limitIdx := len(args) - 1
	offsetIdx := len(args)

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable; WHERE clauses use static placeholders
	query := fmt.Sprintf(`
		SELECT %s
		FROM %s
		%s
		ORDER BY archived_at DESC, id DESC
		LIMIT $%d OFFSET $%d
	`, archiveColumns, d.archiveTable, whereClause, limitIdx, offsetIdx)

	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list dlq archive entries: %w", err)
	}
	defer rows.Close()

	entries := make([]dlq.ArchiveEntry, 0)
	for rows.Next() {
		entry, scanErr := scanArchiveEntry(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan dlq archive entry: %w", scanErr)
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate dlq archive entries: %w", err)
	}
	return entries, nil
}

// Stats returns aggregate pending/redriving counts per queue and across all queues.
func (d *DLQ) Stats(ctx context.Context, db DBTX) (dlq.Stats, error) {
	if err := d.validateCall(ctx, db); err != nil {
		return dlq.Stats{}, err
	}

	//nolint:gosec // G201: table identifier validated by pgident.ParseTable
	query := fmt.Sprintf(`
		SELECT
			queue,
			COUNT(*) FILTER (WHERE status = 'pending') AS pending,
			COUNT(*) FILTER (WHERE status = 'redriving') AS redriving,
			MIN(created_at) FILTER (WHERE status = 'pending') AS oldest_pending_at
		FROM %s
		GROUP BY queue
		ORDER BY queue ASC
	`, d.entriesTable)

	rows, err := db.Query(ctx, query)
	if err != nil {
		return dlq.Stats{}, fmt.Errorf("query dlq stats: %w", err)
	}
	defer rows.Close()

	stats := dlq.Stats{
		Queues: make([]dlq.QueueStats, 0),
	}
	for rows.Next() {
		var qs dlq.QueueStats
		if scanErr := rows.Scan(&qs.Queue, &qs.Pending, &qs.Redriving, &qs.OldestPendingAt); scanErr != nil {
			return dlq.Stats{}, fmt.Errorf("scan dlq queue stats: %w", scanErr)
		}
		stats.TotalPending += qs.Pending
		stats.TotalRedriving += qs.Redriving
		stats.Queues = append(stats.Queues, qs)
	}
	if err := rows.Err(); err != nil {
		return dlq.Stats{}, fmt.Errorf("iterate dlq stats: %w", err)
	}
	return stats, nil
}

func buildListWhere(filter *dlq.ListFilter) (where string, args []any) {
	clauses := make([]string, 0, 7)
	args = make([]any, 0, 9)

	addClause := func(expr string, val any) {
		args = append(args, val)
		clauses = append(clauses, fmt.Sprintf(expr, len(args)))
	}

	if filter.Queue != "" {
		addClause("queue = $%d", filter.Queue)
	}
	if filter.Status != "" {
		addClause("status = $%d", string(filter.Status))
	}
	if filter.ErrorClass != "" {
		addClause("error_class = $%d", string(filter.ErrorClass))
	}
	if filter.OriginalID != "" {
		addClause("original_id = $%d", filter.OriginalID)
	}
	if filter.SubjectID != "" {
		addClause("subject_id = $%d", filter.SubjectID)
	}
	if filter.CreatedAfter != nil {
		addClause("created_at >= $%d", filter.CreatedAfter.UTC())
	}
	if filter.CreatedBefore != nil {
		addClause("created_at <= $%d", filter.CreatedBefore.UTC())
	}

	if len(clauses) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(clauses, " AND "), args
}

func buildArchiveWhere(filter *dlq.ArchiveFilter) (where string, args []any) {
	clauses := make([]string, 0, 7)
	args = make([]any, 0, 9)

	addClause := func(expr string, val any) {
		args = append(args, val)
		clauses = append(clauses, fmt.Sprintf(expr, len(args)))
	}

	if filter.Queue != "" {
		addClause("queue = $%d", filter.Queue)
	}
	if filter.Outcome != "" {
		addClause("outcome = $%d", string(filter.Outcome))
	}
	if filter.ErrorClass != "" {
		addClause("error_class = $%d", string(filter.ErrorClass))
	}
	if filter.OriginalID != "" {
		addClause("original_id = $%d", filter.OriginalID)
	}
	if filter.SubjectID != "" {
		addClause("subject_id = $%d", filter.SubjectID)
	}
	if filter.ArchivedAfter != nil {
		addClause("archived_at >= $%d", filter.ArchivedAfter.UTC())
	}
	if filter.ArchivedBefore != nil {
		addClause("archived_at <= $%d", filter.ArchivedBefore.UTC())
	}

	if len(clauses) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(clauses, " AND "), args
}
