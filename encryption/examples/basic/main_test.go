package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"eventsalsa.dev/encryption"
)

func TestRun(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	if err := run(context.Background(), &out); err != nil {
		t.Fatalf("run: %v", err)
	}

	got := out.String()
	for _, want := range []string{
		"1. Generated DEK wrapped with KEK",
		"2. Single-shot decrypted: Hello, envelope encryption!",
		"3. Session decrypted email=alice@example.com phone=+15550100",
		"4. SealedBlob",
		"transient-webhook-payload",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
}

func TestSessionClosed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env, closeCache, err := newLocalEnvelope("local-v1")
	if err != nil {
		t.Fatalf("newLocalEnvelope: %v", err)
	}
	defer closeCache()

	key, err := createScopedKey(ctx, env, encryption.KeyScope{
		Scope:      "user-pii",
		ScopeID:    "user-closed-test",
		KeyVersion: 1,
	})
	if err != nil {
		t.Fatalf("createScopedKey: %v", err)
	}

	session, err := env.OpenSession(ctx, key)
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}
	session.Close()

	if _, err := session.EncryptString("secret", []byte("field:a")); !errors.Is(err, encryption.ErrSessionClosed) {
		t.Fatalf("expected ErrSessionClosed after Close, got: %v", err)
	}
}

func TestSealedBlobWrongAAD(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env, closeCache, err := newLocalEnvelope("local-v1")
	if err != nil {
		t.Fatalf("newLocalEnvelope: %v", err)
	}
	defer closeCache()

	blob, err := env.Seal(ctx, []byte("payload"), []byte("tenant:1|event:1"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	if _, err := env.Open(ctx, blob, []byte("tenant:2|event:1")); !errors.Is(err, encryption.ErrDecryption) {
		t.Fatalf("expected ErrDecryption with mismatched AAD, got: %v", err)
	}
}
