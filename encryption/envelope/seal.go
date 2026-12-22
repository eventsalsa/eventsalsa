package envelope

import (
	"context"
	"fmt"

	"eventsalsa.dev/encryption"
)

// SealedBlob holds a self-contained, stateless envelope-encrypted payload.
//
// Ciphertext is the opaque AEAD output produced by the configured cipher.Cipher
// (for example, [12-byte nonce][ciphertext][16-byte tag] with cipher/aesgcm).
// Callers must recompute AAD independently on Open rather than storing AAD
// alongside the blob.
type SealedBlob struct {
	KEKID      string
	WrappedDEK []byte
	Ciphertext []byte
}

// Seal generates a fresh ephemeral DEK, wraps it using the keyring's active KEK
// bound to aad, encrypts plaintext with aad, and scrubs the plaintext DEK
// before returning.
func (e *Envelope) Seal(ctx context.Context, plaintext, aad []byte) (SealedBlob, error) {
	dek, err := e.GenerateDEK()
	if err != nil {
		return SealedBlob{}, fmt.Errorf("envelope seal: %w", err)
	}
	defer encryption.ZeroBytes(dek)

	kekID, wrappedDEK, err := e.keyring.Wrap(ctx, dek, aad)
	if err != nil {
		return SealedBlob{}, fmt.Errorf("envelope seal: %w", err)
	}

	ct, err := e.cipher.Encrypt(dek, plaintext, aad)
	if err != nil {
		return SealedBlob{}, fmt.Errorf("envelope seal: %w", err)
	}

	return SealedBlob{
		KEKID:      kekID,
		WrappedDEK: wrappedDEK,
		Ciphertext: ct,
	}, nil
}

// Open unwraps blob.WrappedDEK using blob.KEKID and aad, decrypts
// blob.Ciphertext verifying aad, and scrubs the plaintext DEK before returning.
func (e *Envelope) Open(ctx context.Context, blob SealedBlob, aad []byte) ([]byte, error) {
	if blob.KEKID == "" {
		return nil, fmt.Errorf("envelope open: KEK ID is required: %w", encryption.ErrInvalidConfig)
	}
	if len(blob.WrappedDEK) == 0 {
		return nil, fmt.Errorf("envelope open: wrapped DEK is required: %w", encryption.ErrInvalidConfig)
	}
	if len(blob.Ciphertext) == 0 {
		return nil, fmt.Errorf("envelope open: ciphertext is required: %w", encryption.ErrInvalidConfig)
	}

	dek, err := e.keyring.Unwrap(ctx, blob.KEKID, blob.WrappedDEK, aad)
	if err != nil {
		return nil, fmt.Errorf("envelope open: %w", err)
	}
	defer encryption.ZeroBytes(dek)

	if len(dek) != e.cipher.KeySize() {
		return nil, fmt.Errorf("envelope open: unwrapped DEK is %d bytes, want %d: %w", len(dek), e.cipher.KeySize(), encryption.ErrInvalidKeySize)
	}

	pt, err := e.cipher.Decrypt(dek, blob.Ciphertext, aad)
	if err != nil {
		return nil, fmt.Errorf("envelope open: %w", err)
	}
	return pt, nil
}
