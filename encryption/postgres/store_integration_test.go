//go:build integration

package postgres_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/cipher/aesgcm"
	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/kek"
	"eventsalsa.dev/encryption/kek/local"
	"eventsalsa.dev/encryption/postgres"
	"eventsalsa.dev/encryption/postgres/migrations"

	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

func setupPostgres(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()

	ctr, err := tcpostgres.Run(ctx, "postgres:16-alpine",
		tcpostgres.WithDatabase("test_encryption"),
		tcpostgres.WithUsername("test"),
		tcpostgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(30*time.Second),
		),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() {
		if err := ctr.Terminate(ctx); err != nil {
			t.Logf("terminate container: %v", err)
		}
	})

	connStr, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("connection string: %v", err)
	}

	db, err := pgxpool.New(ctx, connStr)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	// Create schema and apply migration.
	if _, err := db.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS infrastructure"); err != nil {
		t.Fatalf("create schema: %v", err)
	}

	migration, err := migrations.SQL(postgres.DefaultConfig())
	if err != nil {
		t.Fatalf("render migrations: %v", err)
	}
	if _, err := db.Exec(ctx, migration); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	return db
}

func setupTestStore(t *testing.T) (*postgres.Store, *envelope.Envelope) {
	t.Helper()
	c := aesgcm.New()
	key := makeSystemKey(1)
	keyring, err := local.NewKeyringFromMap(map[string][]byte{"kek-1": key}, "kek-1")
	if err != nil {
		t.Fatalf("NewKeyringFromMap: %v", err)
	}
	env := envelope.New(keyring, c)
	return postgres.NewStore(env, postgres.Config{}), env
}

func mustStoreRawEncryptedKey(t *testing.T, ctx context.Context, pool *pgxpool.Pool, c *aesgcm.Cipher, kekBytes []byte, kekID, scope, scopeID string, version int, dek []byte) {
	t.Helper()

	keyScope := encryption.KeyScope{Scope: scope, ScopeID: scopeID, KeyVersion: version}
	encryptedDEK, err := c.Encrypt(kekBytes, dek, keyScope.AAD())
	if err != nil {
		t.Fatalf("encrypt DEK: %v", err)
	}
	query := "INSERT INTO infrastructure.encryption_keys (scope, scope_id, key_version, encrypted_dek, kek_id) VALUES ($1, $2, $3, $4, $5)"
	if _, err := pool.Exec(ctx, query, scope, scopeID, version, encryptedDEK, kekID); err != nil {
		t.Fatalf("insert raw key fixture: %v", err)
	}
}

func mustDecryptDEK(t *testing.T, c *aesgcm.Cipher, kekBytes []byte, key *encryption.EncryptedKey) []byte {
	t.Helper()

	dek, err := c.Decrypt(kekBytes, key.EncryptedDEK, key.KeyScope().AAD())
	if err != nil {
		t.Fatalf("decrypt DEK: %v", err)
	}
	return dek
}

// ---------------------------------------------------------------------------
// Basic CRUD & Lifecycle
// ---------------------------------------------------------------------------

func TestCreateAndGetActiveKey(t *testing.T) {
	db := setupPostgres(t)
	store, env := setupTestStore(t)
	ctx := context.Background()

	created, err := store.CreateKey(ctx, db, "user", "u-1")
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if created.KeyVersion != 1 {
		t.Fatalf("expected version 1, got %d", created.KeyVersion)
	}
	if created.KEKID != "kek-1" {
		t.Fatalf("expected kek-1, got %s", created.KEKID)
	}

	key, err := store.GetActiveKey(ctx, db, "user", "u-1")
	if err != nil {
		t.Fatalf("GetActiveKey: %v", err)
	}
	if key.KeyVersion != 1 {
		t.Fatalf("expected version 1, got %d", key.KeyVersion)
	}
	if key.KEKID != "kek-1" {
		t.Fatalf("expected kek-1, got %s", key.KEKID)
	}
	if key.RevokedAt != nil {
		t.Fatal("new key should not be revoked")
	}

	// Verify the DEK can be unwrapped and used by env
	ct, err := env.EncryptString(ctx, key, "hello world", []byte("greeting"))
	if err != nil {
		t.Fatalf("EncryptString with active key: %v", err)
	}
	pt, err := env.DecryptString(ctx, key, ct, []byte("greeting"))
	if err != nil {
		t.Fatalf("DecryptString: %v", err)
	}
	if pt != "hello world" {
		t.Fatalf("pt = %q, want %q", pt, "hello world")
	}
}

func TestRotateKey(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	v1, err := store.CreateKey(ctx, db, "secret", "s-1")
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if v1.KeyVersion != 1 {
		t.Fatalf("expected version 1, got %d", v1.KeyVersion)
	}

	v2, err := store.RotateKey(ctx, db, "secret", "s-1")
	if err != nil {
		t.Fatalf("RotateKey: %v", err)
	}
	if v2.KeyVersion != 2 {
		t.Fatalf("expected version 2, got %d", v2.KeyVersion)
	}

	// Active key is v2
	active, err := store.GetActiveKey(ctx, db, "secret", "s-1")
	if err != nil {
		t.Fatalf("GetActiveKey: %v", err)
	}
	if active.KeyVersion != 2 {
		t.Fatalf("expected active version 2, got %d", active.KeyVersion)
	}

	// v1 is revoked
	k1, err := store.GetKey(ctx, db, "secret", "s-1", 1)
	if err != nil {
		t.Fatalf("GetKey v1: %v", err)
	}
	if k1.RevokedAt == nil {
		t.Fatal("v1 should be revoked")
	}
}

func TestGetKeyByVersion(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	_, _ = store.CreateKey(ctx, db, "s", "id")
	_, _ = store.RotateKey(ctx, db, "s", "id")

	k1, err := store.GetKey(ctx, db, "s", "id", 1)
	if err != nil {
		t.Fatalf("GetKey v1: %v", err)
	}
	if k1.KeyVersion != 1 {
		t.Fatalf("expected version 1, got %d", k1.KeyVersion)
	}

	k2, err := store.GetKey(ctx, db, "s", "id", 2)
	if err != nil {
		t.Fatalf("GetKey v2: %v", err)
	}
	if k2.KeyVersion != 2 {
		t.Fatalf("expected version 2, got %d", k2.KeyVersion)
	}
}

func TestGetActiveKey_NotFound(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	_, err := store.GetActiveKey(ctx, db, "no", "key")
	if !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("expected ErrKeyNotFound, got %v", err)
	}
}

func TestGetKey_NotFound(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	_, err := store.GetKey(ctx, db, "no", "key", 1)
	if !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("expected ErrKeyNotFound, got %v", err)
	}
}

func TestRevokeKeys_PreservesHighestVersion(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	_, _ = store.CreateKey(ctx, db, "s", "id")
	_, _ = store.RotateKey(ctx, db, "s", "id")
	_, _ = store.RotateKey(ctx, db, "s", "id")

	if err := store.RevokeKeys(ctx, db, "s", "id"); err != nil {
		t.Fatalf("RevokeKeys: %v", err)
	}

	// Highest version should still be active.
	active, err := store.GetActiveKey(ctx, db, "s", "id")
	if err != nil {
		t.Fatalf("GetActiveKey after revoke: %v", err)
	}
	if active.KeyVersion != 3 {
		t.Fatalf("expected active version 3, got %d", active.KeyVersion)
	}

	// Older versions should be revoked.
	for _, v := range []int{1, 2} {
		k, err := store.GetKey(ctx, db, "s", "id", v)
		if err != nil {
			t.Fatalf("GetKey v%d: %v", v, err)
		}
		if k.RevokedAt == nil {
			t.Fatalf("version %d should be revoked", v)
		}
	}
}

func TestRevokeKeys_SingleKeyNotRevoked(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	_, _ = store.CreateKey(ctx, db, "s", "only")

	if err := store.RevokeKeys(ctx, db, "s", "only"); err != nil {
		t.Fatalf("RevokeKeys: %v", err)
	}

	active, err := store.GetActiveKey(ctx, db, "s", "only")
	if err != nil {
		t.Fatalf("GetActiveKey: %v", err)
	}
	if active.KeyVersion != 1 {
		t.Fatalf("expected version 1, got %d", active.KeyVersion)
	}
}

func TestRevokeKeys_NoKeysIsNoop(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	if err := store.RevokeKeys(ctx, db, "empty", "scope"); err != nil {
		t.Fatalf("RevokeKeys on empty scope: %v", err)
	}
}

func TestDestroyKeys(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	_, _ = store.CreateKey(ctx, db, "s", "id")
	_, _ = store.RotateKey(ctx, db, "s", "id")

	if err := store.DestroyKeys(ctx, db, "s", "id"); err != nil {
		t.Fatalf("DestroyKeys: %v", err)
	}

	_, err := store.GetActiveKey(ctx, db, "s", "id")
	if !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("expected ErrKeyNotFound after destroy, got %v", err)
	}

	_, err = store.GetKey(ctx, db, "s", "id", 1)
	if !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("expected ErrKeyNotFound for v1 after destroy, got %v", err)
	}

	var firstDestroyedAt time.Time
	if err := db.QueryRow(ctx,
		"SELECT destroyed_at FROM infrastructure.encryption_keys_tombstones WHERE scope = 's' AND scope_id = 'id'",
	).Scan(&firstDestroyedAt); err != nil {
		t.Fatalf("expected tombstone row after destroy: %v", err)
	}

	// Repeating DestroyKeys is idempotent and preserves the original destroyed_at.
	time.Sleep(10 * time.Millisecond)
	if err := store.DestroyKeys(ctx, db, "s", "id"); err != nil {
		t.Fatalf("repeat DestroyKeys: %v", err)
	}
	var secondDestroyedAt time.Time
	if err := db.QueryRow(ctx,
		"SELECT destroyed_at FROM infrastructure.encryption_keys_tombstones WHERE scope = 's' AND scope_id = 'id'",
	).Scan(&secondDestroyedAt); err != nil {
		t.Fatalf("query tombstone after repeat destroy: %v", err)
	}
	if !secondDestroyedAt.Equal(firstDestroyedAt) {
		t.Fatalf("destroyed_at changed on repeat DestroyKeys: %v -> %v", firstDestroyedAt, secondDestroyedAt)
	}
}

func TestDestroyKeys_EmptyScopeWritesTombstone(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	if err := store.DestroyKeys(ctx, db, "empty", "scope"); err != nil {
		t.Fatalf("DestroyKeys on empty scope: %v", err)
	}

	if _, err := store.CreateKey(ctx, db, "empty", "scope"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("CreateKey after destroying empty scope: err = %v, want ErrKeyDestroyed", err)
	}
	if _, err := store.RotateKey(ctx, db, "empty", "scope"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("RotateKey after destroying empty scope: err = %v, want ErrKeyDestroyed", err)
	}
	if _, err := store.GetActiveKey(ctx, db, "empty", "scope"); !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("GetActiveKey after destroying empty scope: err = %v, want ErrKeyNotFound", err)
	}
}

func TestScopeIsolation(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	_, _ = store.CreateKey(ctx, db, "scope-a", "id-1")
	_, _ = store.CreateKey(ctx, db, "scope-b", "id-1")

	a, _ := store.GetActiveKey(ctx, db, "scope-a", "id-1")
	b, _ := store.GetActiveKey(ctx, db, "scope-b", "id-1")

	if a.Scope != "scope-a" || b.Scope != "scope-b" {
		t.Fatalf("scopes mismatch: %s vs %s", a.Scope, b.Scope)
	}

	if err := store.DestroyKeys(ctx, db, "scope-a", "id-1"); err != nil {
		t.Fatalf("DestroyKeys scope-a/id-1: %v", err)
	}
	_, err := store.GetActiveKey(ctx, db, "scope-a", "id-1")
	if !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("scope-a/id-1 should be destroyed")
	}
	if _, err := store.CreateKey(ctx, db, "scope-a", "id-1"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("CreateKey on destroyed scope-a/id-1: err = %v, want ErrKeyDestroyed", err)
	}

	// Same scope, different scope_id must remain unaffected.
	if _, err := store.CreateKey(ctx, db, "scope-a", "id-2"); err != nil {
		t.Fatalf("CreateKey scope-a/id-2 should succeed: %v", err)
	}
	if _, err := store.RotateKey(ctx, db, "scope-a", "id-2"); err != nil {
		t.Fatalf("RotateKey scope-a/id-2 should succeed: %v", err)
	}

	// Different scope, same scope_id must remain unaffected.
	bAfter, err := store.GetActiveKey(ctx, db, "scope-b", "id-1")
	if err != nil {
		t.Fatalf("scope-b/id-1 should still exist: %v", err)
	}
	if bAfter.KeyVersion != 1 {
		t.Fatal("scope-b/id-1 key should be untouched")
	}
	if _, err := store.RotateKey(ctx, db, "scope-b", "id-1"); err != nil {
		t.Fatalf("RotateKey scope-b/id-1 should succeed: %v", err)
	}
}

func TestWithTx_Commit(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.CreateKey(ctx, tx, "tx", "commit"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	key, err := store.GetActiveKey(ctx, db, "tx", "commit")
	if err != nil {
		t.Fatalf("key should exist after commit: %v", err)
	}
	if key.KeyVersion != 1 {
		t.Fatalf("expected version 1, got %d", key.KeyVersion)
	}
}

func TestWithTx_Rollback(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}

	_, _ = store.CreateKey(ctx, tx, "tx", "rollback")
	_ = tx.Rollback(ctx)

	_, err = store.GetActiveKey(ctx, db, "tx", "rollback")
	if !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("expected ErrKeyNotFound after rollback, got %v", err)
	}
}

func TestWithTx_MultipleOperationsAtomic(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	_, _ = store.CreateKey(ctx, db, "tx", "atomic")

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.RotateKey(ctx, tx, "tx", "atomic"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	_ = tx.Rollback(ctx)

	active, err := store.GetActiveKey(ctx, db, "tx", "atomic")
	if err != nil {
		t.Fatalf("GetActiveKey: %v", err)
	}
	if active.KeyVersion != 1 {
		t.Fatalf("expected version 1 after rollback, got %d", active.KeyVersion)
	}
}

func TestCustomSchemaAndTable(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	if _, err := db.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS custom_schema"); err != nil {
		t.Fatal(err)
	}
	customSQL, err := migrations.SQL(postgres.Config{
		Schema: "custom_schema",
		Table:  "custom_keys",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, customSQL); err != nil {
		t.Fatal(err)
	}

	c := aesgcm.New()
	sysKey := makeSystemKey(1)
	keyring, err := local.NewKeyringFromMap(map[string][]byte{"kek-1": sysKey}, "kek-1")
	if err != nil {
		t.Fatal(err)
	}
	env := envelope.New(keyring, c)
	store := postgres.NewStore(env, postgres.Config{
		Schema: "custom_schema",
		Table:  "custom_keys",
	})

	if _, err := store.CreateKey(ctx, db, "s", "id"); err != nil {
		t.Fatalf("CreateKey with custom schema/table: %v", err)
	}

	key, err := store.GetActiveKey(ctx, db, "s", "id")
	if err != nil {
		t.Fatalf("GetActiveKey with custom schema/table: %v", err)
	}
	if key.KeyVersion != 1 {
		t.Fatalf("expected version 1, got %d", key.KeyVersion)
	}

	if err := store.DestroyKeys(ctx, db, "s", "id"); err != nil {
		t.Fatalf("DestroyKeys with custom schema/table: %v", err)
	}
	if _, err := store.CreateKey(ctx, db, "s", "id"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("CreateKey after DestroyKeys with custom schema/table: err = %v, want ErrKeyDestroyed", err)
	}
	if _, err := store.RotateKey(ctx, db, "s", "id"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("RotateKey after DestroyKeys with custom schema/table: err = %v, want ErrKeyDestroyed", err)
	}

	var customTombstones, defaultTombstones int
	if err := db.QueryRow(ctx,
		"SELECT COUNT(*) FROM custom_schema.custom_keys_tombstones WHERE scope = 's' AND scope_id = 'id'",
	).Scan(&customTombstones); err != nil {
		t.Fatalf("count custom tombstones: %v", err)
	}
	if err := db.QueryRow(ctx,
		"SELECT COUNT(*) FROM infrastructure.encryption_keys_tombstones WHERE scope = 's' AND scope_id = 'id'",
	).Scan(&defaultTombstones); err != nil {
		t.Fatalf("count default tombstones: %v", err)
	}
	if customTombstones != 1 || defaultTombstones != 0 {
		t.Fatalf("tombstone counts = (custom:%d, default:%d), want (1, 0)", customTombstones, defaultTombstones)
	}
}

func TestCreateKey_AlreadyExists(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	_, err := store.CreateKey(ctx, db, "s", "id")
	if err != nil {
		t.Fatalf("first CreateKey: %v", err)
	}

	_, err = store.CreateKey(ctx, db, "s", "id")
	if !errors.Is(err, encryption.ErrKeyExists) {
		t.Fatalf("expected ErrKeyExists on duplicate CreateKey, got %v", err)
	}
}

func TestConcurrentCreateDifferentScopes(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	const n = 20
	var wg sync.WaitGroup
	errs := make([]error, n)

	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			scopeID := fmt.Sprintf("concurrent-%d", i)
			_, errs[i] = store.CreateKey(ctx, db, "conc", scopeID)
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
	}

	for i := 0; i < n; i++ {
		scopeID := fmt.Sprintf("concurrent-%d", i)
		if _, err := store.GetActiveKey(ctx, db, "conc", scopeID); err != nil {
			t.Fatalf("missing key for %s: %v", scopeID, err)
		}
	}
}

func TestMigrationIdempotent(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	migration, err := migrations.SQL(postgres.DefaultConfig())
	if err != nil {
		t.Fatalf("render migrations: %v", err)
	}

	if _, err := db.Exec(ctx, migration); err != nil {
		t.Fatalf("re-applying migration should be idempotent: %v", err)
	}
}

func TestMigrationUpgradeFrom001To002(t *testing.T) {
	db := setupPostgres(t)
	store, env := setupTestStore(t)
	ctx := context.Background()

	if _, err := db.Exec(ctx, "DROP TABLE IF EXISTS infrastructure.encryption_keys_tombstones, infrastructure.encryption_keys"); err != nil {
		t.Fatalf("reset tables: %v", err)
	}

	m1, err := migrations.FS.ReadFile("001_encryption_keys.sql")
	if err != nil {
		t.Fatalf("read 001 migration: %v", err)
	}
	if _, err := db.Exec(ctx, string(m1)); err != nil {
		t.Fatalf("apply 001 migration: %v", err)
	}

	// Simulate an existing v0.2.0 row created before 002 was applied.
	keyScope := encryption.KeyScope{Scope: "legacy", ScopeID: "u-1", KeyVersion: 1}
	dek := makeSystemKey(9)
	mustStoreRawEncryptedKey(t, ctx, db, aesgcm.New(), makeSystemKey(1), "kek-1", keyScope.Scope, keyScope.ScopeID, keyScope.KeyVersion, dek)

	m2, err := migrations.FS.ReadFile("002_encryption_keys_tombstones.sql")
	if err != nil {
		t.Fatalf("read 002 migration: %v", err)
	}
	if _, err := db.Exec(ctx, string(m2)); err != nil {
		t.Fatalf("apply 002 migration: %v", err)
	}

	key, err := store.GetActiveKey(ctx, db, "legacy", "u-1")
	if err != nil {
		t.Fatalf("GetActiveKey after upgrade: %v", err)
	}
	ct, err := env.EncryptString(ctx, key, "secret", nil)
	if err != nil {
		t.Fatalf("EncryptString after upgrade: %v", err)
	}
	pt, err := env.DecryptString(ctx, key, ct, nil)
	if err != nil || pt != "secret" {
		t.Fatalf("DecryptString after upgrade: pt=%q err=%v", pt, err)
	}

	if err := store.DestroyKeys(ctx, db, "legacy", "u-1"); err != nil {
		t.Fatalf("DestroyKeys after upgrade: %v", err)
	}
	if _, err := store.CreateKey(ctx, db, "legacy", "u-1"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("CreateKey after upgrade+destroy: err = %v, want ErrKeyDestroyed", err)
	}
}

func TestRewrapKeys_RewrapsMatchingRows(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()
	c := aesgcm.New()

	oldKey := makeSystemKey(10)
	newKey := makeSystemKey(100)
	keyring, err := local.NewKeyringFromMap(map[string][]byte{
		"old": oldKey,
		"new": newKey,
	}, "new")
	if err != nil {
		t.Fatal(err)
	}
	env := envelope.New(keyring, c)

	oldActiveDEK := []byte("0123456789abcdef0123456789abcdef")
	oldRevokedDEK := []byte("abcdef0123456789abcdef0123456789")
	piiDEK := []byte("fedcba9876543210fedcba9876543210")
	alreadyNewDEK := []byte("00112233445566778899aabbccddeeff")

	mustStoreRawEncryptedKey(t, ctx, db, c, oldKey, "old", "secret", "stripe", 1, oldRevokedDEK)
	if _, err := db.Exec(ctx, "UPDATE infrastructure.encryption_keys SET revoked_at = NOW() WHERE scope = 'secret' AND scope_id = 'stripe' AND key_version = 1"); err != nil {
		t.Fatal(err)
	}
	mustStoreRawEncryptedKey(t, ctx, db, c, oldKey, "old", "secret", "stripe", 2, oldActiveDEK)
	mustStoreRawEncryptedKey(t, ctx, db, c, oldKey, "old", "pii", "user-1", 1, piiDEK)
	mustStoreRawEncryptedKey(t, ctx, db, c, newKey, "new", "secret", "already-new", 1, alreadyNewDEK)

	unchangedBefore, err := store.GetKey(ctx, db, "secret", "already-new", 1)
	if err != nil {
		t.Fatalf("GetKey already-new before rewrap: %v", err)
	}

	result, err := postgres.RewrapKeys(ctx, db, postgres.Config{}, env, postgres.RewrapKeysOptions{
		FromKEKID: "old",
		ToKEKID:   "new",
		BatchSize: 1,
	})
	if err != nil {
		t.Fatalf("RewrapKeys: %v", err)
	}
	if result.MatchedRows != 3 {
		t.Fatalf("MatchedRows = %d, want 3", result.MatchedRows)
	}
	if result.RewrappedRows != 3 {
		t.Fatalf("RewrappedRows = %d, want 3", result.RewrappedRows)
	}
	if result.SkippedRows != 0 {
		t.Fatalf("SkippedRows = %d, want 0", result.SkippedRows)
	}
	if result.RemainingRows != 0 {
		t.Fatalf("RemainingRows = %d, want 0", result.RemainingRows)
	}
	if result.Batches != 3 {
		t.Fatalf("Batches = %d, want 3", result.Batches)
	}

	oldRevoked, err := store.GetKey(ctx, db, "secret", "stripe", 1)
	if err != nil {
		t.Fatalf("GetKey secret/stripe v1: %v", err)
	}
	if oldRevoked.KEKID != "new" {
		t.Fatalf("KEK ID v1 = %q, want %q", oldRevoked.KEKID, "new")
	}
	if oldRevoked.RevokedAt == nil {
		t.Fatal("revoked key should remain revoked")
	}
	if got := mustDecryptDEK(t, c, newKey, oldRevoked); !bytes.Equal(got, oldRevokedDEK) {
		t.Fatalf("v1 DEK mismatch: got %x want %x", got, oldRevokedDEK)
	}

	oldActive, err := store.GetKey(ctx, db, "secret", "stripe", 2)
	if err != nil {
		t.Fatalf("GetKey secret/stripe v2: %v", err)
	}
	if oldActive.KEKID != "new" {
		t.Fatalf("KEK ID v2 = %q, want %q", oldActive.KEKID, "new")
	}
	if got := mustDecryptDEK(t, c, newKey, oldActive); !bytes.Equal(got, oldActiveDEK) {
		t.Fatalf("v2 DEK mismatch: got %x want %x", got, oldActiveDEK)
	}

	piiKey, err := store.GetKey(ctx, db, "pii", "user-1", 1)
	if err != nil {
		t.Fatalf("GetKey pii/user-1 v1: %v", err)
	}
	if piiKey.KEKID != "new" {
		t.Fatalf("pii KEK ID = %q, want %q", piiKey.KEKID, "new")
	}
	if got := mustDecryptDEK(t, c, newKey, piiKey); !bytes.Equal(got, piiDEK) {
		t.Fatalf("pii DEK mismatch: got %x want %x", got, piiDEK)
	}

	unchangedAfter, err := store.GetKey(ctx, db, "secret", "already-new", 1)
	if err != nil {
		t.Fatalf("GetKey already-new after rewrap: %v", err)
	}
	if unchangedAfter.KEKID != "new" {
		t.Fatalf("already-new KEK ID = %q, want %q", unchangedAfter.KEKID, "new")
	}
	if !bytes.Equal(unchangedAfter.EncryptedDEK, unchangedBefore.EncryptedDEK) {
		t.Fatal("already-new row should not be rewritten")
	}
}

func TestRewrapKeys_DryRun(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()
	c := aesgcm.New()

	oldKey := makeSystemKey(20)
	newKey := makeSystemKey(120)
	keyring, err := local.NewKeyringFromMap(map[string][]byte{
		"old": oldKey,
		"new": newKey,
	}, "new")
	if err != nil {
		t.Fatal(err)
	}
	env := envelope.New(keyring, c)

	dek := []byte("11223344556677889900aabbccddeeff")
	mustStoreRawEncryptedKey(t, ctx, db, c, oldKey, "old", "secret", "dry-run", 1, dek)

	before, err := store.GetKey(ctx, db, "secret", "dry-run", 1)
	if err != nil {
		t.Fatalf("GetKey before dry-run: %v", err)
	}

	result, err := postgres.RewrapKeys(ctx, db, postgres.Config{}, env, postgres.RewrapKeysOptions{
		FromKEKID: "old",
		ToKEKID:   "new",
		DryRun:    true,
	})
	if err != nil {
		t.Fatalf("RewrapKeys dry-run: %v", err)
	}
	if result.MatchedRows != 1 {
		t.Fatalf("MatchedRows = %d, want 1", result.MatchedRows)
	}
	if result.RewrappedRows != 0 {
		t.Fatalf("RewrappedRows = %d, want 0", result.RewrappedRows)
	}
	if result.RemainingRows != 1 {
		t.Fatalf("RemainingRows = %d, want 1", result.RemainingRows)
	}
	if result.Batches != 0 {
		t.Fatalf("Batches = %d, want 0", result.Batches)
	}

	after, err := store.GetKey(ctx, db, "secret", "dry-run", 1)
	if err != nil {
		t.Fatalf("GetKey after dry-run: %v", err)
	}
	if after.KEKID != "old" {
		t.Fatalf("KEK ID after dry-run = %q, want %q", after.KEKID, "old")
	}
	if !bytes.Equal(after.EncryptedDEK, before.EncryptedDEK) {
		t.Fatal("dry-run should not modify ciphertext")
	}
}

func TestRewrapKeys_Idempotent(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	c := aesgcm.New()

	oldKey := makeSystemKey(30)
	newKey := makeSystemKey(130)
	keyring, err := local.NewKeyringFromMap(map[string][]byte{
		"old": oldKey,
		"new": newKey,
	}, "new")
	if err != nil {
		t.Fatal(err)
	}
	env := envelope.New(keyring, c)

	dek := []byte("ffeeddccbbaa00998877665544332211")
	mustStoreRawEncryptedKey(t, ctx, db, c, oldKey, "old", "secret", "idempotent", 1, dek)

	first, err := postgres.RewrapKeys(ctx, db, postgres.Config{}, env, postgres.RewrapKeysOptions{
		FromKEKID: "old",
		ToKEKID:   "new",
	})
	if err != nil {
		t.Fatalf("first RewrapKeys: %v", err)
	}
	if first.RewrappedRows != 1 {
		t.Fatalf("first RewrappedRows = %d, want 1", first.RewrappedRows)
	}
	if first.RemainingRows != 0 {
		t.Fatalf("first RemainingRows = %d, want 0", first.RemainingRows)
	}

	second, err := postgres.RewrapKeys(ctx, db, postgres.Config{}, env, postgres.RewrapKeysOptions{
		FromKEKID: "old",
		ToKEKID:   "new",
	})
	if err != nil {
		t.Fatalf("second RewrapKeys: %v", err)
	}
	if second.MatchedRows != 0 {
		t.Fatalf("second MatchedRows = %d, want 0", second.MatchedRows)
	}
	if second.RewrappedRows != 0 {
		t.Fatalf("second RewrappedRows = %d, want 0", second.RewrappedRows)
	}
	if second.RemainingRows != 0 {
		t.Fatalf("second RemainingRows = %d, want 0", second.RemainingRows)
	}
}

func TestRewrapKeys_ConcurrentRuns(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()
	c := aesgcm.New()

	oldKey := makeSystemKey(40)
	newKey := makeSystemKey(140)
	keyring, err := local.NewKeyringFromMap(map[string][]byte{
		"old": oldKey,
		"new": newKey,
	}, "new")
	if err != nil {
		t.Fatal(err)
	}
	env := envelope.New(keyring, c)

	for i := 0; i < 10; i++ {
		scopeID := fmt.Sprintf("concurrent-%d", i)
		dek := []byte(fmt.Sprintf("%032d", i))
		mustStoreRawEncryptedKey(t, ctx, db, c, oldKey, "old", "secret", scopeID, 1, dek)
	}

	results := make([]postgres.RewrapKeysResult, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup

	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = postgres.RewrapKeys(ctx, db, postgres.Config{}, env, postgres.RewrapKeysOptions{
				FromKEKID: "old",
				ToKEKID:   "new",
				BatchSize: 1,
			})
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}

	totalRewrapped := results[0].RewrappedRows + results[1].RewrappedRows
	if totalRewrapped != 10 {
		t.Fatalf("total rewrapped rows = %d, want 10", totalRewrapped)
	}

	for i := 0; i < 10; i++ {
		scopeID := fmt.Sprintf("concurrent-%d", i)
		key, err := store.GetKey(ctx, db, "secret", scopeID, 1)
		if err != nil {
			t.Fatalf("GetKey %s: %v", scopeID, err)
		}
		if key.KEKID != "new" {
			t.Fatalf("%s KEK ID = %q, want %q", scopeID, key.KEKID, "new")
		}
	}
}

func TestRewrapKeys_HistoricalCiphertextsRemainDecryptable(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()
	c := aesgcm.New()

	oldKey := makeSystemKey(50)
	newKey := makeSystemKey(150)
	oldOnly, err := local.NewKeyringFromMap(map[string][]byte{"old": oldKey}, "old")
	if err != nil {
		t.Fatal(err)
	}
	bothKeys, err := local.NewKeyringFromMap(map[string][]byte{"old": oldKey, "new": newKey}, "new")
	if err != nil {
		t.Fatal(err)
	}
	newOnly, err := local.NewKeyringFromMap(map[string][]byte{"new": newKey}, "new")
	if err != nil {
		t.Fatal(err)
	}

	mustStoreRawEncryptedKey(t, ctx, db, c, oldKey, "old", "secret", "history", 1, []byte("11111111111111111111111111111111"))
	oldEnv := envelope.New(oldOnly, c)

	keyV1Before, err := store.GetActiveKey(ctx, db, "secret", "history")
	if err != nil {
		t.Fatalf("GetActiveKey v1: %v", err)
	}
	ciphertextV1, err := oldEnv.EncryptString(ctx, keyV1Before, "alpha", nil)
	if err != nil {
		t.Fatalf("EncryptString v1: %v", err)
	}

	if _, err := db.Exec(ctx, "UPDATE infrastructure.encryption_keys SET revoked_at = NOW() WHERE scope = 'secret' AND scope_id = 'history' AND key_version = 1"); err != nil {
		t.Fatal(err)
	}
	mustStoreRawEncryptedKey(t, ctx, db, c, oldKey, "old", "secret", "history", 2, []byte("22222222222222222222222222222222"))

	keyV2Before, err := store.GetActiveKey(ctx, db, "secret", "history")
	if err != nil {
		t.Fatalf("GetActiveKey v2: %v", err)
	}
	ciphertextV2, err := oldEnv.EncryptString(ctx, keyV2Before, "beta", nil)
	if err != nil {
		t.Fatalf("EncryptString v2: %v", err)
	}

	bothEnv := envelope.New(bothKeys, c)
	result, err := postgres.RewrapKeys(ctx, db, postgres.Config{}, bothEnv, postgres.RewrapKeysOptions{
		FromKEKID: "old",
		ToKEKID:   "new",
	})
	if err != nil {
		t.Fatalf("RewrapKeys: %v", err)
	}
	if result.RewrappedRows != 2 {
		t.Fatalf("RewrappedRows = %d, want 2", result.RewrappedRows)
	}

	newEnv := envelope.New(newOnly, c)

	keyV1After, err := store.GetKey(ctx, db, "secret", "history", 1)
	if err != nil {
		t.Fatalf("GetKey v1 after rewrap: %v", err)
	}
	plaintextV1, err := newEnv.DecryptString(ctx, keyV1After, ciphertextV1, nil)
	if err != nil {
		t.Fatalf("DecryptString v1 with new key only: %v", err)
	}
	if plaintextV1 != "alpha" {
		t.Fatalf("plaintextV1 = %q, want %q", plaintextV1, "alpha")
	}

	keyV2After, err := store.GetKey(ctx, db, "secret", "history", 2)
	if err != nil {
		t.Fatalf("GetKey v2 after rewrap: %v", err)
	}
	plaintextV2, err := newEnv.DecryptString(ctx, keyV2After, ciphertextV2, nil)
	if err != nil {
		t.Fatalf("DecryptString v2 with new key only: %v", err)
	}
	if plaintextV2 != "beta" {
		t.Fatalf("plaintextV2 = %q, want %q", plaintextV2, "beta")
	}
}

// ---------------------------------------------------------------------------
// Additional Matrix Coverage: Edge Cases, Security Invariants & Races
// ---------------------------------------------------------------------------

func TestRotateKey_OnEmptyScopeReturnsErrKeyNotFound(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	_, err := store.RotateKey(ctx, db, "secret", "non-existent")
	if !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("RotateKey on empty scope: err = %v, want ErrKeyNotFound", err)
	}
}

func TestDestroyKeys_PreventsKeyResurrection(t *testing.T) {
	db := setupPostgres(t)
	store, env := setupTestStore(t)
	ctx := context.Background()

	oldV1, err := store.CreateKey(ctx, db, "user", "u-shred")
	if err != nil {
		t.Fatalf("CreateKey first: %v", err)
	}
	if _, err := env.EncryptString(ctx, oldV1, "sensitive-pii", nil); err != nil {
		t.Fatalf("EncryptString old: %v", err)
	}

	if err := store.DestroyKeys(ctx, db, "user", "u-shred"); err != nil {
		t.Fatalf("DestroyKeys: %v", err)
	}

	if _, err := store.GetActiveKey(ctx, db, "user", "u-shred"); !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("GetActiveKey after destroy: err = %v, want ErrKeyNotFound", err)
	}
	if _, err := store.GetKey(ctx, db, "user", "u-shred", 1); !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("GetKey after destroy: err = %v, want ErrKeyNotFound", err)
	}
	if _, err := store.CreateKey(ctx, db, "user", "u-shred"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("CreateKey after destroy: err = %v, want ErrKeyDestroyed", err)
	}
	if _, err := store.RotateKey(ctx, db, "user", "u-shred"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("RotateKey after destroy: err = %v, want ErrKeyDestroyed", err)
	}

	var keyCount, tombstoneCount int
	if err := db.QueryRow(ctx,
		"SELECT COUNT(*) FROM infrastructure.encryption_keys WHERE scope = 'user' AND scope_id = 'u-shred'",
	).Scan(&keyCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx,
		"SELECT COUNT(*) FROM infrastructure.encryption_keys_tombstones WHERE scope = 'user' AND scope_id = 'u-shred'",
	).Scan(&tombstoneCount); err != nil {
		t.Fatal(err)
	}
	if keyCount != 0 || tombstoneCount != 1 {
		t.Fatalf("counts = (keys:%d, tombstones:%d), want (0, 1)", keyCount, tombstoneCount)
	}
}

func TestDestroyKeys_TxRollbackRemovesTombstoneAndRestoresKeys(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	if _, err := store.CreateKey(ctx, db, "tx", "shred-rollback"); err != nil {
		t.Fatalf("CreateKey: %v", err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DestroyKeys(ctx, tx, "tx", "shred-rollback"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("DestroyKeys in tx: %v", err)
	}
	if _, err := store.CreateKey(ctx, tx, "tx", "shred-rollback"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		_ = tx.Rollback(ctx)
		t.Fatalf("CreateKey in same tx after DestroyKeys: err = %v, want ErrKeyDestroyed", err)
	}
	if _, err := store.RotateKey(ctx, tx, "tx", "shred-rollback"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		_ = tx.Rollback(ctx)
		t.Fatalf("RotateKey in same tx after DestroyKeys: err = %v, want ErrKeyDestroyed", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	// After rollback, key must still exist and rotation must still work.
	active, err := store.GetActiveKey(ctx, db, "tx", "shred-rollback")
	if err != nil {
		t.Fatalf("GetActiveKey after rollback: %v", err)
	}
	if active.KeyVersion != 1 {
		t.Fatalf("KeyVersion = %d, want 1", active.KeyVersion)
	}
	if _, err := store.RotateKey(ctx, db, "tx", "shred-rollback"); err != nil {
		t.Fatalf("RotateKey after rollback: %v", err)
	}
}

func TestConcurrentCreateAndDestroySameScope_NoResurrection(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	for iter := 0; iter < 25; iter++ {
		scopeID := fmt.Sprintf("race-create-destroy-%d", iter)
		start := make(chan struct{})
		var wg sync.WaitGroup
		var createErr, destroyErr error

		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, createErr = store.CreateKey(ctx, db, "race", scopeID)
		}()
		go func() {
			defer wg.Done()
			<-start
			destroyErr = store.DestroyKeys(ctx, db, "race", scopeID)
		}()
		close(start)
		wg.Wait()

		if destroyErr != nil {
			t.Fatalf("iter %d DestroyKeys: %v", iter, destroyErr)
		}
		if createErr != nil && !errors.Is(createErr, encryption.ErrKeyDestroyed) {
			t.Fatalf("iter %d CreateKey: unexpected err = %v", iter, createErr)
		}

		var keyCount, tombstoneCount int
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys WHERE scope = 'race' AND scope_id = $1",
			scopeID,
		).Scan(&keyCount); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys_tombstones WHERE scope = 'race' AND scope_id = $1",
			scopeID,
		).Scan(&tombstoneCount); err != nil {
			t.Fatal(err)
		}
		if keyCount != 0 || tombstoneCount != 1 {
			t.Fatalf("iter %d final counts = (keys:%d, tombstones:%d), want (0, 1)", iter, keyCount, tombstoneCount)
		}
		if _, err := store.CreateKey(ctx, db, "race", scopeID); !errors.Is(err, encryption.ErrKeyDestroyed) {
			t.Fatalf("iter %d follow-up CreateKey: err = %v, want ErrKeyDestroyed", iter, err)
		}
	}
}

func TestConcurrentRotateAndDestroySameScope_NoResurrection(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	for iter := 0; iter < 25; iter++ {
		scopeID := fmt.Sprintf("race-rotate-destroy-%d", iter)
		if _, err := store.CreateKey(ctx, db, "race", scopeID); err != nil {
			t.Fatalf("iter %d CreateKey: %v", iter, err)
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		var rotateErr, destroyErr error

		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, rotateErr = store.RotateKey(ctx, db, "race", scopeID)
		}()
		go func() {
			defer wg.Done()
			<-start
			destroyErr = store.DestroyKeys(ctx, db, "race", scopeID)
		}()
		close(start)
		wg.Wait()

		if destroyErr != nil {
			t.Fatalf("iter %d DestroyKeys: %v", iter, destroyErr)
		}
		if rotateErr != nil && !errors.Is(rotateErr, encryption.ErrKeyDestroyed) && !errors.Is(rotateErr, encryption.ErrKeyNotFound) {
			t.Fatalf("iter %d RotateKey: unexpected err = %v", iter, rotateErr)
		}

		var keyCount, tombstoneCount int
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys WHERE scope = 'race' AND scope_id = $1",
			scopeID,
		).Scan(&keyCount); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys_tombstones WHERE scope = 'race' AND scope_id = $1",
			scopeID,
		).Scan(&tombstoneCount); err != nil {
			t.Fatal(err)
		}
		if keyCount != 0 || tombstoneCount != 1 {
			t.Fatalf("iter %d final counts = (keys:%d, tombstones:%d), want (0, 1)", iter, keyCount, tombstoneCount)
		}
	}
}

type gatingWrapper struct {
	kek.Wrapper
	armed   atomic.Bool
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func newGatingWrapper(base kek.Wrapper) *gatingWrapper {
	return &gatingWrapper{
		Wrapper: base,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
}

func (g *gatingWrapper) Wrap(ctx context.Context, dek, aad []byte) ([]byte, error) {
	if g.armed.Load() {
		g.once.Do(func() { close(g.entered) })
		select {
		case <-g.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return g.Wrapper.Wrap(ctx, dek, aad)
}

func waitForBlockedAdvisoryLock(t *testing.T, ctx context.Context, db *pgxpool.Pool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var blocked bool
		if err := db.QueryRow(ctx,
			"SELECT EXISTS(SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND NOT granted)",
		).Scan(&blocked); err != nil {
			t.Fatalf("query pg_locks: %v", err)
		}
		if blocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for blocked advisory lock in pg_locks")
}

func TestPostWrapTOCTOU_CreateAndRotateReturnErrKeyDestroyed(t *testing.T) {
	t.Run("create_key", func(t *testing.T) {
		db := setupPostgres(t)
		ctx := context.Background()

		base, err := local.NewWrapper("kek-1", makeSystemKey(1))
		if err != nil {
			t.Fatal(err)
		}
		gate := newGatingWrapper(base)
		gate.armed.Store(true)
		keyring, err := kek.NewKeyring("kek-1", gate)
		if err != nil {
			t.Fatal(err)
		}
		store := postgres.NewStore(envelope.New(keyring, aesgcm.New()), postgres.Config{})

		done := make(chan error, 1)
		go func() {
			_, createErr := store.CreateKey(ctx, db, "toctou", "create")
			done <- createErr
		}()

		select {
		case <-gate.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("CreateKey never entered Wrap")
		}

		// Must succeed without blocking while CreateKey is paused inside WrapDEK.
		if err := store.DestroyKeys(ctx, db, "toctou", "create"); err != nil {
			close(gate.release)
			t.Fatalf("DestroyKeys while CreateKey in WrapDEK: %v", err)
		}
		close(gate.release)

		if err := <-done; !errors.Is(err, encryption.ErrKeyDestroyed) {
			t.Fatalf("CreateKey after post-wrap destroy: err = %v, want ErrKeyDestroyed", err)
		}

		var keyCount, tombstoneCount int
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys WHERE scope = 'toctou' AND scope_id = 'create'",
		).Scan(&keyCount); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys_tombstones WHERE scope = 'toctou' AND scope_id = 'create'",
		).Scan(&tombstoneCount); err != nil {
			t.Fatal(err)
		}
		if keyCount != 0 || tombstoneCount != 1 {
			t.Fatalf("counts = (keys:%d, tombstones:%d), want (0, 1)", keyCount, tombstoneCount)
		}
	})

	t.Run("rotate_key", func(t *testing.T) {
		db := setupPostgres(t)
		ctx := context.Background()

		base, err := local.NewWrapper("kek-1", makeSystemKey(1))
		if err != nil {
			t.Fatal(err)
		}
		gate := newGatingWrapper(base)
		keyring, err := kek.NewKeyring("kek-1", gate)
		if err != nil {
			t.Fatal(err)
		}
		store := postgres.NewStore(envelope.New(keyring, aesgcm.New()), postgres.Config{})

		if _, err := store.CreateKey(ctx, db, "toctou", "rotate"); err != nil {
			t.Fatalf("CreateKey: %v", err)
		}
		gate.armed.Store(true)

		done := make(chan error, 1)
		go func() {
			_, rotateErr := store.RotateKey(ctx, db, "toctou", "rotate")
			done <- rotateErr
		}()

		select {
		case <-gate.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("RotateKey never entered Wrap")
		}

		if err := store.DestroyKeys(ctx, db, "toctou", "rotate"); err != nil {
			close(gate.release)
			t.Fatalf("DestroyKeys while RotateKey in WrapDEK: %v", err)
		}
		close(gate.release)

		if err := <-done; !errors.Is(err, encryption.ErrKeyDestroyed) {
			t.Fatalf("RotateKey after post-wrap destroy: err = %v, want ErrKeyDestroyed", err)
		}

		var keyCount, tombstoneCount int
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys WHERE scope = 'toctou' AND scope_id = 'rotate'",
		).Scan(&keyCount); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys_tombstones WHERE scope = 'toctou' AND scope_id = 'rotate'",
		).Scan(&tombstoneCount); err != nil {
			t.Fatal(err)
		}
		if keyCount != 0 || tombstoneCount != 1 {
			t.Fatalf("counts = (keys:%d, tombstones:%d), want (0, 1)", keyCount, tombstoneCount)
		}
	})
}

func TestDestroyKeys_CrossTxAdvisoryLockSerialization(t *testing.T) {
	t.Run("commit_blocks_waiting_create", func(t *testing.T) {
		db := setupPostgres(t)
		store, _ := setupTestStore(t)
		ctx := context.Background()

		tx1, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.DestroyKeys(ctx, tx1, "lock", "commit"); err != nil {
			_ = tx1.Rollback(ctx)
			t.Fatalf("DestroyKeys in tx1: %v", err)
		}

		done := make(chan error, 1)
		go func() {
			_, createErr := store.CreateKey(ctx, db, "lock", "commit")
			done <- createErr
		}()

		waitForBlockedAdvisoryLock(t, ctx, db)

		if err := tx1.Commit(ctx); err != nil {
			t.Fatalf("tx1 Commit: %v", err)
		}
		if err := <-done; !errors.Is(err, encryption.ErrKeyDestroyed) {
			t.Fatalf("waiting CreateKey after commit: err = %v, want ErrKeyDestroyed", err)
		}

		var keyCount, tombstoneCount int
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys WHERE scope = 'lock' AND scope_id = 'commit'",
		).Scan(&keyCount); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys_tombstones WHERE scope = 'lock' AND scope_id = 'commit'",
		).Scan(&tombstoneCount); err != nil {
			t.Fatal(err)
		}
		if keyCount != 0 || tombstoneCount != 1 {
			t.Fatalf("counts = (keys:%d, tombstones:%d), want (0, 1)", keyCount, tombstoneCount)
		}
	})

	t.Run("rollback_allows_waiting_create", func(t *testing.T) {
		db := setupPostgres(t)
		store, _ := setupTestStore(t)
		ctx := context.Background()

		tx1, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.DestroyKeys(ctx, tx1, "lock", "rollback"); err != nil {
			_ = tx1.Rollback(ctx)
			t.Fatalf("DestroyKeys in tx1: %v", err)
		}

		type result struct {
			key *encryption.EncryptedKey
			err error
		}
		done := make(chan result, 1)
		go func() {
			k, createErr := store.CreateKey(ctx, db, "lock", "rollback")
			done <- result{key: k, err: createErr}
		}()

		waitForBlockedAdvisoryLock(t, ctx, db)

		if err := tx1.Rollback(ctx); err != nil {
			t.Fatalf("tx1 Rollback: %v", err)
		}
		res := <-done
		if res.err != nil {
			t.Fatalf("waiting CreateKey after rollback: unexpected err = %v", res.err)
		}
		if res.key.KeyVersion != 1 {
			t.Fatalf("KeyVersion = %d, want 1", res.key.KeyVersion)
		}

		var keyCount, tombstoneCount int
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys WHERE scope = 'lock' AND scope_id = 'rollback'",
		).Scan(&keyCount); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(ctx,
			"SELECT COUNT(*) FROM infrastructure.encryption_keys_tombstones WHERE scope = 'lock' AND scope_id = 'rollback'",
		).Scan(&tombstoneCount); err != nil {
			t.Fatal(err)
		}
		if keyCount != 1 || tombstoneCount != 0 {
			t.Fatalf("counts = (keys:%d, tombstones:%d), want (1, 0)", keyCount, tombstoneCount)
		}
	})
}

func TestDestroyKeys_MissingTombstoneTableLeavesKeysIntact(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	if _, err := store.CreateKey(ctx, db, "nomig", "u-1"); err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if _, err := db.Exec(ctx, "DROP TABLE infrastructure.encryption_keys_tombstones"); err != nil {
		t.Fatalf("drop tombstones table: %v", err)
	}

	if err := store.DestroyKeys(ctx, db, "nomig", "u-1"); err == nil {
		t.Fatal("expected DestroyKeys to fail when tombstones table is missing")
	}

	active, err := store.GetActiveKey(ctx, db, "nomig", "u-1")
	if err != nil {
		t.Fatalf("GetActiveKey should still find key after failed DestroyKeys: %v", err)
	}
	if active.KeyVersion != 1 {
		t.Fatalf("KeyVersion = %d, want 1", active.KeyVersion)
	}
}

func TestTombstoneTableCheckConstraints(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	cases := []struct {
		name    string
		scope   string
		scopeID string
	}{
		{name: "empty scope", scope: "", scopeID: "u-1"},
		{name: "empty scope_id", scope: "user", scopeID: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := db.Exec(ctx,
				"INSERT INTO infrastructure.encryption_keys_tombstones (scope, scope_id) VALUES ($1, $2)",
				tc.scope, tc.scopeID,
			)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
				t.Fatalf("err = %v, want PgError check_violation (23514)", err)
			}
		})
	}
}

func TestDestroyKeys_PGXConnExecutor(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	conn, err := pgx.Connect(ctx, db.Config().ConnString())
	if err != nil {
		t.Fatalf("pgx.Connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })

	if _, err := store.CreateKey(ctx, conn, "conn", "u-1"); err != nil {
		t.Fatalf("CreateKey via *pgx.Conn: %v", err)
	}
	if err := store.DestroyKeys(ctx, conn, "conn", "u-1"); err != nil {
		t.Fatalf("DestroyKeys via *pgx.Conn: %v", err)
	}
	if _, err := store.GetActiveKey(ctx, conn, "conn", "u-1"); !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("GetActiveKey via *pgx.Conn: err = %v, want ErrKeyNotFound", err)
	}
	if _, err := store.CreateKey(ctx, conn, "conn", "u-1"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("CreateKey after DestroyKeys via *pgx.Conn: err = %v, want ErrKeyDestroyed", err)
	}
}

func TestDeleteKeys_DeletesAllVersionsAndAllowsRecreate(t *testing.T) {
	db := setupPostgres(t)
	store, env := setupTestStore(t)
	ctx := context.Background()

	if _, err := store.CreateKey(ctx, db, "secret", "stripe"); err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	v2, err := store.RotateKey(ctx, db, "secret", "stripe")
	if err != nil {
		t.Fatalf("RotateKey: %v", err)
	}
	oldCiphertext, err := env.EncryptString(ctx, v2, "tok_live_secret", nil)
	if err != nil {
		t.Fatalf("EncryptString: %v", err)
	}

	if err := store.DeleteKeys(ctx, db, "secret", "stripe"); err != nil {
		t.Fatalf("DeleteKeys: %v", err)
	}

	if _, err := store.GetActiveKey(ctx, db, "secret", "stripe"); !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("GetActiveKey after DeleteKeys: err = %v, want ErrKeyNotFound", err)
	}
	if _, err := store.GetKey(ctx, db, "secret", "stripe", 1); !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("GetKey(1) after DeleteKeys: err = %v, want ErrKeyNotFound", err)
	}
	if _, err := store.GetKey(ctx, db, "secret", "stripe", 2); !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("GetKey(2) after DeleteKeys: err = %v, want ErrKeyNotFound", err)
	}

	var tombstoneCount int
	if err := db.QueryRow(ctx,
		"SELECT COUNT(*) FROM infrastructure.encryption_keys_tombstones WHERE scope = 'secret' AND scope_id = 'stripe'",
	).Scan(&tombstoneCount); err != nil {
		t.Fatal(err)
	}
	if tombstoneCount != 0 {
		t.Fatalf("tombstoneCount = %d, want 0 after DeleteKeys", tombstoneCount)
	}

	recreated, err := store.CreateKey(ctx, db, "secret", "stripe")
	if err != nil {
		t.Fatalf("CreateKey after DeleteKeys: %v", err)
	}
	if recreated.KeyVersion != 1 {
		t.Fatalf("recreated KeyVersion = %d, want 1", recreated.KeyVersion)
	}
	if _, err := env.DecryptString(ctx, recreated, oldCiphertext, nil); !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("DecryptString old ciphertext with recreated DEK: err = %v, want ErrDecryption", err)
	}
	rotated, err := store.RotateKey(ctx, db, "secret", "stripe")
	if err != nil {
		t.Fatalf("RotateKey after recreate: %v", err)
	}
	if rotated.KeyVersion != 2 {
		t.Fatalf("rotated KeyVersion = %d, want 2", rotated.KeyVersion)
	}
}

func TestDeleteKeys_EmptyScopeWritesNoTombstone(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	if err := store.DeleteKeys(ctx, db, "secret", "never-existed"); err != nil {
		t.Fatalf("DeleteKeys on empty scope: %v", err)
	}

	var tombstoneCount int
	if err := db.QueryRow(ctx,
		"SELECT COUNT(*) FROM infrastructure.encryption_keys_tombstones WHERE scope = 'secret' AND scope_id = 'never-existed'",
	).Scan(&tombstoneCount); err != nil {
		t.Fatal(err)
	}
	if tombstoneCount != 0 {
		t.Fatalf("tombstoneCount = %d, want 0", tombstoneCount)
	}

	if _, err := store.CreateKey(ctx, db, "secret", "never-existed"); err != nil {
		t.Fatalf("CreateKey after DeleteKeys on empty scope: %v", err)
	}
}

func TestDeleteKeys_DoesNotClearExistingTombstone(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	if _, err := store.CreateKey(ctx, db, "user", "u-shred"); err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if err := store.DestroyKeys(ctx, db, "user", "u-shred"); err != nil {
		t.Fatalf("DestroyKeys: %v", err)
	}
	if err := store.DeleteKeys(ctx, db, "user", "u-shred"); err != nil {
		t.Fatalf("DeleteKeys after DestroyKeys: %v", err)
	}

	var tombstoneCount int
	if err := db.QueryRow(ctx,
		"SELECT COUNT(*) FROM infrastructure.encryption_keys_tombstones WHERE scope = 'user' AND scope_id = 'u-shred'",
	).Scan(&tombstoneCount); err != nil {
		t.Fatal(err)
	}
	if tombstoneCount != 1 {
		t.Fatalf("tombstoneCount = %d, want 1", tombstoneCount)
	}
	if _, err := store.CreateKey(ctx, db, "user", "u-shred"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("CreateKey after DestroyKeys+DeleteKeys: err = %v, want ErrKeyDestroyed", err)
	}
	if _, err := store.RotateKey(ctx, db, "user", "u-shred"); !errors.Is(err, encryption.ErrKeyDestroyed) {
		t.Fatalf("RotateKey after DestroyKeys+DeleteKeys: err = %v, want ErrKeyDestroyed", err)
	}
}

func TestDeleteKeys_ScopeIsolation(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	if _, err := store.CreateKey(ctx, db, "scope-a", "id-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateKey(ctx, db, "scope-a", "id-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateKey(ctx, db, "scope-b", "id-1"); err != nil {
		t.Fatal(err)
	}

	if err := store.DeleteKeys(ctx, db, "scope-a", "id-1"); err != nil {
		t.Fatalf("DeleteKeys scope-a/id-1: %v", err)
	}
	if _, err := store.GetActiveKey(ctx, db, "scope-a", "id-1"); !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("scope-a/id-1 err = %v, want ErrKeyNotFound", err)
	}
	if _, err := store.GetActiveKey(ctx, db, "scope-a", "id-2"); err != nil {
		t.Fatalf("scope-a/id-2 should remain intact: %v", err)
	}
	if _, err := store.GetActiveKey(ctx, db, "scope-b", "id-1"); err != nil {
		t.Fatalf("scope-b/id-1 should remain intact: %v", err)
	}
}

func TestDeleteKeys_TxRollbackRestoresKeys(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	if _, err := store.CreateKey(ctx, db, "tx", "delete-rollback"); err != nil {
		t.Fatalf("CreateKey: %v", err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteKeys(ctx, tx, "tx", "delete-rollback"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("DeleteKeys in tx: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	active, err := store.GetActiveKey(ctx, db, "tx", "delete-rollback")
	if err != nil {
		t.Fatalf("GetActiveKey after rollback: %v", err)
	}
	if active.KeyVersion != 1 {
		t.Fatalf("KeyVersion = %d, want 1", active.KeyVersion)
	}
	if _, err := store.RotateKey(ctx, db, "tx", "delete-rollback"); err != nil {
		t.Fatalf("RotateKey after rollback: %v", err)
	}
}

func TestDeleteKeys_CustomSchemaAndTable(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	if _, err := db.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS custom_del_schema"); err != nil {
		t.Fatal(err)
	}
	customSQL, err := migrations.SQL(postgres.Config{
		Schema: "custom_del_schema",
		Table:  "custom_del_keys",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, customSQL); err != nil {
		t.Fatal(err)
	}

	keyring, err := local.NewKeyringFromMap(map[string][]byte{"kek-1": makeSystemKey(1)}, "kek-1")
	if err != nil {
		t.Fatal(err)
	}
	store := postgres.NewStore(envelope.New(keyring, aesgcm.New()), postgres.Config{
		Schema: "custom_del_schema",
		Table:  "custom_del_keys",
	})

	if _, err := store.CreateKey(ctx, db, "s", "id"); err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if err := store.DeleteKeys(ctx, db, "s", "id"); err != nil {
		t.Fatalf("DeleteKeys: %v", err)
	}

	var tombstones int
	if err := db.QueryRow(ctx,
		"SELECT COUNT(*) FROM custom_del_schema.custom_del_keys_tombstones WHERE scope = 's' AND scope_id = 'id'",
	).Scan(&tombstones); err != nil {
		t.Fatal(err)
	}
	if tombstones != 0 {
		t.Fatalf("custom tombstones = %d, want 0", tombstones)
	}
	if _, err := store.CreateKey(ctx, db, "s", "id"); err != nil {
		t.Fatalf("CreateKey after DeleteKeys with custom schema/table: %v", err)
	}
}

func TestDeleteKeys_PGXConnExecutor(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	conn, err := pgx.Connect(ctx, db.Config().ConnString())
	if err != nil {
		t.Fatalf("pgx.Connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })

	if _, err := store.CreateKey(ctx, conn, "conn-del", "u-1"); err != nil {
		t.Fatalf("CreateKey via *pgx.Conn: %v", err)
	}
	if err := store.DeleteKeys(ctx, conn, "conn-del", "u-1"); err != nil {
		t.Fatalf("DeleteKeys via *pgx.Conn: %v", err)
	}
	if _, err := store.GetActiveKey(ctx, conn, "conn-del", "u-1"); !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("GetActiveKey via *pgx.Conn: err = %v, want ErrKeyNotFound", err)
	}
	if _, err := store.CreateKey(ctx, conn, "conn-del", "u-1"); err != nil {
		t.Fatalf("CreateKey after DeleteKeys via *pgx.Conn: %v", err)
	}
}

func TestIsDestroyed(t *testing.T) {
	db := setupPostgres(t)
	store, env := setupTestStore(t)
	ctx := context.Background()

	assertIsDestroyed := func(t *testing.T, s *postgres.Store, conn interface {
		Query(ctx context.Context, query string, args ...any) (pgx.Rows, error)
		QueryRow(ctx context.Context, query string, args ...any) pgx.Row
		Exec(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error)
	}, scope, scopeID string, want bool) {
		t.Helper()
		got, err := s.IsDestroyed(ctx, conn, scope, scopeID)
		if err != nil {
			t.Fatalf("IsDestroyed(%q, %q): unexpected error: %v", scope, scopeID, err)
		}
		if got != want {
			t.Fatalf("IsDestroyed(%q, %q) = %v, want %v", scope, scopeID, got, want)
		}
	}

	t.Run("active key returns false", func(t *testing.T) {
		if _, err := store.CreateKey(ctx, db, "patient", "p-active"); err != nil {
			t.Fatalf("CreateKey: %v", err)
		}
		assertIsDestroyed(t, store, db, "patient", "p-active", false)
	})

	t.Run("empty scope returns false", func(t *testing.T) {
		assertIsDestroyed(t, store, db, "patient", "p-never-existed", false)
	})

	t.Run("destroy on scope with keys returns true", func(t *testing.T) {
		if _, err := store.CreateKey(ctx, db, "patient", "p-destroyed"); err != nil {
			t.Fatalf("CreateKey: %v", err)
		}
		if err := store.DestroyKeys(ctx, db, "patient", "p-destroyed"); err != nil {
			t.Fatalf("DestroyKeys: %v", err)
		}
		assertIsDestroyed(t, store, db, "patient", "p-destroyed", true)
	})

	t.Run("destroy on empty scope returns true", func(t *testing.T) {
		if err := store.DestroyKeys(ctx, db, "patient", "p-empty-destroyed"); err != nil {
			t.Fatalf("DestroyKeys on empty scope: %v", err)
		}
		assertIsDestroyed(t, store, db, "patient", "p-empty-destroyed", true)
	})

	t.Run("delete without tombstone returns false", func(t *testing.T) {
		if _, err := store.CreateKey(ctx, db, "token", "t-deleted"); err != nil {
			t.Fatalf("CreateKey: %v", err)
		}
		if err := store.DeleteKeys(ctx, db, "token", "t-deleted"); err != nil {
			t.Fatalf("DeleteKeys: %v", err)
		}
		assertIsDestroyed(t, store, db, "token", "t-deleted", false)
	})

	t.Run("scope and scope_id isolation", func(t *testing.T) {
		if _, err := store.CreateKey(ctx, db, "iso-a", "id-1"); err != nil {
			t.Fatalf("CreateKey iso-a/id-1: %v", err)
		}
		if _, err := store.CreateKey(ctx, db, "iso-a", "id-2"); err != nil {
			t.Fatalf("CreateKey iso-a/id-2: %v", err)
		}
		if _, err := store.CreateKey(ctx, db, "iso-b", "id-1"); err != nil {
			t.Fatalf("CreateKey iso-b/id-1: %v", err)
		}
		if err := store.DestroyKeys(ctx, db, "iso-a", "id-1"); err != nil {
			t.Fatalf("DestroyKeys iso-a/id-1: %v", err)
		}
		assertIsDestroyed(t, store, db, "iso-a", "id-1", true)
		assertIsDestroyed(t, store, db, "iso-a", "id-2", false)
		assertIsDestroyed(t, store, db, "iso-b", "id-1", false)
	})

	t.Run("custom schema and table override", func(t *testing.T) {
		if _, err := db.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS custom_is_destroyed"); err != nil {
			t.Fatalf("create custom schema: %v", err)
		}
		customCfg := postgres.Config{
			Schema: "custom_is_destroyed",
			Table:  "custom_deks",
		}
		customSQL, err := migrations.SQL(customCfg)
		if err != nil {
			t.Fatalf("migrations.SQL: %v", err)
		}
		if _, err := db.Exec(ctx, customSQL); err != nil {
			t.Fatalf("apply custom migrations: %v", err)
		}
		customStore := postgres.NewStore(env, customCfg)

		if _, err := customStore.CreateKey(ctx, db, "custom-scope", "id-1"); err != nil {
			t.Fatalf("CreateKey custom: %v", err)
		}
		assertIsDestroyed(t, customStore, db, "custom-scope", "id-1", false)

		if err := customStore.DestroyKeys(ctx, db, "custom-scope", "id-1"); err != nil {
			t.Fatalf("DestroyKeys custom: %v", err)
		}
		assertIsDestroyed(t, customStore, db, "custom-scope", "id-1", true)
		assertIsDestroyed(t, store, db, "custom-scope", "id-1", false)
	})

	t.Run("uncommitted destroy visible inside tx only and reverted on rollback", func(t *testing.T) {
		if _, err := store.CreateKey(ctx, db, "tx-iso", "p-tx"); err != nil {
			t.Fatalf("CreateKey: %v", err)
		}
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatalf("Begin: %v", err)
		}
		if err := store.DestroyKeys(ctx, tx, "tx-iso", "p-tx"); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("DestroyKeys in tx: %v", err)
		}
		assertIsDestroyed(t, store, tx, "tx-iso", "p-tx", true)
		assertIsDestroyed(t, store, db, "tx-iso", "p-tx", false)

		if err := tx.Rollback(ctx); err != nil {
			t.Fatalf("Rollback: %v", err)
		}
		assertIsDestroyed(t, store, db, "tx-iso", "p-tx", false)
	})

	t.Run("standalone pgx.Conn executor", func(t *testing.T) {
		conn, err := pgx.Connect(ctx, db.Config().ConnString())
		if err != nil {
			t.Fatalf("pgx.Connect: %v", err)
		}
		t.Cleanup(func() { _ = conn.Close(ctx) })

		if _, err := store.CreateKey(ctx, conn, "conn-iso", "p-conn"); err != nil {
			t.Fatalf("CreateKey via *pgx.Conn: %v", err)
		}
		assertIsDestroyed(t, store, conn, "conn-iso", "p-conn", false)

		if err := store.DestroyKeys(ctx, conn, "conn-iso", "p-conn"); err != nil {
			t.Fatalf("DestroyKeys via *pgx.Conn: %v", err)
		}
		assertIsDestroyed(t, store, conn, "conn-iso", "p-conn", true)
	})
}

type countingWrapper struct {
	kek.Wrapper
	unwrapCalls atomic.Int32
}

func (c *countingWrapper) Unwrap(ctx context.Context, encryptedDEK, aad []byte) ([]byte, error) {
	c.unwrapCalls.Add(1)
	return c.Wrapper.Unwrap(ctx, encryptedDEK, aad)
}

func TestFullStack_SessionAndCachingKeyringWithRewrap(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	c := aesgcm.New()

	w1Base, err := local.NewWrapper("kek-1", makeSystemKey(61))
	if err != nil {
		t.Fatal(err)
	}
	w2Base, err := local.NewWrapper("kek-2", makeSystemKey(62))
	if err != nil {
		t.Fatal(err)
	}
	w1 := &countingWrapper{Wrapper: w1Base}
	w2 := &countingWrapper{Wrapper: w2Base}

	baseKR, err := kek.NewKeyring("kek-1", w1, w2)
	if err != nil {
		t.Fatal(err)
	}
	cachedKR, err := kek.NewCachingKeyring(baseKR, kek.CacheConfig{TTL: time.Minute, MaxEntries: 64})
	if err != nil {
		t.Fatal(err)
	}
	defer cachedKR.Close()

	env := envelope.New(cachedKR, c)
	store := postgres.NewStore(env, postgres.Config{})

	key, err := store.CreateKey(ctx, db, "user", "u-session")
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}

	// CreateKey populates CachingKeyring on Wrap (write-through), so immediate OpenSession hits cache (0 Unwrap calls)
	sessWarm, err := env.OpenSession(ctx, key)
	if err != nil {
		t.Fatalf("OpenSession warm: %v", err)
	}
	sessWarm.Close()
	if got := w1.unwrapCalls.Load(); got != 0 {
		t.Fatalf("w1.unwrapCalls on warm write-through cache = %d, want 0", got)
	}

	// Invalidate cache, then open 3 sessions; CachingKeyring must unwrap from w1 only once
	cachedKR.Invalidate()
	var ciphertexts [][]byte
	for i := 0; i < 3; i++ {
		sess, err := env.OpenSession(ctx, key)
		if err != nil {
			t.Fatalf("OpenSession %d: %v", i, err)
		}
		ct, err := sess.Encrypt([]byte(fmt.Sprintf("event-%d", i)), []byte("event-aad"))
		sess.Close()
		if err != nil {
			t.Fatalf("sess.Encrypt %d: %v", i, err)
		}
		ciphertexts = append(ciphertexts, ct)
	}
	if got := w1.unwrapCalls.Load(); got != 1 {
		t.Fatalf("w1.unwrapCalls = %d, want 1 (cached across 3 sessions)", got)
	}

	// Rewrap from kek-1 to kek-2 and invalidate cache
	res, err := postgres.RewrapKeys(ctx, db, postgres.Config{}, env, postgres.RewrapKeysOptions{
		FromKEKID: "kek-1",
		ToKEKID:   "kek-2",
	})
	if err != nil {
		t.Fatalf("RewrapKeys: %v", err)
	}
	if res.RewrappedRows != 1 {
		t.Fatalf("RewrappedRows = %d, want 1", res.RewrappedRows)
	}
	cachedKR.Invalidate()

	rewrappedKey, err := store.GetActiveKey(ctx, db, "user", "u-session")
	if err != nil {
		t.Fatalf("GetActiveKey: %v", err)
	}
	if rewrappedKey.KEKID != "kek-2" {
		t.Fatalf("KEKID = %q, want kek-2", rewrappedKey.KEKID)
	}

	sess, err := env.OpenSession(ctx, rewrappedKey)
	if err != nil {
		t.Fatalf("OpenSession after rewrap: %v", err)
	}
	defer sess.Close()

	for i, ct := range ciphertexts {
		pt, err := sess.Decrypt(ct, []byte("event-aad"))
		if err != nil {
			t.Fatalf("sess.Decrypt %d: %v", i, err)
		}
		if want := fmt.Sprintf("event-%d", i); string(pt) != want {
			t.Fatalf("pt %d = %q, want %q", i, string(pt), want)
		}
	}
	if got := w2.unwrapCalls.Load(); got != 1 {
		t.Fatalf("w2.unwrapCalls = %d, want 1", got)
	}
}

type recordingGatingWrapper struct {
	kek.Wrapper
	mu          sync.Mutex
	armed       atomic.Bool
	once        sync.Once
	entered     chan struct{}
	release     chan struct{}
	unwrapCalls atomic.Int32
	lastEncDEK  []byte
	lastAAD     []byte
}

func newRecordingGatingWrapper(base kek.Wrapper) *recordingGatingWrapper {
	return &recordingGatingWrapper{
		Wrapper: base,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
}

func (w *recordingGatingWrapper) resetGate() {
	w.mu.Lock()
	w.once = sync.Once{}
	w.entered = make(chan struct{})
	w.release = make(chan struct{})
	w.armed.Store(true)
	w.mu.Unlock()
}

func (w *recordingGatingWrapper) Wrap(ctx context.Context, dek, aad []byte) ([]byte, error) {
	w.mu.Lock()
	armed := w.armed.Load()
	entered := w.entered
	release := w.release
	once := &w.once
	w.mu.Unlock()

	if armed {
		once.Do(func() { close(entered) })
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	encDEK, err := w.Wrapper.Wrap(ctx, dek, aad)
	if err == nil {
		w.mu.Lock()
		w.lastEncDEK = append([]byte(nil), encDEK...)
		w.lastAAD = append([]byte(nil), aad...)
		w.mu.Unlock()
	}
	return encDEK, err
}

func (w *recordingGatingWrapper) Unwrap(ctx context.Context, encryptedDEK, aad []byte) ([]byte, error) {
	w.unwrapCalls.Add(1)
	return w.Wrapper.Unwrap(ctx, encryptedDEK, aad)
}

func (w *recordingGatingWrapper) lastWrap() (encDEK, aad []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]byte(nil), w.lastEncDEK...), append([]byte(nil), w.lastAAD...)
}

func assertCacheMiss(t *testing.T, ctx context.Context, cachedKR *kek.CachingKeyring, w *recordingGatingWrapper, encDEK, aad []byte) {
	t.Helper()
	before := w.unwrapCalls.Load()
	dek, err := cachedKR.Unwrap(ctx, w.ID(), encDEK, aad)
	if err != nil {
		t.Fatalf("cachedKR.Unwrap: %v", err)
	}
	encryption.ZeroBytes(dek)
	if got := w.unwrapCalls.Load(); got != before+1 {
		t.Fatalf("unwrapCalls = %d, want %d (expected cache miss)", got, before+1)
	}
}

func TestCachingKeyring_NoCacheBeforeCommitOrOnFailure(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()

	base, err := local.NewWrapper("kek-1", makeSystemKey(63))
	if err != nil {
		t.Fatal(err)
	}
	spy := newRecordingGatingWrapper(base)
	baseKR, err := kek.NewKeyring("kek-1", spy)
	if err != nil {
		t.Fatal(err)
	}
	cachedKR, err := kek.NewCachingKeyring(baseKR, kek.CacheConfig{TTL: time.Minute, MaxEntries: 64})
	if err != nil {
		t.Fatal(err)
	}
	defer cachedKR.Close()

	env := envelope.New(cachedKR, aesgcm.New())
	store := postgres.NewStore(env, postgres.Config{})

	t.Run("create_key_err_key_exists_on_conflict", func(t *testing.T) {
		spy.resetGate()
		done := make(chan error, 1)
		go func() {
			_, createErr := store.CreateKey(ctx, db, "cache-neg", "exists")
			done <- createErr
		}()

		<-spy.entered
		rejectedEncDEK, rejectedAAD := func() ([]byte, []byte) {
			spy.armed.Store(false)
			// Create the row first using a separate keyring so spy.lastWrap stays on the conflicting attempt.
			plainKR, plainErr := kek.NewKeyring("kek-1", base)
			if plainErr != nil {
				close(spy.release)
				t.Fatalf("NewKeyring plain: %v", plainErr)
			}
			plainEnv := envelope.New(plainKR, aesgcm.New())
			plainStore := postgres.NewStore(plainEnv, postgres.Config{})
			if _, createErr := plainStore.CreateKey(ctx, db, "cache-neg", "exists"); createErr != nil {
				close(spy.release)
				t.Fatalf("winning CreateKey: %v", createErr)
			}
			close(spy.release)
			if createErr := <-done; !errors.Is(createErr, encryption.ErrKeyExists) {
				t.Fatalf("conflicting CreateKey err = %v, want ErrKeyExists", createErr)
			}
			return spy.lastWrap()
		}()
		assertCacheMiss(t, ctx, cachedKR, spy, rejectedEncDEK, rejectedAAD)
	})

	t.Run("create_key_err_key_destroyed", func(t *testing.T) {
		spy.resetGate()
		done := make(chan error, 1)
		go func() {
			_, createErr := store.CreateKey(ctx, db, "cache-neg", "create-destroyed")
			done <- createErr
		}()

		<-spy.entered
		if destroyErr := store.DestroyKeys(ctx, db, "cache-neg", "create-destroyed"); destroyErr != nil {
			close(spy.release)
			t.Fatalf("DestroyKeys: %v", destroyErr)
		}
		spy.armed.Store(false)
		close(spy.release)

		if createErr := <-done; !errors.Is(createErr, encryption.ErrKeyDestroyed) {
			t.Fatalf("CreateKey err = %v, want ErrKeyDestroyed", createErr)
		}
		encDEK, aad := spy.lastWrap()
		assertCacheMiss(t, ctx, cachedKR, spy, encDEK, aad)
	})

	t.Run("rotate_key_err_key_destroyed", func(t *testing.T) {
		if _, createErr := store.CreateKey(ctx, db, "cache-neg", "rotate-destroyed"); createErr != nil {
			t.Fatalf("CreateKey: %v", createErr)
		}
		spy.resetGate()
		done := make(chan error, 1)
		go func() {
			_, rotateErr := store.RotateKey(ctx, db, "cache-neg", "rotate-destroyed")
			done <- rotateErr
		}()

		<-spy.entered
		if destroyErr := store.DestroyKeys(ctx, db, "cache-neg", "rotate-destroyed"); destroyErr != nil {
			close(spy.release)
			t.Fatalf("DestroyKeys: %v", destroyErr)
		}
		spy.armed.Store(false)
		close(spy.release)

		if rotateErr := <-done; !errors.Is(rotateErr, encryption.ErrKeyDestroyed) {
			t.Fatalf("RotateKey err = %v, want ErrKeyDestroyed", rotateErr)
		}
		encDEK, aad := spy.lastWrap()
		assertCacheMiss(t, ctx, cachedKR, spy, encDEK, aad)
	})

	t.Run("tx_rollback_does_not_cache_create_or_rotate", func(t *testing.T) {
		tx1, beginErr := db.Begin(ctx)
		if beginErr != nil {
			t.Fatal(beginErr)
		}
		if _, createErr := store.CreateKey(ctx, tx1, "cache-neg", "tx-create"); createErr != nil {
			_ = tx1.Rollback(ctx)
			t.Fatalf("CreateKey in tx: %v", createErr)
		}
		if rollbackErr := tx1.Rollback(ctx); rollbackErr != nil {
			t.Fatal(rollbackErr)
		}
		encDEK, aad := spy.lastWrap()
		assertCacheMiss(t, ctx, cachedKR, spy, encDEK, aad)

		if _, createErr := store.CreateKey(ctx, db, "cache-neg", "tx-rotate"); createErr != nil {
			t.Fatalf("CreateKey: %v", createErr)
		}
		tx2, beginErr := db.Begin(ctx)
		if beginErr != nil {
			t.Fatal(beginErr)
		}
		if _, rotateErr := store.RotateKey(ctx, tx2, "cache-neg", "tx-rotate"); rotateErr != nil {
			_ = tx2.Rollback(ctx)
			t.Fatalf("RotateKey in tx: %v", rotateErr)
		}
		if rollbackErr := tx2.Rollback(ctx); rollbackErr != nil {
			t.Fatal(rollbackErr)
		}
		encDEK, aad = spy.lastWrap()
		assertCacheMiss(t, ctx, cachedKR, spy, encDEK, aad)
	})

	t.Run("committed_rotate_warms_cache", func(t *testing.T) {
		if _, createErr := store.CreateKey(ctx, db, "cache-neg", "rotate-ok"); createErr != nil {
			t.Fatalf("CreateKey: %v", createErr)
		}
		rotated, rotateErr := store.RotateKey(ctx, db, "cache-neg", "rotate-ok")
		if rotateErr != nil {
			t.Fatalf("RotateKey: %v", rotateErr)
		}
		before := spy.unwrapCalls.Load()
		sess, openErr := env.OpenSession(ctx, rotated)
		if openErr != nil {
			t.Fatalf("OpenSession: %v", openErr)
		}
		sess.Close()
		if got := spy.unwrapCalls.Load(); got != before {
			t.Fatalf("unwrapCalls after committed RotateKey = %d, want %d (cache hit)", got, before)
		}
	})
}

func TestConfusedDeputy_CiphertextTransplantRejected(t *testing.T) {
	db := setupPostgres(t)
	store, env := setupTestStore(t)
	ctx := context.Background()

	aliceKey, err := store.CreateKey(ctx, db, "user", "alice")
	if err != nil {
		t.Fatalf("CreateKey alice: %v", err)
	}
	if _, err := store.CreateKey(ctx, db, "user", "bob"); err != nil {
		t.Fatalf("CreateKey bob: %v", err)
	}

	// Transplant Alice's encrypted_dek directly into Bob's database row
	_, err = db.Exec(ctx,
		"UPDATE infrastructure.encryption_keys SET encrypted_dek = $1 WHERE scope = 'user' AND scope_id = 'bob' AND key_version = 1",
		aliceKey.EncryptedDEK,
	)
	if err != nil {
		t.Fatalf("transplant update: %v", err)
	}

	tamperedBobKey, err := store.GetActiveKey(ctx, db, "user", "bob")
	if err != nil {
		t.Fatalf("GetActiveKey bob: %v", err)
	}

	// Opening a session or encrypting/decrypting for Bob must fail AAD verification
	if _, err := env.OpenSession(ctx, tamperedBobKey); !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("OpenSession on transplanted DEK: err = %v, want ErrDecryption", err)
	}
}

func TestRewrapKeys_TamperedRowFailsAndRollsBackBatch(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()
	c := aesgcm.New()

	oldKey := makeSystemKey(70)
	newKey := makeSystemKey(170)
	keyring, err := local.NewKeyringFromMap(map[string][]byte{
		"old": oldKey,
		"new": newKey,
	}, "new")
	if err != nil {
		t.Fatal(err)
	}
	env := envelope.New(keyring, c)

	mustStoreRawEncryptedKey(t, ctx, db, c, oldKey, "old", "user", "u-valid", 1, makeSystemKey(71))
	mustStoreRawEncryptedKey(t, ctx, db, c, oldKey, "old", "user", "u-tampered", 1, makeSystemKey(72))

	// Corrupt u-tampered's encrypted_dek by transplanting u-valid's ciphertext into u-tampered
	validRow, err := store.GetKey(ctx, db, "user", "u-valid", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx,
		"UPDATE infrastructure.encryption_keys SET encrypted_dek = $1 WHERE scope = 'user' AND scope_id = 'u-tampered' AND key_version = 1",
		validRow.EncryptedDEK,
	); err != nil {
		t.Fatal(err)
	}

	// RewrapKeys with BatchSize=10 must fail on u-tampered and roll back the entire batch
	_, err = postgres.RewrapKeys(ctx, db, postgres.Config{}, env, postgres.RewrapKeysOptions{
		FromKEKID: "old",
		ToKEKID:   "new",
		BatchSize: 10,
	})
	if !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("RewrapKeys on tampered row: err = %v, want ErrDecryption", err)
	}

	// Verify u-valid was rolled back and still references "old"
	afterRollback, err := store.GetKey(ctx, db, "user", "u-valid", 1)
	if err != nil {
		t.Fatal(err)
	}
	if afterRollback.KEKID != "old" {
		t.Fatalf("u-valid KEKID after batch rollback = %q, want \"old\"", afterRollback.KEKID)
	}
}

func TestRewrapKeys_UnknownKEKReturnsErrKeyNotFound(t *testing.T) {
	db := setupPostgres(t)
	store, env := setupTestStore(t)
	ctx := context.Background()

	created, err := store.CreateKey(ctx, db, "user", "u-unknown-kek")
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}

	// Unknown target KEK fails when rewrapping the matching row
	_, err = postgres.RewrapKeys(ctx, db, postgres.Config{}, env, postgres.RewrapKeysOptions{
		FromKEKID: "kek-1",
		ToKEKID:   "non-existent-kek",
	})
	if !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("unknown target KEK: err = %v, want ErrKeyNotFound", err)
	}

	// Row with an unknown source KEK in DB fails with ErrKeyNotFound when rewrapped
	if _, err := db.Exec(ctx,
		"INSERT INTO infrastructure.encryption_keys (scope, scope_id, key_version, encrypted_dek, kek_id) VALUES ('user', 'u-missing-src', 1, $1, 'missing-src-kek')",
		created.EncryptedDEK,
	); err != nil {
		t.Fatal(err)
	}
	_, err = postgres.RewrapKeys(ctx, db, postgres.Config{}, env, postgres.RewrapKeysOptions{
		FromKEKID: "missing-src-kek",
		ToKEKID:   "kek-1",
	})
	if !errors.Is(err, encryption.ErrKeyNotFound) {
		t.Fatalf("unknown source KEK: err = %v, want ErrKeyNotFound", err)
	}
}

func TestSQLSchemaConstraints_EnforcedByPostgres(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	created, err := store.CreateKey(ctx, db, "constraint", "c-1")
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}

	// 1. Partial unique index idx_encryption_keys_active rejects a second unrevoked version
	_, err = db.Exec(ctx,
		"INSERT INTO infrastructure.encryption_keys (scope, scope_id, key_version, encrypted_dek, kek_id, revoked_at) VALUES ($1, $2, 2, $3, 'kek-1', NULL)",
		"constraint", "c-1", created.EncryptedDEK,
	)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Fatalf("second active key: err = %v, want PostgreSQL unique violation 23505", err)
	}

	// 2. CHECK (key_version >= 1) rejects key_version = 0
	_, err = db.Exec(ctx,
		"INSERT INTO infrastructure.encryption_keys (scope, scope_id, key_version, encrypted_dek, kek_id) VALUES ('constraint', 'c-zero', 0, $1, 'kek-1')",
		created.EncryptedDEK,
	)
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("key_version 0: err = %v, want PostgreSQL check violation 23514", err)
	}

	// 3. CHECK (revoked_at IS NULL OR revoked_at >= created_at) rejects revoked_at < created_at
	_, err = db.Exec(ctx,
		"UPDATE infrastructure.encryption_keys SET revoked_at = created_at - INTERVAL '1 hour' WHERE scope = 'constraint' AND scope_id = 'c-1'",
	)
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("revoked_at < created_at: err = %v, want PostgreSQL check violation 23514", err)
	}
}

func TestConcurrentCreateSameScope_ExactlyOneWins(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	const n = 10
	var wg sync.WaitGroup
	var wins atomic.Int32
	var existsErrs atomic.Int32

	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			key, err := store.CreateKey(ctx, db, "race", "same-scope")
			if err == nil && key.KeyVersion == 1 {
				wins.Add(1)
				return
			}
			if errors.Is(err, encryption.ErrKeyExists) {
				existsErrs.Add(1)
			}
		}()
	}
	wg.Wait()

	if wins.Load() != 1 {
		t.Fatalf("wins = %d, want 1", wins.Load())
	}
	if existsErrs.Load() != n-1 {
		t.Fatalf("existsErrs = %d, want %d", existsErrs.Load(), n-1)
	}
}

func TestConcurrentRotateSameScope_SingleActiveInvariant(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	if _, err := store.CreateKey(ctx, db, "race", "rotate-same"); err != nil {
		t.Fatalf("CreateKey: %v", err)
	}

	const n = 10
	var wg sync.WaitGroup
	var wins atomic.Int32
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := store.RotateKey(ctx, db, "race", "rotate-same"); err == nil {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()

	if wins.Load() < 1 {
		t.Fatal("expected at least 1 rotation to succeed")
	}

	// Verify exactly 1 active key exists for (race, rotate-same)
	var activeCount int
	err := db.QueryRow(ctx,
		"SELECT COUNT(*) FROM infrastructure.encryption_keys WHERE scope = 'race' AND scope_id = 'rotate-same' AND revoked_at IS NULL",
	).Scan(&activeCount)
	if err != nil {
		t.Fatal(err)
	}
	if activeCount != 1 {
		t.Fatalf("activeCount = %d, want 1", activeCount)
	}
}

func TestRevokedAt_OlderCallerTxSatisfiesCheckConstraint(t *testing.T) {
	db := setupPostgres(t)
	store, _ := setupTestStore(t)
	ctx := context.Background()

	t.Run("rotate_key", func(t *testing.T) {
		txA, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer txA.Rollback(ctx) //nolint:errcheck // Best-effort cleanup on test failure.

		var txNow time.Time
		if err := txA.QueryRow(ctx, "SELECT NOW()").Scan(&txNow); err != nil {
			t.Fatalf("select txA NOW(): %v", err)
		}
		time.Sleep(50 * time.Millisecond)

		v1, err := store.CreateKey(ctx, db, "rotate-clock", "s-1")
		if err != nil {
			t.Fatalf("CreateKey: %v", err)
		}
		if !txNow.Before(v1.CreatedAt) {
			t.Fatalf("expected txNow (%v) < v1.CreatedAt (%v)", txNow, v1.CreatedAt)
		}

		v2, err := store.RotateKey(ctx, txA, "rotate-clock", "s-1")
		if err != nil {
			t.Fatalf("RotateKey in older txA: %v", err)
		}
		if v2.KeyVersion != 2 {
			t.Fatalf("v2.KeyVersion = %d, want 2", v2.KeyVersion)
		}

		// Verify txA remains usable and v1 satisfies revoked_at >= created_at.
		k1InTx, err := store.GetKey(ctx, txA, "rotate-clock", "s-1", 1)
		if err != nil {
			t.Fatalf("GetKey v1 inside txA: %v", err)
		}
		if k1InTx.RevokedAt == nil || k1InTx.RevokedAt.Before(k1InTx.CreatedAt) {
			t.Fatalf("v1 revoked_at (%v) must be non-nil and >= created_at (%v)", k1InTx.RevokedAt, k1InTx.CreatedAt)
		}

		if err := txA.Commit(ctx); err != nil {
			t.Fatalf("txA Commit: %v", err)
		}

		active, err := store.GetActiveKey(ctx, db, "rotate-clock", "s-1")
		if err != nil {
			t.Fatalf("GetActiveKey post-commit: %v", err)
		}
		if active.KeyVersion != 2 {
			t.Fatalf("active.KeyVersion = %d, want 2", active.KeyVersion)
		}
	})

	t.Run("revoke_keys", func(t *testing.T) {
		txA, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer txA.Rollback(ctx) //nolint:errcheck // Best-effort cleanup on test failure.

		var txNow time.Time
		if err := txA.QueryRow(ctx, "SELECT NOW()").Scan(&txNow); err != nil {
			t.Fatalf("select txA NOW(): %v", err)
		}
		time.Sleep(50 * time.Millisecond)

		v1, err := store.CreateKey(ctx, db, "revoke-clock", "s-1")
		if err != nil {
			t.Fatalf("CreateKey: %v", err)
		}
		if !txNow.Before(v1.CreatedAt) {
			t.Fatalf("expected txNow (%v) < v1.CreatedAt (%v)", txNow, v1.CreatedAt)
		}
		// Insert a higher active version while marking v1 revoked in an older tx via RevokeKeys.
		if _, err := db.Exec(ctx,
			"INSERT INTO infrastructure.encryption_keys (scope, scope_id, key_version, encrypted_dek, kek_id, revoked_at) VALUES ($1, $2, 2, $3, $4, NOW())",
			v1.Scope, v1.ScopeID, v1.EncryptedDEK, v1.KEKID,
		); err != nil {
			t.Fatalf("insert v2 fixture: %v", err)
		}

		if err := store.RevokeKeys(ctx, txA, "revoke-clock", "s-1"); err != nil {
			t.Fatalf("RevokeKeys in older txA: %v", err)
		}
		k1InTx, err := store.GetKey(ctx, txA, "revoke-clock", "s-1", 1)
		if err != nil {
			t.Fatalf("GetKey v1 inside txA: %v", err)
		}
		if k1InTx.RevokedAt == nil || k1InTx.RevokedAt.Before(k1InTx.CreatedAt) {
			t.Fatalf("v1 revoked_at (%v) must be non-nil and >= created_at (%v)", k1InTx.RevokedAt, k1InTx.CreatedAt)
		}
		if err := txA.Commit(ctx); err != nil {
			t.Fatalf("txA Commit: %v", err)
		}
	})
}
