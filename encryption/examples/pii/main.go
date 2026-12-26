// Example: GDPR PII encryption, blind indexing, and crypto-shredding lifecycle with PostgreSQL.
//
// In event-sourced architectures, events are immutable and cannot be deleted.
// Crypto-shredding satisfies GDPR's "Right to Erasure" (Article 17) by:
//  1. Generating 1 dedicated DEK (version 1) per user: (scope="user_pii", scopeID=userID).
//  2. Indexing searchable fields (such as email) with HMAC-SHA256 blind indexes.
//  3. Encrypting user PII payloads with that pinned DEK.
//  4. On erasure, calling store.DestroyKeys (recording a permanent tombstone and deleting
//     the DEK), calling CachingKeyring.Invalidate to scrub cached plaintext DEKs from RAM,
//     and deleting the user's blind index entries.
//  5. Treating encryption.ErrKeyNotFound on reads as a redacted placeholder while rejecting
//     subsequent key creation or rotation with encryption.ErrKeyDestroyed.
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
	"eventsalsa.dev/encryption/hash"
	"eventsalsa.dev/encryption/kek"
	"eventsalsa.dev/encryption/kek/local"
	"eventsalsa.dev/encryption/postgres"
)

const (
	kekID         = "local-v1"
	keyLength     = 32
	scope         = "user_pii"
	redactedValue = "[REDACTED]"
)

type activeKeyGetter func(ctx context.Context, scope, scopeID string) (*encryption.EncryptedKey, error)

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
	userID := "user-" + runID

	env, cachedKeyring, err := newCachedLocalEnvelope(kekID)
	if err != nil {
		return err
	}
	defer cachedKeyring.Close()

	emailHasher, zeroHMACKey, err := newEmailHasher()
	if err != nil {
		return err
	}
	defer zeroHMACKey()

	store := postgres.NewStore(env, cfg)
	getKey := func(ctx context.Context, s, id string) (*encryption.EncryptedKey, error) {
		return store.GetActiveKey(ctx, pool, s, id)
	}

	email := "alice.smith@example.com"
	payloadAAD := []byte("field:email")
	emailIndexHash := emailHasher.Hash(email)
	blindIndex := map[string]string{emailIndexHash: userID}

	// 1. User Registration: create 1 DEK (version 1) inside a SQL transaction and encrypt PII.
	ciphertext, err := registerUser(ctx, pool, store, env, scope, userID, email, payloadAAD)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(out, "1. Created PII key v1 for %s and encrypted payload (blind index prefix: %.12s...)\n",
		userID, emailIndexHash); err != nil {
		return err
	}

	// 2. Read & decrypt before erasure.
	decrypted, redacted, err := decodeUserEmail(ctx, getKey, env, scope, userID, ciphertext, payloadAAD)
	if err != nil {
		return err
	}
	if redacted || decrypted != email {
		return fmt.Errorf("unexpected pre-erasure decode result: value=%q redacted=%t", decrypted, redacted)
	}
	if _, err := fmt.Fprintf(out, "2. Decrypted PII payload: %s (blind index match: %s)\n", decrypted, blindIndex[emailIndexHash]); err != nil {
		return err
	}

	// 3. GDPR Article 17 Erasure: destroy keys (records tombstone), invalidate DEK cache, scrub blind index.
	if err := store.DestroyKeys(ctx, pool, scope, userID); err != nil {
		return fmt.Errorf("destroy keys: %w", err)
	}
	cachedKeyring.Invalidate()
	delete(blindIndex, emailIndexHash)
	if _, err := fmt.Fprintf(out, "3. Destroyed keys, invalidated cache, and scrubbed blind index for %s:%s\n", scope, userID); err != nil {
		return err
	}

	// 4. Verify tombstone, ErrKeyDestroyed on CreateKey, redacted zero-decode, and blind index removal.
	if err := verifyErasedScope(ctx, pool, store, getKey, env, scope, userID, ciphertext, payloadAAD); err != nil {
		return err
	}
	if _, found := blindIndex[emailIndexHash]; found {
		return fmt.Errorf("blind index entry for %s was not scrubbed", userID)
	}
	if _, err := fmt.Fprintf(out, "4. Verified IsDestroyed=true, CreateKey->ErrKeyDestroyed, read->%s, blind index scrubbed\n", redactedValue); err != nil {
		return err
	}
	return nil
}

func newEmailHasher() (*hash.HMACHasher, func(), error) {
	hmacKey := make([]byte, keyLength)
	if _, err := rand.Read(hmacKey); err != nil {
		return nil, nil, fmt.Errorf("generate HMAC key: %w", err)
	}
	hasher, err := hash.NewHMACHasher(hmacKey)
	if err != nil {
		encryption.ZeroBytes(hmacKey)
		return nil, nil, fmt.Errorf("create HMAC hasher: %w", err)
	}
	return hasher, func() { encryption.ZeroBytes(hmacKey) }, nil
}

func newCachedLocalEnvelope(activeKEKID string) (*envelope.Envelope, *kek.CachingKeyring, error) {
	kekBytes := make([]byte, keyLength)
	if _, err := rand.Read(kekBytes); err != nil {
		return nil, nil, fmt.Errorf("generate local KEK: %w", err)
	}
	defer encryption.ZeroBytes(kekBytes)

	baseKeyring, err := local.NewKeyringFromMap(map[string][]byte{activeKEKID: kekBytes}, activeKEKID)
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

func registerUser(
	ctx context.Context,
	pool *pgxpool.Pool,
	store *postgres.Store,
	env *envelope.Envelope,
	keyScope, userID, email string,
	aad []byte,
) (string, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // best-effort cleanup; commit path handles success explicitly

	key, err := store.CreateKey(ctx, tx, keyScope, userID)
	if err != nil {
		return "", fmt.Errorf("create key: %w", err)
	}

	ciphertext, err := env.EncryptString(ctx, key, email, aad)
	if err != nil {
		return "", fmt.Errorf("encrypt email: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit tx: %w", err)
	}
	return ciphertext, nil
}

func decodeUserEmail(
	ctx context.Context,
	getKey activeKeyGetter,
	env *envelope.Envelope,
	keyScope, userID, ciphertext string,
	aad []byte,
) (value string, redacted bool, err error) {
	key, err := getKey(ctx, keyScope, userID)
	if errors.Is(err, encryption.ErrKeyNotFound) {
		return redactedValue, true, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("get active key for %s:%s: %w", keyScope, userID, err)
	}

	plaintext, err := env.DecryptString(ctx, key, ciphertext, aad)
	if err != nil {
		return "", false, fmt.Errorf("decrypt email for %s:%s: %w", keyScope, userID, err)
	}
	return plaintext, false, nil
}

func verifyErasedScope(
	ctx context.Context,
	pool *pgxpool.Pool,
	store *postgres.Store,
	getKey activeKeyGetter,
	env *envelope.Envelope,
	keyScope, userID, ciphertext string,
	aad []byte,
) error {
	destroyed, err := store.IsDestroyed(ctx, pool, keyScope, userID)
	if err != nil {
		return fmt.Errorf("check IsDestroyed: %w", err)
	}
	if !destroyed {
		return fmt.Errorf("expected IsDestroyed to be true for %s:%s", keyScope, userID)
	}

	_, err = getKey(ctx, keyScope, userID)
	if err == nil {
		return fmt.Errorf("expected ErrKeyNotFound after DestroyKeys, got nil")
	}
	if !errors.Is(err, encryption.ErrKeyNotFound) {
		return fmt.Errorf("expected ErrKeyNotFound after DestroyKeys, got: %w", err)
	}

	_, err = store.CreateKey(ctx, pool, keyScope, userID)
	if err == nil {
		return fmt.Errorf("expected ErrKeyDestroyed on CreateKey after DestroyKeys, got nil")
	}
	if !errors.Is(err, encryption.ErrKeyDestroyed) {
		return fmt.Errorf("expected ErrKeyDestroyed on CreateKey after DestroyKeys, got: %w", err)
	}

	value, redacted, err := decodeUserEmail(ctx, getKey, env, keyScope, userID, ciphertext, aad)
	if err != nil {
		return fmt.Errorf("redacted decode after erasure: %w", err)
	}
	if !redacted || value != redactedValue {
		return fmt.Errorf("expected redacted zero-decode (%q, true), got (%q, %t)", redactedValue, value, redacted)
	}
	return nil
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
