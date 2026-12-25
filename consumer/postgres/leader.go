package postgres

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// LeaderLockKey is the well-known advisory lock key used when the daemon uses
// default unqualified (or public-schema) consumer metadata tables.
const LeaderLockKey int64 = 7237492748123847

// DeriveLeaderLockKey returns a deterministic PostgreSQL advisory lock key scoped
// to the configured consumer metadata tables. Unqualified and "public."-qualified
// default table names preserve LeaderLockKey; custom or non-public schema-qualified
// tables receive a distinct FNV-1a derived key. Blank or whitespace table names
// return ErrEmptyTableName.
func DeriveLeaderLockKey(instancesTable, assignmentsTable, checkpointsTable string) (int64, error) {
	instances, err := normalizeLeaderTableName(instancesTable)
	if err != nil {
		return 0, fmt.Errorf("derive leader lock key: instances table: %w", err)
	}
	assignments, err := normalizeLeaderTableName(assignmentsTable)
	if err != nil {
		return 0, fmt.Errorf("derive leader lock key: assignments table: %w", err)
	}
	checkpoints, err := normalizeLeaderTableName(checkpointsTable)
	if err != nil {
		return 0, fmt.Errorf("derive leader lock key: checkpoints table: %w", err)
	}

	if instances == "public."+DefaultInstancesTable &&
		assignments == "public."+DefaultAssignmentsTable &&
		checkpoints == "public."+DefaultCheckpointsTable {
		return LeaderLockKey, nil
	}

	h := fnv.New64a()
	_, _ = h.Write([]byte("eventsalsa.consumer.leader.v1"))
	for _, table := range []string{instances, assignments, checkpoints} {
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(table))
	}

	masked := h.Sum64() & math.MaxInt64
	if masked == 0 || masked == uint64(LeaderLockKey) {
		masked ^= 1
	}

	return int64(masked), nil
}

func normalizeLeaderTableName(tableName string) (string, error) {
	resolved, err := validateTableName(tableName)
	if err != nil {
		return "", err
	}
	if !strings.Contains(resolved, ".") {
		return "public." + resolved, nil
	}

	return resolved, nil
}

// TryAcquireLeaderLock attempts to acquire the default leader advisory lock
// (non-blocking) on a dedicated connection. It returns true when the connection
// now holds the lock.
func TryAcquireLeaderLock(ctx context.Context, conn *pgxpool.Conn) (bool, error) {
	return TryAcquireLeaderLockWithKey(ctx, conn, LeaderLockKey)
}

// TryAcquireLeaderLockWithKey attempts to acquire the advisory lock identified by
// lockKey (non-blocking) on a dedicated connection.
func TryAcquireLeaderLockWithKey(ctx context.Context, conn *pgxpool.Conn, lockKey int64) (bool, error) {
	var acquired bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", lockKey).Scan(&acquired); err != nil {
		return false, fmt.Errorf("acquire leader advisory lock: %w", err)
	}

	return acquired, nil
}

// ReleaseLeaderLock releases the default leader advisory lock on a dedicated connection.
func ReleaseLeaderLock(ctx context.Context, conn *pgxpool.Conn) error {
	return ReleaseLeaderLockWithKey(ctx, conn, LeaderLockKey)
}

// ReleaseLeaderLockWithKey releases the advisory lock identified by lockKey on a
// dedicated connection.
func ReleaseLeaderLockWithKey(ctx context.Context, conn *pgxpool.Conn, lockKey int64) error {
	var released bool
	if err := conn.QueryRow(ctx, "SELECT pg_advisory_unlock($1)", lockKey).Scan(&released); err != nil {
		return fmt.Errorf("release leader advisory lock: %w", err)
	}
	if !released {
		return fmt.Errorf("release leader advisory lock: lock not held")
	}

	return nil
}
