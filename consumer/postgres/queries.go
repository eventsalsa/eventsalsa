package postgres

import (
	"context"
	"errors"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// ErrEmptyTableName indicates that a table name argument is empty or whitespace.
var ErrEmptyTableName = errors.New("table name is empty")

// DB abstracts pgxpool.Pool and pgxpool.Conn for executing queries.
type DB interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Default table names for consumer infrastructure metadata.
const (
	DefaultInstancesTable    = "consumer_instances"
	DefaultAssignmentsTable  = "consumer_assignments"
	DefaultCheckpointsTable  = "consumer_checkpoints"
	DefaultLeaderLeasesTable = "consumer_leader_leases"
)

func validateTableName(tableName string) (string, error) {
	trimmed := strings.TrimSpace(tableName)
	if trimmed == "" {
		return "", ErrEmptyTableName
	}

	return trimmed, nil
}

func pgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
