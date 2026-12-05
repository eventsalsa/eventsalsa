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
// default table names preserve LeaderLockKey for backward compatibility; custom
// or non-public schema-qualified tables receive a distinct FNV-1a derived key.
func DeriveLeaderLockKey(instancesTable, assignmentsTable, checkpointsTable string) int64 {
	instances := normalizeLeaderTableName(instancesTable, DefaultInstancesTable)
	assignments := normalizeLeaderTableName(assignmentsTable, DefaultAssignmentsTable)
	checkpoints := normalizeLeaderTableName(checkpointsTable, DefaultCheckpointsTable)

	if instances == "public."+DefaultInstancesTable &&
		assignments == "public."+DefaultAssignmentsTable &&
		checkpoints == "public."+DefaultCheckpointsTable {
		return LeaderLockKey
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

	return int64(masked)
}

func normalizeLeaderTableName(tableName, defaultTableName string) string {
	resolved := strings.TrimSpace(resolveTableName(tableName, defaultTableName))
	if !strings.Contains(resolved, ".") {
		return "public." + resolved
	}

	return resolved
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
