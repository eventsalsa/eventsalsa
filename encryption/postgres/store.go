package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/internal/cachectl"
)

// pgxConn represents any pgx database executor (*pgxpool.Pool, pgx.Tx, *pgx.Conn).
// It is strictly unexported to prevent leaking database abstraction details.
type pgxConn interface {
	Query(ctx context.Context, query string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, query string, args ...any) pgx.Row
	Exec(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error)
}

type txBeginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Config holds the schema and table names for the PostgreSQL keystore.
type Config struct {
	Schema string
	Table  string
}

const (
	// DefaultSchema is the default PostgreSQL schema for encryption keys.
	DefaultSchema = "infrastructure"
	// DefaultTable is the default PostgreSQL table name for encryption keys.
	DefaultTable = "encryption_keys"
)

// DefaultConfig returns the default PostgreSQL keystore configuration.
func DefaultConfig() Config {
	return Config{
		Schema: DefaultSchema,
		Table:  DefaultTable,
	}
}

// ApplyDefaults fills in the default schema and table names when omitted.
func ApplyDefaults(cfg Config) Config {
	if cfg.Schema == "" {
		cfg.Schema = DefaultSchema
	}
	if cfg.Table == "" {
		cfg.Table = DefaultTable
	}
	return cfg
}

// Store coordinates DEK generation, KEK-based wrapping, and persistence in PostgreSQL.
// It is a stateless service; all database operations require an explicit pgx connection.
type Store struct {
	env *envelope.Envelope
	cfg Config
}

// NewStore creates a new PostgreSQL keystore wired to the given envelope crypto engine.
func NewStore(env *envelope.Envelope, cfg Config) *Store {
	if env == nil {
		panic("postgres: envelope is required")
	}
	return &Store{
		env: env,
		cfg: ApplyDefaults(cfg),
	}
}

// fqtn returns the double-quoted fully qualified table name ("schema"."table").
func (s *Store) fqtn() string {
	return pgx.Identifier{s.cfg.Schema, s.cfg.Table}.Sanitize()
}

// tombstonesFQTN returns the double-quoted fully qualified erasure tombstone
// table name ("schema"."table_tombstones").
func (s *Store) tombstonesFQTN() string {
	return pgx.Identifier{s.cfg.Schema, s.cfg.Table + "_tombstones"}.Sanitize()
}

// CreateKey generates a new DEK via envelope, wraps it with the active KEK
// bound to (scope, scopeID, version=1) AAD, and inserts it into PostgreSQL.
// Returns ErrKeyDestroyed if the scope has been permanently destroyed via
// DestroyKeys, or ErrKeyExists if a key already exists for the scope.
func (s *Store) CreateKey(ctx context.Context, conn pgxConn, scope, scopeID string) (*encryption.EncryptedKey, error) {
	keyScope := encryption.KeyScope{
		Scope:      scope,
		ScopeID:    scopeID,
		KeyVersion: 1,
	}
	if err := keyScope.Validate(); err != nil {
		return nil, fmt.Errorf("postgres create key: %w", err)
	}

	destroyed, err := s.isDestroyed(ctx, conn, scope, scopeID)
	if err != nil {
		return nil, fmt.Errorf("postgres create key: check tombstone: %w", err)
	}
	if destroyed {
		return nil, encryption.ErrKeyDestroyed
	}

	_, err = s.GetActiveKey(ctx, conn, scope, scopeID)
	if err == nil {
		return nil, encryption.ErrKeyExists
	}
	if !errors.Is(err, encryption.ErrKeyNotFound) {
		return nil, fmt.Errorf("postgres create key: check existing: %w", err)
	}

	dek, err := s.env.GenerateDEK()
	if err != nil {
		return nil, fmt.Errorf("postgres create key: %w", err)
	}
	defer encryption.ZeroBytes(dek)

	var pending cachectl.PendingPut
	kekID, encDEK, err := s.env.WrapDEK(cachectl.WithDeferredPut(ctx, &pending), keyScope, dek)
	if err != nil {
		return nil, fmt.Errorf("postgres create key: %w", err)
	}

	var key *encryption.EncryptedKey
	committed, err := s.withScopeTx(ctx, conn, scope, scopeID, func(txConn pgxConn) error {
		destroyed, checkErr := s.isDestroyed(ctx, txConn, scope, scopeID)
		if checkErr != nil {
			return fmt.Errorf("postgres create key: check tombstone: %w", checkErr)
		}
		if destroyed {
			return encryption.ErrKeyDestroyed
		}

		query := fmt.Sprintf(`INSERT INTO %s (scope, scope_id, key_version, encrypted_dek, kek_id)
		VALUES ($1, $2, 1, $3, $4)
		ON CONFLICT DO NOTHING
		RETURNING scope, scope_id, key_version, encrypted_dek, kek_id, created_at, revoked_at`, s.fqtn()) //#nosec G201 -- fqtn is derived from trusted postgres.Config schema/table settings, not user input.

		created, scanErr := scanEncryptedKey(txConn.QueryRow(ctx, query, scope, scopeID, encDEK, kekID))
		if errors.Is(scanErr, encryption.ErrKeyNotFound) {
			return encryption.ErrKeyExists
		}
		if scanErr != nil {
			return fmt.Errorf("postgres create key: %w", scanErr)
		}
		key = created
		return nil
	})
	if err != nil {
		return nil, err
	}
	if committed {
		pending.Commit(dek)
	}
	return key, nil
}

// RotateKey generates a new DEK, wraps it with the active KEK bound to
// (scope, scopeID, current_version + 1) AAD, and atomically revokes the
// exact active key row read before wrapping while inserting the new version.
// Returns ErrKeyDestroyed if the scope has been permanently destroyed via
// DestroyKeys, ErrKeyNotFound if no active key exists (or all keys were deleted
// before the update ran), or ErrKeyConflict if the scope's key state changed
// concurrently before the rotation acquired the scope lock.
func (s *Store) RotateKey(ctx context.Context, conn pgxConn, scope, scopeID string) (*encryption.EncryptedKey, error) {
	if scope == "" {
		return nil, fmt.Errorf("postgres rotate key: scope is required: %w", encryption.ErrInvalidConfig)
	}
	if scopeID == "" {
		return nil, fmt.Errorf("postgres rotate key: scope ID is required: %w", encryption.ErrInvalidConfig)
	}

	destroyed, err := s.isDestroyed(ctx, conn, scope, scopeID)
	if err != nil {
		return nil, fmt.Errorf("postgres rotate key: check tombstone: %w", err)
	}
	if destroyed {
		return nil, fmt.Errorf("postgres rotate key: %w", encryption.ErrKeyDestroyed)
	}

	current, err := s.GetActiveKey(ctx, conn, scope, scopeID)
	if err != nil {
		return nil, fmt.Errorf("postgres rotate key: get active: %w", err)
	}

	nextVersion := current.KeyVersion + 1
	nextScope := encryption.KeyScope{
		Scope:      scope,
		ScopeID:    scopeID,
		KeyVersion: nextVersion,
	}

	dek, err := s.env.GenerateDEK()
	if err != nil {
		return nil, fmt.Errorf("postgres rotate key: %w", err)
	}
	defer encryption.ZeroBytes(dek)

	var pending cachectl.PendingPut
	kekID, encDEK, err := s.env.WrapDEK(cachectl.WithDeferredPut(ctx, &pending), nextScope, dek)
	if err != nil {
		return nil, fmt.Errorf("postgres rotate key: %w", err)
	}

	var key *encryption.EncryptedKey
	committed, err := s.withScopeTx(ctx, conn, scope, scopeID, func(txConn pgxConn) error {
		rotated, rotateErr := s.rotateKeyInTx(ctx, txConn, current, nextVersion, encDEK, kekID)
		if rotateErr != nil {
			return rotateErr
		}
		key = rotated
		return nil
	})
	if err != nil {
		return nil, err
	}
	if committed {
		pending.Commit(dek)
	}
	return key, nil
}

func (s *Store) rotateKeyInTx(ctx context.Context, txConn pgxConn, current *encryption.EncryptedKey, nextVersion int, encDEK []byte, kekID string) (*encryption.EncryptedKey, error) {
	destroyed, err := s.isDestroyed(ctx, txConn, current.Scope, current.ScopeID)
	if err != nil {
		return nil, fmt.Errorf("postgres rotate key: check tombstone: %w", err)
	}
	if destroyed {
		return nil, fmt.Errorf("postgres rotate key: %w", encryption.ErrKeyDestroyed)
	}

	fqtn := s.fqtn()
	query := fmt.Sprintf(`WITH revoked AS (
		UPDATE %s
		SET revoked_at = GREATEST(clock_timestamp(), created_at)
		WHERE scope = $1 AND scope_id = $2 AND key_version = $3
			AND revoked_at IS NULL
			AND created_at = $4
			AND encrypted_dek = $5
			AND kek_id = $6
		RETURNING key_version
	)
	INSERT INTO %s (scope, scope_id, key_version, encrypted_dek, kek_id)
	SELECT $1, $2, $7, $8, $9
	FROM revoked
	RETURNING scope, scope_id, key_version, encrypted_dek, kek_id, created_at, revoked_at`, fqtn, fqtn) //#nosec G201 -- fqtn is derived from trusted postgres.Config schema/table settings, not user input.

	rotated, scanErr := scanEncryptedKey(txConn.QueryRow(
		ctx, query,
		current.Scope, current.ScopeID, current.KeyVersion,
		current.CreatedAt, current.EncryptedDEK, current.KEKID,
		nextVersion, encDEK, kekID,
	))
	if errors.Is(scanErr, encryption.ErrKeyNotFound) {
		return nil, s.resolveRotateMiss(ctx, txConn, current.Scope, current.ScopeID, current.KeyVersion)
	}
	if scanErr != nil {
		return nil, fmt.Errorf("postgres rotate key: %w", scanErr)
	}
	return rotated, nil
}

func (s *Store) resolveRotateMiss(ctx context.Context, conn pgxConn, scope, scopeID string, expectedVersion int) error {
	existsQuery := fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s WHERE scope = $1 AND scope_id = $2)`, s.fqtn()) //#nosec G201 -- fqtn is derived from trusted postgres.Config schema/table settings, not user input.
	var exists bool
	if err := conn.QueryRow(ctx, existsQuery, scope, scopeID).Scan(&exists); err != nil {
		return fmt.Errorf("postgres rotate key: check conflict: %w", err)
	}
	if exists {
		return fmt.Errorf("postgres rotate key: active key version %d changed concurrently: %w", expectedVersion, encryption.ErrKeyConflict)
	}
	return fmt.Errorf("postgres rotate key: %w", encryption.ErrKeyNotFound)
}

// GetActiveKey returns the active (non-revoked) key for the given scope.
func (s *Store) GetActiveKey(ctx context.Context, conn pgxConn, scope, scopeID string) (*encryption.EncryptedKey, error) {
	if scope == "" {
		return nil, fmt.Errorf("postgres get active key: scope is required: %w", encryption.ErrInvalidConfig)
	}
	if scopeID == "" {
		return nil, fmt.Errorf("postgres get active key: scope ID is required: %w", encryption.ErrInvalidConfig)
	}

	query := fmt.Sprintf(`SELECT scope, scope_id, key_version, encrypted_dek, kek_id, created_at, revoked_at
		FROM %s
		WHERE scope = $1 AND scope_id = $2 AND revoked_at IS NULL
		ORDER BY key_version DESC
		LIMIT 1`, s.fqtn()) //#nosec G201 -- fqtn is derived from trusted postgres.Config schema/table settings, not user input.

	return scanEncryptedKey(conn.QueryRow(ctx, query, scope, scopeID))
}

// GetKey returns a specific key version for the given scope.
func (s *Store) GetKey(ctx context.Context, conn pgxConn, scope, scopeID string, version int) (*encryption.EncryptedKey, error) {
	if scope == "" {
		return nil, fmt.Errorf("postgres get key: scope is required: %w", encryption.ErrInvalidConfig)
	}
	if scopeID == "" {
		return nil, fmt.Errorf("postgres get key: scope ID is required: %w", encryption.ErrInvalidConfig)
	}
	if version <= 0 {
		return nil, fmt.Errorf("postgres get key: key version must be positive, got %d: %w", version, encryption.ErrInvalidConfig)
	}

	query := fmt.Sprintf(`SELECT scope, scope_id, key_version, encrypted_dek, kek_id, created_at, revoked_at
		FROM %s
		WHERE scope = $1 AND scope_id = $2 AND key_version = $3`, s.fqtn()) //#nosec G201 -- fqtn is derived from trusted postgres.Config schema/table settings, not user input.

	return scanEncryptedKey(conn.QueryRow(ctx, query, scope, scopeID, version))
}

// RevokeKeys marks all active keys for the given scope as revoked,
// except the highest version (the current active key).
func (s *Store) RevokeKeys(ctx context.Context, conn pgxConn, scope, scopeID string) error {
	if scope == "" {
		return fmt.Errorf("postgres revoke keys: scope is required: %w", encryption.ErrInvalidConfig)
	}
	if scopeID == "" {
		return fmt.Errorf("postgres revoke keys: scope ID is required: %w", encryption.ErrInvalidConfig)
	}

	fqtn := s.fqtn()
	query := fmt.Sprintf(`UPDATE %s SET revoked_at = GREATEST(clock_timestamp(), created_at)
		WHERE scope = $1 AND scope_id = $2 AND revoked_at IS NULL
		AND key_version < (
			SELECT MAX(key_version) FROM %s
			WHERE scope = $1 AND scope_id = $2
		)`, fqtn, fqtn) //#nosec G201 -- fqtn is derived from trusted postgres.Config schema/table settings, not user input.

	_, err := conn.Exec(ctx, query, scope, scopeID)
	return err
}

// DestroyKeys records an erasure tombstone and permanently deletes all keys for
// the given scope (GDPR crypto-shredding). Subsequent GetKey and GetActiveKey
// calls return ErrKeyNotFound, while CreateKey and RotateKey return
// ErrKeyDestroyed so wiped keys cannot be resurrected. For reusable or
// operational scopes that may be recreated later, use DeleteKeys instead.
//
// Calling DestroyKeys on a scope that has no keys yet still records a tombstone
// to prevent delayed or out-of-order writes from creating keys after erasure.
// Repeated calls are idempotent and preserve the original destroyed_at value.
//
// If the application wraps its keyring in kek.CachingKeyring, call
// cachedKeyring.Invalidate() after DestroyKeys returns (or after the caller's
// pgx.Tx commits) to scrub any cached plaintext DEK immediately.
func (s *Store) DestroyKeys(ctx context.Context, conn pgxConn, scope, scopeID string) error {
	if scope == "" {
		return fmt.Errorf("postgres destroy keys: scope is required: %w", encryption.ErrInvalidConfig)
	}
	if scopeID == "" {
		return fmt.Errorf("postgres destroy keys: scope ID is required: %w", encryption.ErrInvalidConfig)
	}

	_, err := s.withScopeTx(ctx, conn, scope, scopeID, func(txConn pgxConn) error {
		tombstoneQuery := fmt.Sprintf(`INSERT INTO %s (scope, scope_id)
			VALUES ($1, $2)
			ON CONFLICT (scope, scope_id) DO NOTHING`, s.tombstonesFQTN()) //#nosec G201 -- tombstonesFQTN is derived from trusted postgres.Config schema/table settings, not user input.

		if _, err := txConn.Exec(ctx, tombstoneQuery, scope, scopeID); err != nil {
			return fmt.Errorf("postgres destroy keys: record tombstone: %w", err)
		}

		deleteQuery := fmt.Sprintf(`DELETE FROM %s
			WHERE scope = $1 AND scope_id = $2`, s.fqtn()) //#nosec G201 -- fqtn is derived from trusted postgres.Config schema/table settings, not user input.

		if _, err := txConn.Exec(ctx, deleteQuery, scope, scopeID); err != nil {
			return fmt.Errorf("postgres destroy keys: delete keys: %w", err)
		}
		return nil
	})
	return err
}

// DeleteKeys permanently deletes all key rows for the given scope without
// recording an erasure tombstone. Use DeleteKeys for reusable or operational
// scopes (such as API tokens or ephemeral tenants) where CreateKey may be
// called again later for the same (scope, scopeID); old ciphertexts encrypted
// under deleted DEKs remain permanently unreadable.
//
// DeleteKeys never removes an existing tombstone created by DestroyKeys—once a
// scope has been destroyed, subsequent CreateKey and RotateKey calls continue
// returning ErrKeyDestroyed.
//
// If the application wraps its keyring in kek.CachingKeyring, call
// cachedKeyring.Invalidate() after DeleteKeys returns (or after the caller's
// pgx.Tx commits) to scrub any cached plaintext DEK immediately.
func (s *Store) DeleteKeys(ctx context.Context, conn pgxConn, scope, scopeID string) error {
	if scope == "" {
		return fmt.Errorf("postgres delete keys: scope is required: %w", encryption.ErrInvalidConfig)
	}
	if scopeID == "" {
		return fmt.Errorf("postgres delete keys: scope ID is required: %w", encryption.ErrInvalidConfig)
	}

	_, err := s.withScopeTx(ctx, conn, scope, scopeID, func(txConn pgxConn) error {
		deleteQuery := fmt.Sprintf(`DELETE FROM %s
			WHERE scope = $1 AND scope_id = $2`, s.fqtn()) //#nosec G201 -- fqtn is derived from trusted postgres.Config schema/table settings, not user input.

		if _, err := txConn.Exec(ctx, deleteQuery, scope, scopeID); err != nil {
			return fmt.Errorf("postgres delete keys: %w", err)
		}
		return nil
	})
	return err
}

// IsDestroyed reports whether an erasure tombstone exists for the given
// (scope, scopeID). It allows secondary-aggregate writes to fail early with
// encryption.ErrKeyDestroyed without querying the internal tombstone table
// directly.
//
// Unlike GetActiveKey and GetKey—which remain tombstone-free for hot-path read
// performance and return encryption.ErrKeyNotFound after DestroyKeys—IsDestroyed
// queries the tombstone table directly. It returns (false, nil) for active,
// missing, or DeleteKeys-deleted scopes, and (true, nil) after DestroyKeys
// (including when DestroyKeys was called on an empty scope). When conn is a
// pgx.Tx, IsDestroyed observes uncommitted tombstones written in that
// transaction.
func (s *Store) IsDestroyed(ctx context.Context, conn pgxConn, scope, scopeID string) (bool, error) {
	if scope == "" {
		return false, fmt.Errorf("postgres is destroyed: scope is required: %w", encryption.ErrInvalidConfig)
	}
	if scopeID == "" {
		return false, fmt.Errorf("postgres is destroyed: scope ID is required: %w", encryption.ErrInvalidConfig)
	}
	return s.isDestroyed(ctx, conn, scope, scopeID)
}

func (s *Store) withScopeTx(ctx context.Context, conn pgxConn, scope, scopeID string, fn func(pgxConn) error) (committed bool, err error) {
	if _, isTx := conn.(pgx.Tx); !isTx {
		if beginner, ok := conn.(txBeginner); ok {
			tx, err := beginner.Begin(ctx)
			if err != nil {
				return false, err
			}
			defer tx.Rollback(ctx) //nolint:errcheck // Best-effort cleanup; commit path handles the success case explicitly.

			if err := s.lockScope(ctx, tx, scope, scopeID); err != nil {
				return false, err
			}
			if err := fn(tx); err != nil {
				return false, err
			}
			if err := tx.Commit(ctx); err != nil {
				return false, err
			}
			return true, nil
		}
	}

	if err := s.lockScope(ctx, conn, scope, scopeID); err != nil {
		return false, err
	}
	return false, fn(conn)
}

func (s *Store) lockScope(ctx context.Context, conn pgxConn, scope, scopeID string) error {
	_, err := conn.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", scopeLockKey(s.fqtn(), scope, scopeID))
	return err
}

func (s *Store) isDestroyed(ctx context.Context, conn pgxConn, scope, scopeID string) (bool, error) {
	query := fmt.Sprintf(`SELECT 1 FROM %s WHERE scope = $1 AND scope_id = $2`, s.tombstonesFQTN()) //#nosec G201 -- tombstonesFQTN is derived from trusted postgres.Config schema/table settings, not user input.

	var exists int
	err := conn.QueryRow(ctx, query, scope, scopeID).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func scopeLockKey(fqtn, scope, scopeID string) string {
	buf := make([]byte, 0, len(fqtn)+len(scope)+len(scopeID)+24)
	buf = strconv.AppendInt(buf, int64(len(fqtn)), 10)
	buf = append(buf, ':')
	buf = append(buf, fqtn...)
	buf = append(buf, '|')
	buf = strconv.AppendInt(buf, int64(len(scope)), 10)
	buf = append(buf, ':')
	buf = append(buf, scope...)
	buf = append(buf, '|')
	buf = strconv.AppendInt(buf, int64(len(scopeID)), 10)
	buf = append(buf, ':')
	buf = append(buf, scopeID...)
	return string(buf)
}

// ActiveKeyVersion returns the version number of the active key for the given scope.
func (s *Store) ActiveKeyVersion(ctx context.Context, conn pgxConn, scope, scopeID string) (int, error) {
	if scope == "" {
		return 0, fmt.Errorf("postgres active key version: scope is required: %w", encryption.ErrInvalidConfig)
	}
	if scopeID == "" {
		return 0, fmt.Errorf("postgres active key version: scope ID is required: %w", encryption.ErrInvalidConfig)
	}

	k, err := s.GetActiveKey(ctx, conn, scope, scopeID)
	if err != nil {
		return 0, err
	}
	return k.KeyVersion, nil
}

func scanEncryptedKey(row pgx.Row) (*encryption.EncryptedKey, error) {
	var k encryption.EncryptedKey
	err := row.Scan(
		&k.Scope, &k.ScopeID, &k.KeyVersion, &k.EncryptedDEK,
		&k.KEKID, &k.CreatedAt, &k.RevokedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, encryption.ErrKeyNotFound
	}
	if err != nil {
		return nil, err
	}
	return &k, nil
}
