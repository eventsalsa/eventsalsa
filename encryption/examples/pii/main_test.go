package main

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"eventsalsa.dev/encryption"
)

func TestDecodeUserEmail(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env, cachedKeyring, err := newCachedLocalEnvelope("local-v1")
	if err != nil {
		t.Fatalf("newCachedLocalEnvelope: %v", err)
	}
	defer cachedKeyring.Close()

	dek, err := env.GenerateDEK()
	if err != nil {
		t.Fatalf("GenerateDEK: %v", err)
	}
	defer encryption.ZeroBytes(dek)

	keyScope := encryption.KeyScope{Scope: "user_pii", ScopeID: "user-1", KeyVersion: 1}
	wrappedKEKID, encDEK, err := env.WrapDEK(ctx, keyScope, dek)
	if err != nil {
		t.Fatalf("WrapDEK: %v", err)
	}
	key := &encryption.EncryptedKey{
		Scope:        keyScope.Scope,
		ScopeID:      keyScope.ScopeID,
		KeyVersion:   keyScope.KeyVersion,
		EncryptedDEK: encDEK,
		KEKID:        wrappedKEKID,
	}

	aad := []byte("field:email")
	email := "alice@example.com"
	ct, err := env.EncryptString(ctx, key, email, aad)
	if err != nil {
		t.Fatalf("EncryptString: %v", err)
	}

	t.Run("decrypts_when_key_exists", func(t *testing.T) {
		getKey := func(_ context.Context, _, _ string) (*encryption.EncryptedKey, error) {
			return key, nil
		}
		got, redacted, err := decodeUserEmail(ctx, getKey, env, keyScope.Scope, keyScope.ScopeID, ct, aad)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if redacted || got != email {
			t.Fatalf("got (%q, %t), want (%q, false)", got, redacted, email)
		}
	})

	t.Run("redacts_on_key_not_found", func(t *testing.T) {
		getKey := func(_ context.Context, _, _ string) (*encryption.EncryptedKey, error) {
			return nil, fmt.Errorf("lookup: %w", encryption.ErrKeyNotFound)
		}
		got, redacted, err := decodeUserEmail(ctx, getKey, env, keyScope.Scope, keyScope.ScopeID, ct, aad)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !redacted || got != redactedValue {
			t.Fatalf("got (%q, %t), want (%q, true)", got, redacted, redactedValue)
		}
	})

	t.Run("fails_loudly_on_unexpected_error", func(t *testing.T) {
		sentinel := errors.New("db connection lost")
		getKey := func(_ context.Context, _, _ string) (*encryption.EncryptedKey, error) {
			return nil, sentinel
		}
		_, _, err := decodeUserEmail(ctx, getKey, env, keyScope.Scope, keyScope.ScopeID, ct, aad)
		if !errors.Is(err, sentinel) {
			t.Fatalf("expected error wrapping %v, got: %v", sentinel, err)
		}
	})

	t.Run("fails_loudly_on_decrypt_error", func(t *testing.T) {
		getKey := func(_ context.Context, _, _ string) (*encryption.EncryptedKey, error) {
			return key, nil
		}
		_, _, err := decodeUserEmail(ctx, getKey, env, keyScope.Scope, keyScope.ScopeID, ct, []byte("field:other"))
		if !errors.Is(err, encryption.ErrDecryption) {
			t.Fatalf("expected ErrDecryption, got: %v", err)
		}
	})
}
