package main

import (
	"context"
	"errors"
	"testing"

	"eventsalsa.dev/encryption"
)

func TestNewCachedEnvelope(t *testing.T) {
	t.Parallel()

	key, err := randomKey()
	if err != nil {
		t.Fatalf("randomKey: %v", err)
	}
	defer encryption.ZeroBytes(key)

	t.Run("valid_keyring", func(t *testing.T) {
		env, cache, err := newCachedEnvelope(map[string][]byte{"local-v1": key}, "local-v1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer cache.Close()
		if env.ActiveKEKID() != "local-v1" {
			t.Fatalf("ActiveKEKID() = %q, want %q", env.ActiveKEKID(), "local-v1")
		}
	})

	t.Run("empty_keys_map", func(t *testing.T) {
		_, _, err := newCachedEnvelope(nil, "local-v1")
		if !errors.Is(err, encryption.ErrInvalidConfig) {
			t.Fatalf("expected ErrInvalidConfig, got: %v", err)
		}
	})

	t.Run("missing_active_key", func(t *testing.T) {
		_, _, err := newCachedEnvelope(map[string][]byte{"local-v1": key}, "missing")
		if !errors.Is(err, encryption.ErrKeyNotFound) {
			t.Fatalf("expected ErrKeyNotFound, got: %v", err)
		}
	})
}

func TestVerifyDecryption(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	keyBytes, err := randomKey()
	if err != nil {
		t.Fatalf("randomKey: %v", err)
	}
	defer encryption.ZeroBytes(keyBytes)

	env, cache, err := newCachedEnvelope(map[string][]byte{"local-v1": keyBytes}, "local-v1")
	if err != nil {
		t.Fatalf("newCachedEnvelope: %v", err)
	}
	defer cache.Close()

	dek, err := env.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK: %v", err)
	}
	defer encryption.ZeroBytes(dek)

	keyScope := encryption.KeyScope{Scope: "api_token", ScopeID: "stripe", KeyVersion: 1}
	kekID, encDEK, err := env.WrapDEK(ctx, keyScope, dek)
	if err != nil {
		t.Fatalf("WrapDEK: %v", err)
	}
	encKey := &encryption.EncryptedKey{
		Scope:        keyScope.Scope,
		ScopeID:      keyScope.ScopeID,
		KeyVersion:   keyScope.KeyVersion,
		EncryptedDEK: encDEK,
		KEKID:        kekID,
	}

	ct, err := env.EncryptString(ctx, encKey, payloadV1, nil)
	if err != nil {
		t.Fatalf("EncryptString: %v", err)
	}

	if err := verifyDecryption(ctx, env, encKey, ct, payloadV1); err != nil {
		t.Fatalf("expected matching plaintext to pass: %v", err)
	}
	if err := verifyDecryption(ctx, env, encKey, ct, payloadV2); err == nil {
		t.Fatal("expected mismatch error, got nil")
	}
}
