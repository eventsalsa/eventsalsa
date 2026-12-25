package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// ErrLeaseNotHeld indicates that an instance no longer holds an active leader lease.
var ErrLeaseNotHeld = errors.New("leader lease not held")

// AssertLeaseHeld verifies inside tx that instanceID currently holds an unexpired
// leadership lease and locks the lease row for the remainder of the transaction so
// another instance cannot take over until tx finishes.
func AssertLeaseHeld(ctx context.Context, tx pgx.Tx, table string, instanceID uuid.UUID) error {
	table, err := validateTableName(table)
	if err != nil {
		return fmt.Errorf("verify leader lease for %s: %w", instanceID, err)
	}

	// clock_timestamp() observes elapsed wall-clock time even if tx began before expiry.
	//nolint:gosec // G201: table name comes from trusted configuration.
	query := fmt.Sprintf(`
		SELECT 1
		FROM %s
		WHERE lease_key = 'leader'
		  AND leader_id = $1
		  AND expires_at >= clock_timestamp()
		FOR UPDATE
	`, table)

	var held int
	if err := tx.QueryRow(ctx, query, pgUUID(instanceID)).Scan(&held); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("verify leader lease for %s: %w", instanceID, ErrLeaseNotHeld)
		}
		return fmt.Errorf("verify leader lease for %s: %w", instanceID, err)
	}

	return nil
}

// TryAcquireLease attempts to acquire or renew the leadership lease for the instance.
// It returns true if the lease was successfully acquired or renewed.
func TryAcquireLease(ctx context.Context, db DB, table string, instanceID uuid.UUID, leaseDuration time.Duration) (bool, error) {
	if leaseDuration < time.Microsecond {
		return false, fmt.Errorf("acquire lease for %s: leaseDuration must be at least 1µs (got %s)", instanceID, leaseDuration)
	}
	table, err := validateTableName(table)
	if err != nil {
		return false, fmt.Errorf("acquire lease for %s: %w", instanceID, err)
	}

	// We use INSERT ... ON CONFLICT DO UPDATE with an alias 'target' to ensure safety
	// and compatibility with schema-qualified names.
	//nolint:gosec // Table name is resolved from configuration.
	query := fmt.Sprintf(`
		INSERT INTO %s AS target (lease_key, leader_id, expires_at, updated_at)
		VALUES ('leader', $1, NOW() + $2 * INTERVAL '1 microsecond', NOW())
		ON CONFLICT (lease_key) DO UPDATE
		SET leader_id = EXCLUDED.leader_id,
		    expires_at = EXCLUDED.expires_at,
		    updated_at = NOW()
		WHERE target.leader_id = EXCLUDED.leader_id
		   OR target.leader_id IS NULL
		   OR target.expires_at < NOW()
	`, table)

	res, err := db.Exec(ctx, query, pgUUID(instanceID), leaseDuration.Microseconds())
	if err != nil {
		return false, fmt.Errorf("execute acquire lease for %s: %w", instanceID, err)
	}

	affected := res.RowsAffected()
	return affected == 1, nil
}

// ReleaseLease voluntarily releases the leadership lease by expiring it and setting
// the leader ID to NULL.
func ReleaseLease(ctx context.Context, db DB, table string, instanceID uuid.UUID) error {
	table, err := validateTableName(table)
	if err != nil {
		return fmt.Errorf("release lease for %s: %w", instanceID, err)
	}

	//nolint:gosec // Table name is resolved from configuration.
	query := fmt.Sprintf(`
		UPDATE %s
		SET leader_id = NULL,
		    expires_at = NOW() - INTERVAL '1 minute',
		    updated_at = NOW()
		WHERE lease_key = 'leader' AND leader_id = $1
	`, table)

	cmdTag, err := db.Exec(ctx, query, pgUUID(instanceID))
	if err != nil {
		return fmt.Errorf("release lease for %s: %w", instanceID, err)
	}
	if cmdTag.RowsAffected() == 0 {
		return fmt.Errorf("release lease for %s: %w", instanceID, ErrLeaseNotHeld)
	}

	return nil
}

// GetLease retrieves the current leader ID and expiration time from the lease table.
func GetLease(ctx context.Context, db DB, table string) (uuid.UUID, time.Time, error) {
	table, err := validateTableName(table)
	if err != nil {
		return uuid.Nil(), time.Time{}, fmt.Errorf("get lease: %w", err)
	}

	//nolint:gosec // Table name is resolved from configuration.
	query := fmt.Sprintf(`
		SELECT leader_id, expires_at
		FROM %s
		WHERE lease_key = 'leader'
	`, table)

	var leaderID pgtype.UUID
	var expiresAt time.Time
	err = db.QueryRow(ctx, query).Scan(&leaderID, &expiresAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil(), time.Time{}, nil
		}
		return uuid.Nil(), time.Time{}, fmt.Errorf("get lease: %w", err)
	}

	if !leaderID.Valid {
		return uuid.Nil(), expiresAt, nil
	}
	return uuid.UUID(leaderID.Bytes), expiresAt, nil
}
