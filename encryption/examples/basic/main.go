// Example: envelope encryption with local KEKs, CachingKeyring, single-shot
// operations, reusable envelope.Session, and stateless envelope.Seal / Open.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"time"

	"eventsalsa.dev/encryption"
	"eventsalsa.dev/encryption/cipher/aesgcm"
	"eventsalsa.dev/encryption/envelope"
	"eventsalsa.dev/encryption/kek"
	"eventsalsa.dev/encryption/kek/local"
)

const (
	kekID     = "local-v1"
	kekLength = 32
)

func main() {
	if err := run(context.Background(), os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, out io.Writer) error {
	// 1. Configure a local KEK keyring (replace with kek/awskms or kek/gcpkms in production)
	// and wrap it in a bounded TTL + LRU CachingKeyring.
	env, closeCache, err := newLocalEnvelope(kekID)
	if err != nil {
		return err
	}
	defer closeCache()

	// 2. Generate a fresh DEK and wrap it with the active KEK bound to a KeyScope.
	scope := encryption.KeyScope{Scope: "user-pii", ScopeID: "user-1", KeyVersion: 1}
	key, err := createScopedKey(ctx, env, scope)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "1. Generated DEK wrapped with KEK %q for scope %s:%s (v%d)\n",
		key.KEKID, key.Scope, key.ScopeID, key.KeyVersion); err != nil {
		return err
	}

	// 3. Single-shot encryption/decryption using the wrapped DEK and payload AAD.
	if err := demoSingleShot(ctx, env, key, out); err != nil {
		return err
	}

	// 4. Reusable envelope.Session: unwrap the DEK once and encrypt/decrypt multiple fields in RAM.
	if err := demoSession(ctx, env, key, out); err != nil {
		return err
	}

	// 5. Stateless envelope.Seal / Open: self-contained SealedBlob with no KeyScope or DB row.
	return demoSealedBlob(ctx, env, out)
}

func newLocalEnvelope(activeKEKID string) (*envelope.Envelope, func(), error) {
	kekBytes := make([]byte, kekLength)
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

	return envelope.New(cachedKeyring, aesgcm.New()), cachedKeyring.Close, nil
}

func createScopedKey(ctx context.Context, env *envelope.Envelope, scope encryption.KeyScope) (*encryption.EncryptedKey, error) {
	dek, err := env.GenerateDEK()
	if err != nil {
		return nil, fmt.Errorf("generate DEK: %w", err)
	}
	defer encryption.ZeroBytes(dek)

	wrappedKEKID, encDEK, err := env.WrapDEK(ctx, scope, dek)
	if err != nil {
		return nil, fmt.Errorf("wrap DEK: %w", err)
	}

	return &encryption.EncryptedKey{
		Scope:        scope.Scope,
		ScopeID:      scope.ScopeID,
		KeyVersion:   scope.KeyVersion,
		EncryptedDEK: encDEK,
		KEKID:        wrappedKEKID,
	}, nil
}

func demoSingleShot(ctx context.Context, env *envelope.Envelope, key *encryption.EncryptedKey, out io.Writer) error {
	plaintext := "Hello, envelope encryption!"
	payloadAAD := []byte("field:greeting")

	ciphertext, err := env.EncryptString(ctx, key, plaintext, payloadAAD)
	if err != nil {
		return fmt.Errorf("single-shot encrypt: %w", err)
	}
	decrypted, err := env.DecryptString(ctx, key, ciphertext, payloadAAD)
	if err != nil {
		return fmt.Errorf("single-shot decrypt: %w", err)
	}
	if decrypted != plaintext {
		return fmt.Errorf("single-shot round-trip mismatch: got %q, want %q", decrypted, plaintext)
	}

	_, err = fmt.Fprintf(out, "2. Single-shot decrypted: %s\n", decrypted)
	return err
}

func demoSession(ctx context.Context, env *envelope.Envelope, key *encryption.EncryptedKey, out io.Writer) error {
	session, err := env.OpenSession(ctx, key)
	if err != nil {
		return fmt.Errorf("open session: %w", err)
	}
	defer session.Close() // Scrubs the plaintext DEK from memory.

	email, emailAAD := "alice@example.com", []byte("field:email")
	phone, phoneAAD := "+15550100", []byte("field:phone")

	emailCT, err := session.EncryptString(email, emailAAD)
	if err != nil {
		return fmt.Errorf("session encrypt email: %w", err)
	}
	phoneCT, err := session.EncryptString(phone, phoneAAD)
	if err != nil {
		return fmt.Errorf("session encrypt phone: %w", err)
	}

	emailPT, err := session.DecryptString(emailCT, emailAAD)
	if err != nil {
		return fmt.Errorf("session decrypt email: %w", err)
	}
	phonePT, err := session.DecryptString(phoneCT, phoneAAD)
	if err != nil {
		return fmt.Errorf("session decrypt phone: %w", err)
	}
	if emailPT != email || phonePT != phone {
		return fmt.Errorf("session round-trip mismatch")
	}

	_, err = fmt.Fprintf(out, "3. Session decrypted email=%s phone=%s\n", emailPT, phonePT)
	return err
}

func demoSealedBlob(ctx context.Context, env *envelope.Envelope, out io.Writer) error {
	message := []byte("transient-webhook-payload")
	// Recompute AAD independently on Open rather than trusting AAD carried inside a message.
	recomputeAAD := func(tenantID, eventID string) []byte {
		return fmt.Appendf(nil, "tenant:%s|event:%s", tenantID, eventID)
	}

	blob, err := env.Seal(ctx, message, recomputeAAD("tenant-42", "evt-1001"))
	if err != nil {
		return fmt.Errorf("seal blob: %w", err)
	}
	opened, err := env.Open(ctx, blob, recomputeAAD("tenant-42", "evt-1001"))
	if err != nil {
		return fmt.Errorf("open blob: %w", err)
	}
	if !bytes.Equal(opened, message) {
		return fmt.Errorf("sealed blob round-trip mismatch: got %q, want %q", opened, message)
	}

	_, err = fmt.Fprintf(out, "4. SealedBlob (KEK %q, %d-byte wrapped DEK) opened: %s\n",
		blob.KEKID, len(blob.WrappedDEK), string(opened))
	return err
}
