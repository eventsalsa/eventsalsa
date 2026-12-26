// Example: Secret encryption with DEK rotation, batch KEK migration via
// postgres.RewrapKeys, retiring an old KEK, and reusable cleanup via store.DeleteKeys.
//
// Unlike user PII (pinned to 1 DEK and tombstoned via DestroyKeys for GDPR erasure),
// operational secrets require:
//  1. Periodic DEK rotation via store.RotateKey (preserving historical read access).
//  2. Administrative KEK rotation / migration via postgres.RewrapKeys (DryRun + batched rewrap).
//  3. Reusable deletion via store.DeleteKeys when a scope may be recreated later without a tombstone.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/cipher/aesgcm"
	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/examples/internal/pgutil"
	"eventsalsa.dev/encryption/kek"
	"eventsalsa.dev/encryption/kek/local"
	"eventsalsa.dev/encryption/postgres"
)

const (
	keyLength = 32
	scope     = "api_token"

	payloadV1 = "sk_live_2026_q1_initial_token_value" // #nosec G101 -- synthetic example payload
	payloadV2 = "sk_live_2026_q2_rotated_token_value" // #nosec G101 -- synthetic example payload
)

type secretRun struct {
	pool     *pgxpool.Pool
	cfg      postgres.Config
	out      io.Writer
	secretID string
	oldKEKID string
	newKEKID string
	oldKEK   []byte
	newKEK   []byte
}

func main() {
	if err := execute(context.Background(), os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func execute(ctx context.Context, out io.Writer) error {
	cfg := postgres.DefaultConfig()
	pool, cleanup, err := pgutil.Connect(ctx, cfg)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer cleanup()

	return run(ctx, pool, cfg, out)
}

func run(ctx context.Context, pool *pgxpool.Pool, cfg postgres.Config, out io.Writer) error {
	cfg = postgres.ApplyDefaults(cfg)

	runID, err := randomHex(8)
	if err != nil {
		return fmt.Errorf("generate run ID: %w", err)
	}

	oldKEK, err := randomKey()
	if err != nil {
		return fmt.Errorf("generate old KEK: %w", err)
	}
	defer encryption.ZeroBytes(oldKEK)

	newKEK, err := randomKey()
	if err != nil {
		return fmt.Errorf("generate new KEK: %w", err)
	}
	defer encryption.ZeroBytes(newKEK)

	sr := &secretRun{
		pool:     pool,
		cfg:      cfg,
		out:      out,
		secretID: "stripe_production_" + runID,
		oldKEKID: "local-v1-" + runID,
		newKEKID: "local-v2-" + runID,
		oldKEK:   oldKEK,
		newKEK:   newKEK,
	}

	// Best-effort cleanup so repeated runs against a persistent database leave no stale rows.
	initialEnv, initialCache, err := newCachedEnvelope(map[string][]byte{sr.oldKEKID: sr.oldKEK}, sr.oldKEKID)
	if err != nil {
		return err
	}
	defer initialCache.Close()

	initialStore := postgres.NewStore(initialEnv, cfg)
	defer func() {
		_ = initialStore.DeleteKeys(context.WithoutCancel(ctx), pool, scope, sr.secretID) //nolint:errcheck // best-effort cleanup
	}()

	// 1. Create v1, rotate to v2, and verify both decrypt under oldKEKID.
	cipherV1, cipherV2, err := sr.createAndRotate(ctx, initialStore, initialEnv)
	if err != nil {
		return err
	}

	// 2. DryRun + batch KEK migration with RewrapKeys, then retire oldKEKID.
	retiredStore, retiredCache, err := sr.migrateAndRetireKEK(ctx, initialCache, cipherV1, cipherV2)
	if err != nil {
		return err
	}
	defer retiredCache.Close()

	// 3. DeleteKeys clears keys without writing a tombstone so the scope can be recreated.
	return sr.verifyReusableDelete(ctx, retiredStore, retiredCache)
}

func (sr *secretRun) createAndRotate(
	ctx context.Context,
	store *postgres.Store,
	env *envelope.Envelope,
) (cipherV1, cipherV2 string, err error) {
	keyV1, err := store.CreateKey(ctx, sr.pool, scope, sr.secretID)
	if err != nil {
		return "", "", fmt.Errorf("create key v1: %w", err)
	}

	cipherV1, err = env.EncryptString(ctx, keyV1, payloadV1, nil)
	if err != nil {
		return "", "", fmt.Errorf("encrypt v1: %w", err)
	}

	keyV2, err := store.RotateKey(ctx, sr.pool, scope, sr.secretID)
	if err != nil {
		return "", "", fmt.Errorf("rotate key to v2: %w", err)
	}

	cipherV2, err = env.EncryptString(ctx, keyV2, payloadV2, nil)
	if err != nil {
		return "", "", fmt.Errorf("encrypt v2: %w", err)
	}

	histKeyV1, err := store.GetKey(ctx, sr.pool, scope, sr.secretID, 1)
	if err != nil {
		return "", "", fmt.Errorf("get historical key v1: %w", err)
	}
	if histKeyV1.RevokedAt == nil {
		return "", "", fmt.Errorf("expected key v1 to be soft-revoked after RotateKey")
	}

	if err := verifyDecryption(ctx, env, histKeyV1, cipherV1, payloadV1); err != nil {
		return "", "", fmt.Errorf("verify v1 before rewrap: %w", err)
	}
	if err := verifyDecryption(ctx, env, keyV2, cipherV2, payloadV2); err != nil {
		return "", "", fmt.Errorf("verify v2 before rewrap: %w", err)
	}

	if _, err := fmt.Fprintf(sr.out, "1. Created v1 (revoked_at=%s) and rotated to active v2 under KEK %q\n",
		histKeyV1.RevokedAt.Format(time.RFC3339), sr.oldKEKID); err != nil {
		return "", "", err
	}
	return cipherV1, cipherV2, nil
}

func (sr *secretRun) migrateAndRetireKEK(
	ctx context.Context,
	initialCache *kek.CachingKeyring,
	cipherV1, cipherV2 string,
) (*postgres.Store, *kek.CachingKeyring, error) {
	transitionEnv, transitionCache, err := newCachedEnvelope(map[string][]byte{
		sr.oldKEKID: sr.oldKEK,
		sr.newKEKID: sr.newKEK,
	}, sr.newKEKID)
	if err != nil {
		return nil, nil, err
	}
	defer transitionCache.Close()

	dryRunResult, err := postgres.RewrapKeys(ctx, sr.pool, sr.cfg, transitionEnv, postgres.RewrapKeysOptions{
		FromKEKID: sr.oldKEKID,
		ToKEKID:   sr.newKEKID,
		BatchSize: 1,
		DryRun:    true,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("rewrap dry run: %w", err)
	}
	if dryRunResult.MatchedRows != 2 || dryRunResult.RemainingRows != 2 || dryRunResult.RewrappedRows != 0 {
		return nil, nil, fmt.Errorf("unexpected dry-run result: %+v", dryRunResult)
	}

	rewrapResult, err := postgres.RewrapKeys(ctx, sr.pool, sr.cfg, transitionEnv, postgres.RewrapKeysOptions{
		FromKEKID: sr.oldKEKID,
		ToKEKID:   sr.newKEKID,
		BatchSize: 1,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("rewrap keys: %w", err)
	}
	if rewrapResult.RewrappedRows != 2 || rewrapResult.RemainingRows != 0 || rewrapResult.Batches != 2 {
		return nil, nil, fmt.Errorf("unexpected rewrap result: %+v", rewrapResult)
	}

	// Scrub caches before retiring the old KEK so no stale plaintext DEKs remain in memory.
	initialCache.Invalidate()
	transitionCache.Invalidate()

	retiredStore, retiredEnv, retiredCache, err := sr.openRetiredStore()
	if err != nil {
		return nil, nil, err
	}
	if err := sr.verifyRetiredKEK(ctx, retiredStore, retiredEnv, cipherV1, cipherV2); err != nil {
		retiredCache.Close()
		return nil, nil, err
	}

	if _, err := fmt.Fprintf(sr.out, "2. RewrapKeys migrated %d rows in %d batches (dry-run matched %d); retired %q\n",
		rewrapResult.RewrappedRows, rewrapResult.Batches, dryRunResult.MatchedRows, sr.oldKEKID); err != nil {
		retiredCache.Close()
		return nil, nil, err
	}
	return retiredStore, retiredCache, nil
}

func (sr *secretRun) openRetiredStore() (*postgres.Store, *envelope.Envelope, *kek.CachingKeyring, error) {
	retiredEnv, retiredCache, err := newCachedEnvelope(map[string][]byte{sr.newKEKID: sr.newKEK}, sr.newKEKID)
	if err != nil {
		return nil, nil, nil, err
	}
	return postgres.NewStore(retiredEnv, sr.cfg), retiredEnv, retiredCache, nil
}

func (sr *secretRun) verifyRetiredKEK(
	ctx context.Context,
	store *postgres.Store,
	env *envelope.Envelope,
	cipherV1, cipherV2 string,
) error {
	reloadedV1, err := store.GetKey(ctx, sr.pool, scope, sr.secretID, 1)
	if err != nil {
		return fmt.Errorf("reload key v1 after rewrap: %w", err)
	}
	reloadedV2, err := store.GetKey(ctx, sr.pool, scope, sr.secretID, 2)
	if err != nil {
		return fmt.Errorf("reload key v2 after rewrap: %w", err)
	}
	if reloadedV1.KEKID != sr.newKEKID || reloadedV2.KEKID != sr.newKEKID {
		return fmt.Errorf("expected both keys to use KEK %q, got v1=%q v2=%q",
			sr.newKEKID, reloadedV1.KEKID, reloadedV2.KEKID)
	}
	if err := verifyDecryption(ctx, env, reloadedV1, cipherV1, payloadV1); err != nil {
		return fmt.Errorf("verify v1 after retiring old KEK: %w", err)
	}
	if err := verifyDecryption(ctx, env, reloadedV2, cipherV2, payloadV2); err != nil {
		return fmt.Errorf("verify v2 after retiring old KEK: %w", err)
	}
	return nil
}

func (sr *secretRun) verifyReusableDelete(
	ctx context.Context,
	store *postgres.Store,
	cache *kek.CachingKeyring,
) error {
	if err := store.DeleteKeys(ctx, sr.pool, scope, sr.secretID); err != nil {
		return fmt.Errorf("delete keys: %w", err)
	}
	cache.Invalidate()

	destroyed, err := store.IsDestroyed(ctx, sr.pool, scope, sr.secretID)
	if err != nil {
		return fmt.Errorf("check IsDestroyed after DeleteKeys: %w", err)
	}
	if destroyed {
		return fmt.Errorf("expected IsDestroyed=false after DeleteKeys for reusable scope %s:%s", scope, sr.secretID)
	}

	_, err = store.GetActiveKey(ctx, sr.pool, scope, sr.secretID)
	if err == nil {
		return fmt.Errorf("expected ErrKeyNotFound after DeleteKeys, got nil")
	}
	if !errors.Is(err, encryption.ErrKeyNotFound) {
		return fmt.Errorf("expected ErrKeyNotFound after DeleteKeys, got: %w", err)
	}

	recreated, err := store.CreateKey(ctx, sr.pool, scope, sr.secretID)
	if err != nil {
		return fmt.Errorf("recreate key after DeleteKeys: %w", err)
	}
	if recreated.KeyVersion != 1 {
		return fmt.Errorf("expected recreated key version 1, got %d", recreated.KeyVersion)
	}

	if err := store.DeleteKeys(ctx, sr.pool, scope, sr.secretID); err != nil {
		return fmt.Errorf("cleanup recreated key: %w", err)
	}
	cache.Invalidate()

	if _, err := fmt.Fprintf(sr.out, "3. DeleteKeys cleared scope without tombstone (IsDestroyed=false), recreated v%d, and cleaned up\n",
		recreated.KeyVersion); err != nil {
		return err
	}
	return nil
}

func newCachedEnvelope(keys map[string][]byte, activeKEKID string) (*envelope.Envelope, *kek.CachingKeyring, error) {
	baseKeyring, err := local.NewKeyringFromMap(keys, activeKEKID)
	if err != nil {
		return nil, nil, fmt.Errorf("create local keyring: %w", err)
	}

	cachedKeyring, err := kek.NewCachingKeyring(baseKeyring, kek.CacheConfig{
		TTL:        5 * time.Minute,
		MaxEntries: 100,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("create caching keyring: %w", err)
	}

	return envelope.New(cachedKeyring, aesgcm.New()), cachedKeyring, nil
}

func verifyDecryption(ctx context.Context, env *envelope.Envelope, key *encryption.EncryptedKey, ciphertext, want string) error {
	got, err := env.DecryptString(ctx, key, ciphertext, nil)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("decrypted payload mismatch: got %q, want %q", got, want)
	}
	return nil
}

func randomKey() ([]byte, error) {
	key := make([]byte, keyLength)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
